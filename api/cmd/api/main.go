// Command api is the NUMUN portal Lambdalith.
//
// In production it runs as a single AWS Lambda function behind API Gateway
// HTTP API, which in turn sits behind a CloudFront distribution at
// api.${Apex}. Locally (`make dev-api`, the e2e suite) the LOCAL_HTTP env var
// makes it run as a plain net/http server on port 3000 instead.
//
// See APPLICATION.md §4 and API.md §1.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/aws/aws-lambda-go/lambda"
	"github.com/awslabs/aws-lambda-go-api-proxy/httpadapter"

	"github.com/numun/numun/api/internal/auth"
	"github.com/numun/numun/api/internal/cms"
	"github.com/numun/numun/api/internal/cmsoauth"
	"github.com/numun/numun/api/internal/email"
	healthv1 "github.com/numun/numun/api/internal/gen/numun/v1"
	"github.com/numun/numun/api/internal/gen/numun/v1/numunv1connect"
	"github.com/numun/numun/api/internal/handlers"
	"github.com/numun/numun/api/internal/httpclient"
	numunlog "github.com/numun/numun/api/internal/log"
	"github.com/numun/numun/api/internal/middleware/edge"
	"github.com/numun/numun/api/internal/middleware/idempotency"
	"github.com/numun/numun/api/internal/middleware/ratelimit"
	"github.com/numun/numun/api/internal/observability"
	"github.com/numun/numun/api/internal/store"
)

// Build metadata stamped in at link time via -ldflags (CI) and
// optionally overridden at runtime via env vars (SAM Environment.Variables).
var (
	commit  = "dev"
	version = "0.0.0"
)

func main() {
	logger := numunlog.NewJSON(os.Stdout, nil)
	slog.SetDefault(logger)

	if v := os.Getenv("COMMIT_SHA"); v != "" {
		commit = v
	}
	if v := os.Getenv("RELEASE_VERSION"); v != "" {
		version = v
	}

	if observability.InitFromEnv("api", logger) {
		defer observability.Flush()
	}

	ctx := context.Background()
	st, err := store.New(ctx)
	if err != nil {
		logger.Error("init store", "err", err)
		os.Exit(1)
	}
	tokens, ephemeral, err := store.LoadTokenCipher(ctx)
	if err != nil {
		logger.Error("init session token key", "err", err)
		os.Exit(1)
	}
	if ephemeral {
		logger.Warn("dev: SESSION_TOKEN_KEY unset; using a random key, so sessions end when the API restarts")
	}
	st.Tokens = tokens
	cog, err := auth.NewCognito(ctx)
	if err != nil {
		logger.Error("init cognito", "err", err)
		os.Exit(1)
	}
	verifier := auth.NewVerifier(cog.Region, cog.UserPoolID)
	if iss := os.Getenv("COGNITO_ISSUER_URL"); iss != "" && os.Getenv("DEV_MODE") == "true" {
		logger.Warn("dev: ID tokens are verified against a non-AWS issuer", "issuer", iss)
		verifier.WithIssuer(iss)
	}

	emailSvc, err := email.New(ctx, st, logger)
	if err != nil {
		logger.Error("init email", "err", err)
		os.Exit(1)
	}

	// CMS git client (M11). When SSM credentials are missing — typical in
	// `make dev` — fall back to a stub that reports ok without network I/O so
	// award mutations still work locally; the public site won't update there.
	cmsClient := buildCMSClient(ctx, logger)

	root := buildHandler(logger, st, cog, verifier, emailSvc, cmsClient)

	if os.Getenv("LOCAL_HTTP") == "true" {
		addr := ":3000"
		logger.Info("starting local HTTP server", "addr", addr)
		if err := http.ListenAndServe(addr, root); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server exited", "err", err)
			os.Exit(1)
		}
		return
	}

	lambda.Start(httpadapter.NewV2(root).ProxyWithContext)
}

// buildCMSClient resolves the GitHub App config from SSM and constructs a
// real cms.Client; on any failure it returns a stub so make dev keeps working
// without GitHub App credentials. See docs/runbooks/github-app-setup.md.
func buildCMSClient(ctx context.Context, logger *slog.Logger) *cms.Client {
	devMode := os.Getenv("DEV_MODE") == "true"
	if url := os.Getenv("DEV_CMS_GITHUB_API_URL"); devMode && url != "" {
		client, err := cms.NewDev(url, logger)
		if err != nil {
			logger.Warn("cms: dev client init failed — using stub", "err", err)
			return cms.NewStub(logger)
		}
		return client
	}
	cfg, err := cms.LoadConfigFromSSM(ctx, logger)
	if err != nil {
		if !devMode {
			logger.Warn("cms: SSM config missing in non-dev mode — award CMS sync disabled", "err", err)
		}
		return cms.NewStub(logger)
	}
	client, err := cms.New(cfg, logger)
	if err != nil {
		logger.Warn("cms: client init failed — using stub", "err", err)
		return cms.NewStub(logger)
	}
	return client
}

func buildHandler(logger *slog.Logger, st *store.Client, cog *auth.Cognito, ver *auth.Verifier, emailSvc *email.Client, cmsClient *cms.Client) http.Handler {
	mux := http.NewServeMux()

	// Plain HTTP probe — usable by curl, ALBs, and uptime checks.
	mux.HandleFunc("GET /v1/health", handleHealthHTTP)

	// Decap CMS GitHub OAuth proxy — see docs/subsystems/CMS_CONTENT_MODEL.md §8.3.
	// Mounted outside the Connect router and outside the auth middleware
	// (the public-paths allowlist below carves out /cms-oauth/*).
	cms := cmsoauth.New(context.Background(), logger)
	mux.HandleFunc("GET /cms-oauth/auth", cms.Auth)
	mux.HandleFunc("GET /cms-oauth/callback", cms.Callback)

	if tunnel := observability.TunnelFromEnv(logger); tunnel != nil {
		mux.Handle("POST "+observability.TunnelPath, tunnel)
	}

	validate, err := handlers.NewValidationInterceptor()
	if err != nil {
		logger.Error("init validation interceptor", "err", err)
		os.Exit(1)
	}
	opts := connect.WithInterceptors(observability.ConnectInterceptor(), validate)
	scoper := auth.NewScoper(st)

	healthPath, healthHandler := numunv1connect.NewHealthServiceHandler(&healthServer{}, opts)
	mux.Handle(healthPath, healthHandler)

	authSvc := &handlers.AuthService{
		Store:    st,
		Cognito:  cog,
		Verifier: ver,
		Logger:   logger,
	}
	authPath, authHandler := numunv1connect.NewAuthServiceHandler(authSvc, opts)
	mux.Handle(authPath, authHandler)

	userSvc := &handlers.UserService{
		Store:   st,
		Cognito: cog,
		Logger:  logger,
	}
	userPath, userHandler := numunv1connect.NewUserServiceHandler(userSvc, opts)
	mux.Handle(userPath, userHandler)

	confSvc := &handlers.ConferenceService{Store: st, Scoper: scoper, Logger: logger}
	confPath, confHandler := numunv1connect.NewConferenceServiceHandler(confSvc, opts)
	mux.Handle(confPath, confHandler)

	delSvc := &handlers.DelegationService{Store: st, Scoper: scoper, Email: emailSvc, Logger: logger}
	delPath, delHandler := numunv1connect.NewDelegationServiceHandler(delSvc, opts)
	mux.Handle(delPath, delHandler)

	delegateSvc := &handlers.DelegateService{Store: st, Scoper: scoper, Email: emailSvc, Logger: logger}
	if prefix := os.Getenv("DEV_BULK_IMPORT_FAIL_SURNAME"); prefix != "" && os.Getenv("DEV_MODE") == "true" {
		// The first batch creating a delegate whose last name starts with
		// prefix fails, once per last name, so e2e can exercise Resume.
		var failed sync.Map
		delegateSvc.DevFailBatch = func(names []string) bool {
			for _, n := range names {
				if strings.HasPrefix(n, prefix) {
					if _, seen := failed.LoadOrStore(n, true); !seen {
						return true
					}
				}
			}
			return false
		}
	}
	if origin := os.Getenv("DEV_SHEETS_ORIGIN"); origin != "" && os.Getenv("DEV_MODE") == "true" {
		u, err := url.Parse(origin)
		if err != nil || u.Host == "" {
			logger.Error("DEV_SHEETS_ORIGIN is not a URL", "value", origin)
			os.Exit(1)
		}
		logger.Warn("dev: Google Sheets requests go to a fake server", "origin", origin)
		delegateSvc.SheetsHTTPClient = httpclient.NewDevSheetsProxy(u)
	}
	delegatePath, delegateHandler := numunv1connect.NewDelegateServiceHandler(delegateSvc, opts)
	mux.Handle(delegatePath, delegateHandler)

	uploadSvc := &handlers.UploadService{Store: st, Logger: logger}
	uploadPath, uploadHandler := numunv1connect.NewUploadServiceHandler(uploadSvc, opts)
	mux.Handle(uploadPath, uploadHandler)

	committeeSvc := &handlers.CommitteeService{Store: st, Scoper: scoper, Logger: logger}
	committeePath, committeeHandler := numunv1connect.NewCommitteeServiceHandler(committeeSvc, opts)
	mux.Handle(committeePath, committeeHandler)

	positionSvc := &handlers.PositionService{Store: st, Scoper: scoper, Logger: logger}
	positionPath, positionHandler := numunv1connect.NewPositionServiceHandler(positionSvc, opts)
	mux.Handle(positionPath, positionHandler)

	assignmentSvc := &handlers.AssignmentService{Store: st, Scoper: scoper, Email: emailSvc, Logger: logger}
	assignmentPath, assignmentHandler := numunv1connect.NewAssignmentServiceHandler(assignmentSvc, opts)
	mux.Handle(assignmentPath, assignmentHandler)

	assignmentRunSvc := &handlers.AssignmentRunService{Store: st, Scoper: scoper, Logger: logger}
	assignmentRunPath, assignmentRunHandler := numunv1connect.NewAssignmentRunServiceHandler(assignmentRunSvc, opts)
	mux.Handle(assignmentRunPath, assignmentRunHandler)

	paymentSvc := &handlers.PaymentService{Store: st, Scoper: scoper, Email: emailSvc, Logger: logger}
	paymentPath, paymentHandler := numunv1connect.NewPaymentServiceHandler(paymentSvc, opts)
	mux.Handle(paymentPath, paymentHandler)

	awardSvc := &handlers.AwardService{Store: st, Scoper: scoper, CMS: cmsClient, Logger: logger}
	awardPath, awardHandler := numunv1connect.NewAwardServiceHandler(awardSvc, opts)
	mux.Handle(awardPath, awardHandler)

	announcementSvc := &handlers.AnnouncementService{Store: st, Email: emailSvc, Logger: logger}
	announcementPath, announcementHandler := numunv1connect.NewAnnouncementServiceHandler(announcementSvc, opts)
	mux.Handle(announcementPath, announcementHandler)

	emailHealthSvc := &handlers.EmailHealthService{Store: st, Logger: logger}
	emailHealthPath, emailHealthHandler := numunv1connect.NewEmailHealthServiceHandler(emailHealthSvc, opts)
	mux.Handle(emailHealthPath, emailHealthHandler)

	surveySvc := &handlers.SurveyService{Store: st, Scoper: scoper, Logger: logger}
	surveyPath, surveyHandler := numunv1connect.NewSurveyServiceHandler(surveySvc, opts)
	mux.Handle(surveyPath, surveyHandler)

	// List-Unsubscribe one-click handler. Outside the Connect router; auth
	// middleware below carves out /v1/email/unsubscribe via the public-paths
	// allowlist so a logged-out click still works. EMAIL.md §2.2.
	unsubSvc := &handlers.UnsubscribeRoutes{Store: st, Cfg: emailSvc.Cfg, Logger: logger}
	unsubSvc.Register(mux)

	// CSV export surface (API.md §12.1): non-Connect HTTP routes mounted on
	// the same mux. Auth + CSRF middleware below covers them.
	exportRoutes := &handlers.ExportRoutes{Store: st, Scoper: scoper, Logger: logger}
	exportRoutes.Register(mux)

	certificateRoutes := &handlers.CertificateRoutes{Store: st, Scoper: scoper, Logger: logger}
	certificateRoutes.Register(mux)

	pubSvc := &handlers.PublicService{Store: st, Logger: logger}
	pubPath, pubHandler := numunv1connect.NewPublicServiceHandler(pubSvc, opts)
	mux.Handle(pubPath, pubHandler)

	mw := auth.New(auth.MiddlewareConfig{
		Store:     st,
		Cognito:   cog,
		Logger:    logger,
		DevMode:   os.Getenv("DEV_MODE") == "true",
		DevBypass: os.Getenv("DEV_BYPASS_AUTH") == "true",
	})

	// Shared secret CloudFront adds to every origin request (SECURITY.md
	// §3.6). Fail closed outside DEV_MODE so a misconfigured deploy can't
	// leave the raw execute-api URL open. ORIGIN_VERIFY_ENFORCE=false is
	// report-only (log mismatches, don't block).
	originSecret := os.Getenv("ORIGIN_VERIFY_SECRET")
	if originSecret == "" && os.Getenv("DEV_MODE") != "true" {
		logger.Error("ORIGIN_VERIFY_SECRET is required unless DEV_MODE=true")
		os.Exit(1)
	}
	originEnforce := os.Getenv("ORIGIN_VERIFY_ENFORCE") != "false"

	// Middleware chain (outermost first):
	//   Origin verify (rejects requests that bypassed CloudFront; strips the
	//   secret before Sentry can capture it) →
	//   Sentry HTTP (panic recovery + request scope) →
	//   PerIP rate limit (SECURITY.md §2.10) → auth → PerUser rate limit →
	//   Idempotency-Key lock (API.md §8) → mux.
	// Idempotency sits inside auth so the lock row carries the caller's
	// userId, and inside the per-user limit so a duplicate-replay flood
	// can't drain a user's per-minute budget before reaching this layer.
	limits := ratelimit.DefaultLimits()
	idem := idempotency.New(st, logger)
	chain := ratelimit.PerIP(limits)(mw(ratelimit.PerUser(limits)(idem(mux))))
	return edge.VerifyOrigin(originSecret, originEnforce, logger)(observability.HTTPMiddleware(corsPreflight(chain)))
}

// corsPreflight answers browser preflights with 204. The ANY /{proxy+} route forwards OPTIONS
// here; API Gateway's CorsConfiguration adds the Access-Control-* headers to the response.
func corsPreflight(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type healthServer struct{}

func (h *healthServer) Check(_ context.Context, _ *connect.Request[healthv1.CheckRequest]) (*connect.Response[healthv1.CheckResponse], error) {
	return connect.NewResponse(&healthv1.CheckResponse{
		Commit:  commit,
		Version: version,
	}), nil
}

func handleHealthHTTP(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status":  "ok",
		"commit":  commit,
		"version": version,
		"time":    time.Now().UTC().Format(time.RFC3339),
	})
}
