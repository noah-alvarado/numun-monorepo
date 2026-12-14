# NUMUN Implementation Plan

## Context

This plan turns the ~5,900-line design corpus in `/Users/nalvarado/numun-monorepo` into a milestone-ordered build sequence. Design is fixed; this is execution. Two products live in one monorepo: a CMS-edited Astro landing site at `numun.org`, and a SolidJS portal at `portal.numun.org` backed by a Go Lambdalith on AWS. The hard constraints driving sequencing are: **prod-only deployment** (so `make dev` is a foundational deliverable, not a convenience), **<$100/yr AWS spend**, **trunk-based deploys with no PR previews**, **single-table DDB design**, and a Cognito-backed auth system whose sessions live server-side in DDB.

The aim of the plan is to reach a deployable Lambdalith and a runnable local-prod mirror as fast as possible, then bring the system up feature-by-feature in dependency order, with each milestone yielding something demonstrable end-to-end. The plan flags ambiguities the design docs leave open and risks for first-time AWS-stack mechanics (Cognito-via-SES wiring, the Decap OAuth `postMessage` handshake, Connect-over-Lambda response shape, OAC, OIDC trust policies) so they don't ambush the build.

Standing up the `prod` environment is tracked separately in [PROD_PLAN.md](./PROD_PLAN.md).

---

## Recommended starting milestone

**Start with M0 — Foundation.** The single biggest dependency in the whole plan is `make dev`. Until that runs, every later milestone is paying a slow inner-loop tax. M0 is also the safest place to discover and surface tool-version friction (Node 26.15.0, Go 1.27.5, SAM CLI, Buf, Docker) before they affect a feature deliverable.

---

## Milestones

### M0 — Foundation (no AWS yet)

Goal: `make dev` brings up the empty stack; CI runs lint/typecheck on hello-world code.

- Repo skeleton matching APPLICATION.md §1: `/site`, `/portal`, `/api`, `/cms`, `/content`, `/infra`, `/.github/workflows`, `/docs`, `/docs/runbooks`.
- Toolchain pins: `.node-version` (`26.15.0`), `pnpm-workspace.yaml`, `/api/go.mod` (Go 1.27.5), root `Makefile`, root `.editorconfig`, `.gitignore`.
- Buf workspace under `/api/proto/numun/v1/` with `buf.yaml`, `buf.gen.yaml`, and one stub `health.proto` to prove the Go + TS codegen pipeline. Generated code committed under `/api/internal/gen/` and `/portal/src/gen/`.
- `/api/cmd/api/main.go` hello-world Lambdalith using `net/http.ServeMux` + `aws-lambda-go-api-proxy/httpadapter` + `connect-go`. Single `HealthService.Check` RPC plus a plain `GET /v1/health` for non-Connect readers.
- `/portal/` Vite + SolidJS + Tailwind skeleton showing one page that calls the generated `HealthService` client.
- `/site/` Astro + Tailwind skeleton with one page; shared `tailwind.config.js` exported from a workspace package consumed by site + portal.
- `/cms/` Decap static bundle with placeholder `config.yml` (not yet wired to OAuth).
- `docker-compose.yml` with services: `dynamodb-local:8000`, `localstack:4566` (S3 + SES + SQS + SNS services enabled), `mailhog:1025/8025`, plus an init container that creates the `numun-prod` table and LocalStack buckets/queues.
- `Makefile` targets: `dev`, `dev-down`, `seed`, `reset`, `api-restart`, `proto`, `lint`, `typecheck`, `test`, `integration-tests`, `doctor` (verify tool versions).
- `.github/workflows/ci.yml` running lint + typecheck + unit tests for all three packages and `buf lint` + `buf breaking --against ".git#branch=main"`.
- **Stub runbooks** created as one-paragraph placeholders, filled out per-milestone: all nine listed in SECURITY.md §7.1, plus `cms-editor-onboarding.md`, `cms-oauth-app-setup.md`, `seed-users.md`.

**Verification:** `make doctor` passes; `make dev` brings up all services and `curl localhost:3000/v1/health` returns 200; `pnpm --filter portal dev` loads at localhost:5173 and shows the health response.

### M1 — Infrastructure baseline (first prod deploy)

Goal: A real `api.numun.org/v1/health` answers in production.

- SAM templates under `/infra/` for: the `numun-prod` DDB table (PK/SK + GSI1 + GSI2 per DATA_MODEL.md §4–§5, on-demand billing, PITR on, TTL attribute `expiresAt`), the six S3 buckets (`numun-org-site`, `-portal`, `-cms`, `-assets`, `-uploads`, `-artifacts`) with account-level Block Public Access + OAC-only CloudFront access, four CloudFront distributions (site, portal, cms, assets), a wildcard ACM cert in `us-east-1` (cross-region reference), Route 53 hosted zone records, API Gateway HTTP API with custom domain `api.numun.org`, the Lambdalith function, SSM parameter scaffolding under `/numun/prod/*`, SNS topic for alarms, CloudWatch billing alarm at $10/mo.
- Cognito user pool with: password policy (12-char min, lowercase + digits), custom attribute `custom:role`, MFA enabled at pool level (opt-in TOTP, no enforcement), email config initially using the Cognito default sender (Cognito→SES wiring is M2.5).
- `.github/workflows/api.yml`, `site.yml`, `portal.yml`, `cms.yml` using GitHub OIDC federation to per-workflow IAM roles per SECURITY.md §3.2.
- **Manual DNS step documented** in `/docs/runbooks/dns-cutover.md`: point GoDaddy nameservers at the four Route 53 NS records. Performed once; the runbook captures exact NS values + verification steps.
- **Manual SES domain identity step documented** in `/docs/runbooks/ses-domain-setup.md`: verify `mail.numun.org`, add DKIM CNAMEs + SPF + DMARC (`p=quarantine; pct=10`) to Route 53. Performed manually; SAM doesn't manage the DKIM-CNAME content (SES generates it). The three sender identities (`noreply@`, `announcements@`, `cognito@`) get verified here too.
- **Submit SES sandbox-exit request** at the end of M1 so it's approved by the time M2 needs it.

**Verification:** `https://api.numun.org/v1/health` returns 200 from a browser; CloudFront distributions resolve to "It works" placeholders; billing alarm subscribes a real email.

### M2 — Auth end-to-end

Goal: An advisor can self-register at `portal.numun.org/sign-up`, verify their email, sign in, and call an authenticated RPC.

- Proto-first: `auth.proto`, `users.proto`, `common.proto`, `errors.proto`. `AuthService.Exchange`, `AuthService.Logout`, `UserService.GetMe`, `UserService.UpdateUser`, `UserService.InviteStaff`.
- Domain types + DDB repositories for `User`, `Session`, `AuthAuditEvent` (DATA_MODEL.md §2.2, §2.15, §2.16; AUTH.md §13). Optimistic-lock pattern centralized in the repo layer.
- Auth middleware: cookie → Session lookup → access-token refresh against Cognito if expired → claims on `r.Context()`. CSRF double-submit. Role mirror reconcile per AUTH.md §4.2.
- Scope helpers stubbed in `/api/internal/auth/scope.go` (`mustHaveScopeOnDelegation`, `…OnDelegate`, etc.) — return `not_found` defaults. The lint rule that blocks handlers from touching repositories without a preceding `mustHaveScopeOn*` call ships as a `bash`-based grep gate in `.github/workflows/ci.yml` per SECURITY.md §2.1.
- Cognito post-confirmation Lambda (`/api/cmd/cognito-post-confirmation/main.go`) writes the `User` row + `signup_completed` audit event. Wired in SAM as a Cognito trigger.
- **`DEV_BYPASS_AUTH=true` middleware path**: when set, accepts `X-Dev-User-Id` and synthesizes a context as if the named seed user had a valid session. Refuses to operate unless an env var `DEV_MODE=true` is also set (defense-in-depth so a misconfigured prod can't accidentally bypass).
- Portal: sign-up, sign-up/verify, sign-in, sign-in/forgot, sign-in/reset, sign-in/new-password screens. `amazon-cognito-identity-js` for the direct Cognito calls; portal then `POST`s tokens to `/v1.AuthService/Exchange`.
- `make seed` populates DDB Local with three seed users (one of each role) per `/docs/seed-users.md`.
- **First-admin bootstrap runbook** (`/docs/runbooks/first-admin-bootstrap.md`) and the actual one-time bootstrap of the first staff-admin in prod Cognito via `aws cognito-idp admin-create-user`. Until this runs, the portal has no admin.

**M2.5 — Cognito-via-SES wiring (folded into M2's tail)**

The SES domain identity from M1 is verified by now and ideally sandbox-exited. Configure the Cognito user pool's email config: source = SES, ARN of the verified `cognito@mail.numun.org` identity, ReplyTo unset (per EMAIL.md). Without this, prod is capped at 50 Cognito emails/day. Doing it here, not in M9, because real signups depend on it.

**Verification:** End-to-end advisor self-sign-up works in prod; `UserService.GetMe` returns the caller's profile; logout clears cookies and invalidates the Session row.

### M2.7 — Staging environment + IaC parameterization

Goal: The current single-account "prod" deployment becomes a proper `test` staging environment, and the same SAM templates can stand up a future real-prod stack in a different AWS account by passing `Env=prod`.

- All five SAM templates (`infra/bootstrap`, `infra/base-data`, `infra/base-cdn`, `infra/api`, `infra/billing-alarm`) accept an `Env` parameter that threads through every named resource and cross-stack Export. `numun-prod-*` and `numun-org-*` literals are gone.
- Templates also accept `RootDomain` (default `numun.org`) and `EnvSubdomain` (empty for prod, `test` for staging) and compose the effective apex via a `HasSubdomain` Condition. Cookie domain, CORS origins, CloudFront aliases, API Gateway custom domain, and the www-redirect CloudFront function body all derive from the composed apex.
- `base-cdn` adds the five Route 53 alias records (apex, www, portal, cms, assets) that were deferred in M1, so each env owns its own DNS records once the hosted zone is authoritative.
- GitHub deploy workflows flip `environment:` from `nalvarado` to `test`. Stack/bucket names derive from `${{ vars.ENV_NAME }}`. The portal build picks up `VITE_API_BASE_URL`, `VITE_COGNITO_USER_POOL_ID`, and `VITE_COGNITO_CLIENT_ID` from env-scoped vars.
- App-code: `defaultTableName = "numun-prod"` is gone — `DDB_TABLE_NAME` is now required at boot. Local-dev parity (docker-compose, LocalStack init, `scripts/dev.env`, `make seed`) renames to `numun-test-*` to match the staging shape.
- New runbook `/docs/runbooks/fresh-environment-deploy.md` captures the full teardown + rebuild procedure so a future real-prod buildout in a new AWS account is a single document away.
- New `/scripts/verify-deploy.sh` generalizes the M2 verification one-shot for any env/pool/admin combination.

**Verification:** A clean teardown of `numun-prod-*` followed by a rebuild as `numun-test-*` results in CI green on a no-op push, the bootstrapped admin in the new pool round-trips Exchange → GetMe → Logout via `scripts/verify-deploy.sh`, and the runbook is followable end-to-end without local-state cheats.

### M3 — Data layer + first entity flows

Goal: An advisor registers a delegation; a staff-admin approves it.

- Protos: `conferences.proto`, `delegations.proto`, `public.proto`.
- Repositories for `Conference`, `Delegation`, `DelegationAdvisor`, `StaffDelegationAssignment`, `StaffCommitteeAssignment` (the staff-link entities are added now so scope helpers can resolve real bindings).
- Handlers: `ConferenceService` (create/list/update — admin only), `DelegationService` (create/get/list/update/approve/reject/add-advisor/remove-advisor), `PublicService.GetActiveConference`.
- Scope helpers stubs from M2 made real: read `DelegationAdvisor`, `StaffDelegationAssignment`, `StaffCommitteeAssignment` links. `not_found` vs `permission_denied` per AUTH.md §7.3.
- `protovalidate` annotations on the protos for input validation; server emits `google.rpc.BadRequest`.
- Audit-log writers for `delegation_approved`, `delegation_rejected`, `scope_granted`, `scope_revoked`.
- (Idempotency-Key middleware deferred to M12 — see Hardening.)

**Verification:** Seed an advisor; create a delegation; admin approves; advisor `GetDelegation` returns approved. Repeat using a wrong scope: returns `not_found`.

### M4 — Portal shell + first authenticated view

Goal: A signed-in advisor sees "My Delegation" populated from real API calls.

- Solid Router topology: `/sign-in`, `/sign-up`, `/dashboard`, `/delegation`, `/admin/*`. App shell gated on `UserService.GetMe`; SameSite-Strict cookie navigation flash mitigated per AUTH.md §9.1.
- `createResource` wrappers per service. Connect interceptor that attaches `X-CSRF-Token` from the cookie and `Idempotency-Key` UUIDv7 on mutating calls.
- Forms via `modular-forms` + `Valibot`, mirroring `protovalidate` rules (manual sync for v1; codegen path is an open item).
- One real screen end-to-end: "My Delegation" (school, address, preferences, advisors list, status). Edits go through `DelegationService.UpdateDelegation` with `expected_version`.
- Admin: "Pending delegations" list using `GSI2` status filter.

**Verification:** Round-trip a delegation edit; observe optimistic-lock 409 by hand-editing through two browser tabs.

### M5 — Site shell + Decap CMS wired up

Goal: A non-developer can edit landing-page content at `cms.numun.org`, and changes deploy.

- Astro site with brand tokens in `tailwind.config.js` — **this is where the Northwestern brand decisions land** (open item below).
- Decap CMS `config.yml` collections per CMS_CONTENT_MODEL.md: `pages/`, `leadership/`, `news/`, `past-conferences/`, `awards-archive/`, `background-guides/`, `faq/`, `config/`, `uploads/`. `publish_mode: simple`.
- **CMS OAuth proxy on the Lambdalith**, mounted as plain HTTP routes on the same `ServeMux` *outside* the Connect router: `GET /cms-oauth/auth`, `GET /cms-oauth/callback`. HMAC-signed `state`, signed cookie, `postMessage` to `https://cms.numun.org`.
- Manual setup: register the GitHub OAuth App (callback `https://api.numun.org/cms-oauth/callback`, scope `repo`), store client id + secret as SSM `SecureString` parameters `/numun/prod/cms_oauth/client_id` and `/cms_oauth/client_secret`. Captured in `/docs/cms-oauth-app-setup.md` (M5 fills out the M0 stub).
- `.github/workflows/site.yml` runs on `/site/**` and `/content/**` pushes: fetch `PublicService.GetActiveConference`, write `/content/_generated/active-conference.json`, build Astro, `aws s3 sync` to `numun-org-site`, invalidate CloudFront. Branch protection on `main` carries an exception allowing direct commits to `/content/**` (Decap requirement; documented as accepted risk per SECURITY.md §6.4).
- Sanitize Markdown with `rehype-sanitize`; inline HTML stripped.
- `/docs/cms-editor-onboarding.md` fills out (the audience is non-technical NUMUN leadership).

**Verification:** Log into `cms.numun.org` as a non-developer GitHub user; edit a leadership entry; watch GitHub Actions deploy; see the change at `numun.org`.

### M6 — Bulk delegate import

Goal: An advisor uploads a CSV/XLSX or pastes a Google Sheets URL, previews the parsed rows, and commits.

- Protos: `delegates.proto` with `ListDelegates`, `GetDelegate`, `CreateDelegate`, `UpdateDelegate`, `DeleteDelegate`, `CheckIn`, `PreviewUpsertDelegatesBulk`, `UpsertDelegatesBulk`.
- Repositories for `Delegate`, `BulkImportPreview`, `BulkImportJob`.
- Parser layer in `/api/internal/parse/`: CSV (stdlib), XLSX (`xuri/excelize/v2` — pending final selection; see ambiguities), Google Sheets via the safe-HTTP-client wrapper.
- `/api/internal/httpclient/safe.go`: SSRF guardrails per SECURITY.md §2.7 (host allowlist `docs.google.com` + `*.googleusercontent.com`, private-IP block, 5s connect / 10s overall timeout, no cross-origin redirects). Lint-enforced against direct `net/http.Client` usage.
- S3 presign endpoints for the `bulk-delegates/<userId>/<uuid>.{csv|xlsx}` key shape; 10-min presign TTL; 5 MB max via Content-Length-Range; 30-day bucket lifecycle.
- Commit path: TransactWriteItems batched to 25 items, splitting across batches up to the 100-op limit; if exceeded, write a `BulkImportJob` and process sequentially. Soft-delete via `isDeleted=true` (Full-sync mode).
- XLSX macro rejection (`xl/vbaProject.bin` check).
- Audit events: `bulk_import_previewed`, `bulk_import_committed` per AUTH.md §11.
- Rate limit: 10 previews + 10 commits / hour / advisor.
- Portal: upload-or-paste → preview table → confirm → progress + result.

**Verification:** Upload a 200-row CSV; observe preview; commit; verify delegates listed. Run a 600-row import to exercise multi-batch path.

### M7 — Committees, positions, assignment algorithm

Goal: Admin defines committees/positions; algorithm produces a proposal; admin approves it.

- Protos: `committees.proto` (CommitteeService + PositionService), `assignments.proto` (AssignmentService + AssignmentRunService).
- Repositories for `Committee`, `Position`, `Assignment`, `AssignmentRun`. Position validator: `dualDelegation ⇒ maxDelegates == 2`.
- `/api/internal/domain/assignment/` implements the algorithm: Phase A (dual-delegation seeding), Phase B (greedy with deferred-delegate backtracking, 1000-attempt cap), Phase C (2-opt local search, 15s budget), Phase D (validate H1–H6, attach score + reason). Deterministic; canonical seed = `hash(conferenceId)`; re-shuffle uses `hash(conferenceId, runOrdinal++)`.
- Concurrency: conditional write on `AssignmentRun` with `status=running` enforces single-run-at-a-time; `GSI2` PK = `CONF#<id>#ASSIGNMENT_RUN_STATUS#<status>` lookup before start.
- Lambda config: API Gateway 29s ceiling; algorithm soft cap 20s; Lambda memory bumped to 2048 MB for this code path (split into a dedicated function if the cold start of bumping the whole Lambdalith proves wasteful — re-evaluate after first run).
- API surface per ASSIGNMENT_ALGORITHM.md §5: `Propose` (with `dry_run` and optional `seed`), `Approve`/`Unapprove`, `UpdateAssignment` (manual edit). `AssignmentRunService.GetCurrentRun` for in-flight visibility.
- Audit events: `assignment_approved`, `assignment_unapproved`, `assignment_manually_edited`.
- Portal: Committees admin (CRUD with positions nested), Assignment Studio (run proposal, view proposal, edit, approve in bulk).

**Verification:** Use the seed dataset; run `Propose dry_run=true`; inspect the result; run for real; approve all; observe assignments under `/delegation/.../assignments`.

### M8 — Payments ledger

Goal: Staff records payments; balances + paid-in-full reflect ledger.

- Proto: `payments.proto` (`PaymentService`).
- Repository for `PaymentRecord`. Append-only ledger; `Delegation.balanceDue` + `paidInFull` updated transactionally with the new ledger row (TransactWriteItems).
- Audit event: `payment_recorded`.
- Portal: payments tab on the delegation view; admin-only RecordPayment form.
- CSV export shim: `GET /v1/exports/payments.csv` per API.md §12.

**Verification:** Record a charge + two partial payments; balance + paid-in-full flip correctly.

### M9 — Email pipeline (worker + feedback + templates)

Goal: Triggered events produce delivered emails; bounces/complaints suppress future sends.

- `email-worker` Lambda (`/api/cmd/email-worker/`): SQS-triggered on `numun-prod-email-send`, 60s visibility, max-receive 3, DLQ `numun-prod-email-send-dlq`. Idempotency by `clientToken` lookup against `EmailEvent`. Renders templates and calls SES.
- `email-feedback` Lambda (`/api/cmd/email-feedback/`): SNS-triggered on `numun-prod-email-feedback`. Resolves user by recipient email; flips `User.emailStatus` for hard bounces and complaints; writes `EmailEvent` rows.
- Templates under `/api/templates/email/` with `_layout.html.tmpl` + `_layout.txt.tmpl` and per-kind files for: `delegation_approved`, `delegation_rejected`, `payment_recorded`, `bulk_import_committed`, `assignment_run_completed`, `scope_role_changed`, `new_registration_summary`, `announcement`. Each renders HTML + plaintext; `multipart/alternative` always.
- New-registration debounce: `NotificationDedupe` partition `NOTIFY_DEDUPE#new-registration#<conferenceId>` with 15-min TTL; conditional `PutItem`-first-wins enqueues a 900s-delayed SQS message.
- List-Unsubscribe header + handler honoring `User.announcementsOptIn`.
- Wire existing M3/M8 audit-event writers to enqueue SQS sends.
- Protos: `announcements.proto` (`Send`, `PreviewSendAudience`, list/get), `email_health.proto` (`ListSuppressed`, `Unsuppress`).
- Admin email-health screen in the portal.
- MailHog substitution for SES in `make dev`: app sends via the LocalStack SES endpoint; LocalStack forwards SMTP to MailHog for inspection.
- Begin DMARC progression schedule: 2–4 weeks at `pct=10`, then `pct=100`, then `p=reject; pct=100` (tracked in M12).

**Verification:** Approve a delegation; advisor receives a real email in prod; complaint webhook flips `emailStatus`; subsequent sends suppressed; admin unsuppresses; sends resume.

### M10 — Day-of features

Goal: Staff check in delegates; assignment approve/unapprove UX is solid for live use.

- `DelegateService.CheckIn` handler + audit; portal scan/search-and-check-in screen.
- Assignment approve/unapprove polish: bulk select, last-minute swap UX, edge cases (re-approve after manual edit).
- Stress-test the scope helpers with the staff-staffer (case c) committee path.

**Verification:** Live-run the seed conference: check in delegates, swap assignments, observe audit-log entries.

### M11 — Post-conference

Goal: Awards captured; CSV exports cover everything needed for post-conference paperwork.

- `AwardService` (CRUD).
- Audit events: `award_created`, `award_modified`, `award_deleted`.
- `ExportService` parallel HTTP routes for assignments, delegates, payments (BOM + CRLF, scope-filtered server-side).
- Public awards listing on the site (CMS-managed `awards-archive/` collection populated from this year's data).

**Verification:** Generate a per-conference awards page; download all three CSVs; spot-check column completeness.

### M12 — Hardening

Goal: All the SECURITY.md operational controls actually exist.

- Rate-limit middleware: per-IP 60/min, per-user 300/min, `PublicService` 60/min/IP, bulk-import limits enforced (some live earlier; this is the full audit pass).
- All nine runbooks under `/docs/runbooks/` filled out: `account-takeover.md`, `data-breach-suspected.md`, `site-defacement.md`, `email-reputation-collapse.md`, `ddos-or-api-abuse.md`, `sign-up-abuse.md`, `breakglass-access.md`, `mfa-enrollment.md`, `first-admin-bootstrap.md` (latter two already exist from M2; finalize content).
- Slog redaction wrapper + Sentry `BeforeSend` scrubber audited against the field allowlist.
- DMARC tightening completed (`p=reject; pct=100`).
- HSTS preload submission (after 30 days of stable deploy).
- SES sandbox-exit confirmed completed (should be done by now; verify).
- govulncheck + pnpm audit gating in CI.
- Backup verification: do a restore drill of DDB PITR into a side table.
- **Idempotency-Key middleware** for mutating RPCs. ✅ Implemented as the in-flight lock depth (`api/internal/middleware/idempotency`): a 60s `IDEMPOTENCY#<key>` marker rejects concurrent retries with 409 `already_exists`; completed-response replay was not built. See plan ambiguity #12.

**Verification:** Walk each runbook against a tabletop exercise; confirm alarms fire on injected failures.

### M13 — Post-M12 cleanup

Goal: Pay down the small set of follow-ups discovered during the M12 dep-audit pass. Nothing here blocks launch; each item is independently shippable.

- **`@numun/cms` build script.** ✅ Resolved. The CMS deploy workflow (`.github/workflows/cms.yml`) already performs placeholder substitution + `aws s3 sync` + CloudFront invalidation end-to-end; the `node scripts/build.mjs` line in `cms/package.json` was a dead reference only hit by the workspace-wide `pnpm -r run build`. Dropped the `scripts` block from `cms/package.json` so `pnpm -r --if-present run build` skips cms cleanly.
- **Astro 7-beta → stable.** ✅ Resolved. Bumped to `astro@7.4.13` with `@astrojs/mdx@8.1.6`, `check@0.9.12`, `rss@4.0.19`, `sitemap@3.7.6`, `markdown-remark@7.3.10`; clears the transitive high-severity audit findings that had started failing CI.
- **Vite 9 readiness.** Astro internals use `resolve.alias.customResolver`, which Vite 8 deprecates and Vite 9 will remove. Astro's responsibility; track upstream.
- **Markdown processor.** Astro 7 deprecated the top-level `markdown.remarkPlugins` / `rehypePlugins` in favor of a fully-composed `markdown.processor` from `unified()`. Already migrated in M12 dep-audit; revisit if the surface grows beyond `rehype-sanitize`.
- **Sentry follow-ups.** Once the project's SENTRY_DSN secrets are populated per [docs/runbooks/sentry-setup.md](./docs/runbooks/sentry-setup.md), validate the BeforeSend redaction in production with the smoke-test from [docs/runbooks/operational-launch-checklist.md](./docs/runbooks/operational-launch-checklist.md) §5.
- **Optional: backwards-compat audit gate.** `pnpm audit --audit-level=high --prod` currently passes (1 low + 1 moderate remain). Re-evaluate periodically; the moderate is in a transitive of `@astrojs/check` and will clear when the ecosystem releases drop their beta-tag.

**Verification:** Workspace-wide `pnpm run build` succeeds across all packages.

### M14 — Version-controlled environment config

Goal: Move per-environment configuration out of GitHub Environment variables and into the repo, with secrets centralized in SSM Parameter Store. Eliminates "config drift" failure modes like the M12 launch incident where `vars.AWS_REGION` was unset and four deploy workflows silently failed for two pushes before anyone noticed.

The four deploy workflows (`api.yml`, `portal.yml`, `site.yml`, `cms.yml`) stay separated — the deploy targets (Lambda+SAM vs. S3-sync) are different enough that one-per-stack is clearer than a matrix.

#### Storage shape

- **`infra/envs/<env>.yaml`** — one file per environment (`test`, `prod`), version-controlled. Carries the stable identifiers:
  ```yaml
  ENV_NAME: test
  ENV_SUBDOMAIN: test         # empty for prod
  ROOT_DOMAIN: numun.org
  APEX_DOMAIN: test.numun.org
  AWS_REGION: us-east-2
  AWS_ACCOUNT_ID: "034083889387"
  ALARM_EMAIL: noah@alvarado.dev
  SAM_ARTIFACTS_BUCKET: numun-test-sam-deploys-034083889387
  ```
  Each deploy workflow loads it via `yq` (one-liner; pre-installed on `ubuntu-latest`):
  ```bash
  set -a; eval "$(yq '. | to_entries | .[] | "export " + .key + "=" + (.value | @sh)' infra/envs/$ENV.yaml)"; set +a
  ```
- **`aws cloudformation describe-stacks`** for stack outputs (cert ARNs, hosted-zone ID, Cognito IDs, CloudFront distribution IDs, deploy-role ARNs). Read live at deploy time rather than mirrored into config. The stack is the source of truth; CFN drift is impossible by construction.
- **SSM SecureString `/numun/${env}/...`** for secrets. Already used by the application (cms_oauth, email/unsubscribe, github_app); extend to anything that needs to survive across local dev + CI + Lambda runtime.
- **GitHub Secrets**: emptied. Only retained for secrets where SSM can't reach (none today; possibly a future "break-glass" PAT for repo-write actions).

#### Scope of work

1. ✅ **`infra/envs/test.yaml` and `infra/envs/prod.yaml`** — written. Test populated; prod is a stub with placeholders. Account-level identifiers that don't live in any SAM stack (HOSTED_ZONE_ID, API_CERTIFICATE_ARN, CDN_CERTIFICATE_ARN) ended up in the env YAML alongside the env-shape fields.
2. ✅ **Workflow loader** — `scripts/load-env.sh` reads the env YAML and writes `KEY=value` to `$GITHUB_ENV`. All four deploy workflows (`api.yml`, `portal.yml`, `site.yml`, `cms.yml`) plus `infra.yml` now invoke it.
3. ✅ **Stack-output lookup** — `scripts/load-stack-outputs.sh` runs `aws cloudformation describe-stacks --query Outputs` and writes each output to `$GITHUB_ENV` (optional prefix arg). Workflows pull `numun-${env}-base-data` (Cognito IDs, bucket ARNs, table name) and `numun-${env}-base-cdn` (distribution IDs). Deploy-role ARNs are derived from `arn:aws:iam::${AWS_ACCOUNT_ID}:role/numun-${ENV_NAME}-deploy-<stack>` (naming convention in `infra/bootstrap/oidc-roles.yaml`) so the chicken-and-egg of "need credentials to read outputs that include role ARN" is sidestepped.
4. ✅ **Sentry-DSN migration (API)** — `SentryDsn` SAM parameter dropped; `SENTRY_DSN` env-var threading removed from all 4 Lambda functions in `infra/api/template.yaml`. `observability.InitFromEnv` now resolves DSN from `SENTRY_DSN` env var first, then falls back to SSM at `/numun/${ENV}/sentry/dsn` (1-second timeout, best-effort — any failure means Sentry-disabled, never a process crash). Lambda IAM wildcard `ssm:GetParameter` on `/numun/${env}/*` already covers this.
4a. ✅ **Sentry-DSN migration (portal)** — portal workflow reads the DSN via `aws ssm get-parameter`; the portal-deploy role's `ssm:GetParameter` on `/numun/${env}/sentry/*` is in `oidc-roles.yaml` and deployed to `numun-test-oidc-roles` (verified 2026-11-24).
5. ✅ **Decommission GitHub Environment variables** — `gh variable list --env test` is empty and all four deploy workflows are green on `test`. `BILLING_THRESHOLD_USD` moved from `vars.` into the env YAMLs.
6. ✅ **Update runbooks**:
   - `fresh-environment-deploy.md`: "set GitHub env variables" → "author `infra/envs/<env>.yaml`".
   - `sentry-setup.md`: "create env-scoped GitHub secret" → "create `/numun/${env}/sentry/dsn` SSM SecureString".
   - `operational-launch-checklist.md` §5: Sentry verification updated.
7. ⏸ **Bring `infra/bootstrap/oidc-roles.yaml` into the `infra.yml` workflow** — threat model written in SECURITY.md §3.2.1. Recommendation: keep break-glass for bootstrap. The review surfaced a more urgent gap (unprotected `test` environment + deploy-api can mint an admin role) whose three fixes must land before any CMS editor is onboarded.

#### Constraints + risks

- **Account ID disclosure**: `AWS_ACCOUNT_ID` ends up in version control. Already disclosed in `infra/bootstrap/oidc-roles.yaml`; not a new exposure. If the repo ever goes public, this is the kind of value worth re-evaluating.
- **Migration is per-env**: `test` is the only live env today, so the workflows do a hard cut to the new path (no dual-mode). When `prod` is provisioned, its env YAML must be populated before its first deploy; until then `scripts/load-env.sh prod` prints empty values and the deploy fails downstream with a clear `sam`/`aws` error.
- **Local dev unchanged**: `make dev` continues to use `.env.local` (gitignored). The new YAMLs are for CI deploys; the local prod-mirror doesn't read them.
- **Cost**: SSM Parameter Store standard tier is free up to 10,000 params + free `GetParameter` calls below 40 TPS. Our footprint is tens of params and dozens of reads/month. Net cost: $0/mo.

#### Verification

- `gh variable list --env test` returns no migrated entries (only secrets remain, if any).
- `aws ssm get-parameter --name /numun/test/sentry/dsn --with-decryption` returns the configured DSN.
- A clean PR-and-deploy cycle from a freshly-cloned repo (no GitHub env vars touched) produces a working `test` deploy of all four stacks.
- Sentry events flow from `test` after the migration (smoke per `operational-launch-checklist.md` §5).

**Verification:** `scripts/verify-deploy.sh` (M2.7) round-trip succeeds against the migrated `test` env with zero GitHub-variable reads.

### M15 — Replace table Scans with indexed lookups

✅ Done 2026-11-24. GSI3 keys on the existing `entity`/`id` attributes, so DynamoDB backfilled it at index creation and no migrator was needed (that replaced scope items 1–4 below). `scanFirst` is gone, and `dynamodb:Scan` is removed from every Lambda role and the boundary. EmailEvent client tokens use a sparse GSI1 key. Users and conferences are listed via GSI3 and filtered in memory, since both collections are small. Integration tests: `api/internal/store/entity_index_test.go`. The DDB Local run also turned up and fixed `UpdatePayment` writing the reserved word `reference` unaliased.

Goal: Every hot-path read is a `GetItem` or `Query`. Today a family of by-id lookups resolves child entities with a full-table `Scan` + `FilterExpression` because RPCs carry only the entity id, not its parent key. Surfaced in `test` on 2026-11-24: those Scans also set `Limit: 1`, which DynamoDB applies *before* the filter, so `GetDelegation` / `UpdateDelegation` returned `not_found` once the table had more than a handful of rows. PR #10 stopgapped it with `scanFirst` (`api/internal/store/scan.go`), which pages until a match — correct, but every call reads the table end to end and cost/latency grow linearly with table size.

#### Inventory

- **By-id Scans (via `scanFirst`):** `FindDelegationByID`, `FindDelegateByID`, `FindCommitteeByID`, `FindPositionByID`, `FindAssignmentByID`, `FindAwardByID`, `FindPaymentByID`, `GetAssignmentRun`. Called from scope helpers and most mutating handlers, so they sit on nearly every request.
- **Other lookups via Scan:** `FindActiveConference` (public site + portal home), `FindUserByEmail` (two Scans; bounce handling), `FindEmailEventByClientToken` (email-worker dedupe, one per send).
- **Unpaginated list Scans** — read only the first 1 MB page and silently truncate past it: `ListSuppressedUsers`, `ListUsersByRole`. `ListConferences` scans with `Limit = pageSize` + filter, so pages can come back short or empty while a cursor is still returned.

#### Scope of work

1. **`GSI3` (sparse, `KEYS_ONLY`) — "by id".** `GSI3PK = <ENTITY>#<id>`, `GSI3SK = META`, set on Delegation, Delegate, Committee, Position, Assignment, Award, PaymentRecord, AssignmentRun. `Find*ByID` becomes `Query GSI3` → `GetItem` on the base key. Add to `infra/base-data` and `docs/DATA_MODEL.md` §5; GSI creation is online. Cost: one extra index write per entity write, keys-only storage — pennies/yr at NUMUN scale.
2. **Other lookup keys on the same index** (or GSI1 where the item has no GSI1 entry): `USER_EMAIL#<lower>` on User, `EMAIL_TOKEN#<token>` on EmailEvent, and `CONF_STATUS#<status>` on Conference for `FindActiveConference` / `ListConferences` (Query + real cursor instead of Scan).
3. **Role/suppression listings:** a `ROLE#<role>` and `EMAIL_SUPPRESSED` GSI key on User, or at minimum paginate the Scan to completion.
4. **Backfill.** One-shot `cmd/seed`-style migrator that rewrites existing rows with the new keys (idempotent; conditional on `version`). Run per env before the code that depends on the index ships, then flip the store methods.
5. **Retire `scanFirst`** once no callers remain; keep `dynamodb:Scan` in `ApiFunctionRole` only if a residual admin-only path needs it, otherwise drop it from the role and the Lambda boundary.

#### Verification

- `grep -rn 'DDB.Scan\|scanFirst' api/internal/store` returns nothing outside an explicitly-justified admin path.
- Store integration tests (DDB Local) seed >1 MB of decoy rows and assert every `Find*` / list method still returns the right item and complete pages.
- `ConsumedCapacity` on a `GetDelegation` call in `test` is a constant handful of RCUs regardless of table size.

### M16 — Portal-native MFA

Goal: Users set up, use and replace a TOTP authenticator in the portal, and every staff account must have one. Replaces the AWS CLI flow in `docs/runbooks/mfa-enrollment.md` and closes the two MFA items in SECURITY.md §10 (enrollment UI, enforcement for staff).

#### Decisions

- **TOTP only.** The pool already allows `SOFTWARE_TOKEN_MFA` with `MfaConfiguration: OPTIONAL`, and stays `OPTIONAL`. No SMS, email codes, passkeys or backup codes (Cognito has no backup codes).
- **Required for `staff-admin` and `staff-staffer`; opt-in for advisors.** Enforced by an API session gate rather than Cognito, so advisors aren't forced.
- **No self-service disable.** Once a user turns MFA on it stays on (`MfaLocked`) until an admin resets it.
- **Replacing an authenticator is self-service with step-up.** The user re-enters their password and a current code, and the API checks both with Cognito itself, without a device key, so a remembered browser can't skip the code.
- **Admin reset lives on `/admin/staff`**: a button on each staff row (not your own) and a "reset an advisor's MFA" form that takes an email. Advisors are told to email registration@numun.org from their account address. The CLI runbook remains the break-glass path for a sole admin.
- **Trusted browsers** for all roles, for 30 days, with the expiry tracked by the API.
- **Audit log only**, no notification emails.
- **Tokens stay off the browser.** Setup, replacement and reset go through the API using the session's cached Cognito access token. Only the sign-in TOTP challenge goes browser → Cognito, like the password step today.

#### Constraints found while planning

- **Replacing can drop the old secret.** `AssociateSoftwareToken` may disassociate the existing secret if the new one is never verified, leaving the account without MFA. So step-up is checked server-side, `BeginEnrollment` refuses when Cognito says MFA is already on, and `MfaLocked` forces re-enrollment if MFA disappears.
- **Remembered browsers change token refresh.** Once the pool's `DeviceConfiguration` is on, refresh needs the browser's device key, so `Session` stores it. Turning it on before the portal sends device keys ends every new session after an hour.
- **The Cognito library caches tokens in localStorage.** `portal/src/lib/cognito.ts` passes no `Storage`, so `amazon-cognito-identity-js` falls back to localStorage, contradicting AUTH.md §5.3. A storage adapter that persists only device keys fixes this, and trusted browsers need it anyway.
- **IAM.** Cognito calls authorized by the user's access token need no IAM. The `Admin*` calls do, and the API role is capped by `numun-${Env}-lambda-boundary` in `infra/bootstrap/oidc-roles.yaml`, which is a break-glass deploy.
- **`infra.yml` deploys base-data on merge**, so the `DeviceConfiguration` change is sequenced by merge order.
- **`Exchange` reads MFA state with `AdminGetUser`**, not the access token: the e2e test "the API only accepts genuine ID tokens" posts a placeholder access token.

#### Phase 0 — Spike

In a throwaway user pool in the test account (deleted afterwards), confirm:

1. Whether the old secret still works after an unverified `AssociateSoftwareToken`.
2. That `amazon-cognito-identity-js` finds the cached device key on the next sign-in when the username is an email, and answers `DEVICE_SRP_AUTH` itself.
3. That the library caches tokens in localStorage today.
4. That `REFRESH_TOKEN_AUTH` needs `DEVICE_KEY` once remembering is on.
5. That the pool's feature plan supports remembered devices, and the name of the remembered-status attribute `GetDevice` returns.

#### Scope of work

Ships as five PRs, in this order.

**PR-0 — Permissions boundary (break-glass deploy; blocks PR-A).**

1. Add `cognito-idp:AdminSetUserMFAPreference`, `AdminListDevices` and `AdminUpdateDeviceStatus` to `LambdaExecutionBoundary` in `infra/bootstrap/oidc-roles.yaml`, and deploy it to `test` under break-glass. Prod picks it up at PROD_PLAN.md R3.

**PR-A — Contract, data, API and fake Cognito.**

2. Protos, all additive: a new `mfa.proto` with `MfaService` (`GetMfaStatus`, `BeginEnrollment`, `CompleteEnrollment`, `BeginReplacement(password, current_code)`, `ForgetTrustedDevice`); `ExchangeRequest.device_key = 6` and `remember_device = 7`; `User.mfa_enabled = 12`; `GetMeResponse.mfa_enrollment_required = 2`; `UserService.ResetUserMfa` taking a user id or an email.
3. Domain and store: `User.MfaEnabled`, `MfaEnabledAt`, `MfaLocked` and `TrustedDevices` (device key → name, remembered-at), written with targeted updates (the `AddDismissedAward` pattern); `Session.DeviceKey` and `Session.DevBypass`; audit kinds `mfa_enabled`, `mfa_replaced`, `mfa_reset`, `mfa_step_up_failed`, `mfa_device_remembered`, `mfa_device_forgotten`, `mfa_dropped_detected`.
4. `api/internal/auth/cognito.go`: `GetMfaState(sub)` via `AdminGetUser`; token-authorized associate, verify and enable, plus get and set a device's remembered status; `StepUpTotp` (password sign-in without a device key, answer `SOFTWARE_TOKEN_MFA`, revoke the refresh token it got); `AdminDisableMfa` and `AdminUnrememberDevices`; `RefreshAccessToken` sends `DEVICE_KEY` when one is stored.
5. `api/internal/auth/mfa.go` with pure decision functions. Middleware refreshes with the device key, and a session that needs enrollment may only call `UserService/GetMe`, `MfaService/GetMfaStatus`, `BeginEnrollment`, `CompleteEnrollment` and `AuthService/Logout`; anything else gets `failed_precondition` `mfa_enrollment_required`. Dev-bypass sessions are exempt.
6. `Exchange`: reconcile the MFA mirror with Cognito (enrolled via CLI → enable and lock; locked but gone → `mfa_dropped_detected` and force re-enrollment); handle trusted browsers (an expired remembered device is marked not remembered, its refresh token revoked, and `Exchange` returns `failed_precondition` `device_trust_expired`; only an untrusted device can be remembered, so trust is never extended); store the device key; add `mfa=totp|device|none` to the `sign_in_succeeded` metadata.
7. `api/internal/handlers/mfa.go`, and `UserService.ResetUserMfa` (`auth.MustBeStaffAdmin`, never yourself, email resolved via `store.FindUserByEmail`). The `otpauth` URI is built server-side from `MFA_ISSUER`.
8. Redact `secret_code`, `otpauth_uri` and `current_code` in `api/internal/log/redact.go`.
9. `infra/api/template.yaml`: the three IAM actions, `MFA_ENFORCE_STAFF=false` and `MFA_ISSUER`. Mirror them in `scripts/dev.env` and the e2e API env (with `MFA_ENFORCE_STAFF=true`).
10. `e2e/fakes/server.ts`: MFA fields on `AdminGetUser` and every new operation; device keys on sign-in; `DEVICE_SRP_AUTH` with a loose signature check; refresh requires `DEVICE_KEY` only for tokens issued with one. Add a shared `e2e/support/totp.ts` and a `totpSecret` option on `putCognitoUser`.
11. Update AUTH.md, DATA_MODEL.md and API.md.

**PR-B — Portal and e2e specs (after PR-A deploys).**

12. `portal/src/lib/cognito.ts`: the device-key-only storage adapter plus a purge of cached tokens; a TOTP challenge result (also after `NEW_PASSWORD_REQUIRED`); `submitTotpCode`; pass the device key to `Exchange`.
13. `SignIn.tsx`: a code step with "Trust this browser for 30 days", retrying without the device key on `device_trust_expired`.
14. `QrCode` (`uqr`, rendered as SVG without `innerHTML`) and `TotpEnrollment` components; `/profile/security` (status, set up, replace with step-up, trusted browsers, how to get a reset); a forced `/setup-mfa` page reached from `AppShell` and a transport interceptor.
15. `AdminStaff.tsx`: an MFA column, a Reset MFA button on each row except your own, and the advisor reset-by-email form.
16. `e2e/tests/mfa.spec.ts`, and the invited-staffer flows in `auth.spec.ts` and `admin-pages.spec.ts` updated to go through `/setup-mfa`.

**PR-C — Remembered browsers (merge only after PR-B is live; deploys on merge).**

17. `DeviceConfiguration` on the pool in `infra/base-data/template.yaml` (`ChallengeRequiredOnNewDevice: false`, `DeviceOnlyRememberedOnUserPrompt: true`), and add it to the fields-to-preserve list in `fresh-environment-deploy.md` T1.

**PR-D — Enforce for staff and update user docs.**

18. Set `MFA_ENFORCE_STAFF=true`. Update SECURITY.md (§4.2, the §7.1 runbook table, §9 and §10), `mfa-enrollment.md` (break-glass recovery only) and the runbooks README, `account-takeover.md`, `data-breach-suspected.md`, `first-admin-bootstrap.md`, DEVELOPERS.md, PROCEDURES.md (§1.1, §1.2, §8, §9, §10) and PROCEDURES_ADMIN.md (§1.2 plus a reset procedure).

#### Constraints + risks

- **Advisor reset requests** need an identity check: the request must come from the account's email address, followed by a call to the phone number on file (PROCEDURES_ADMIN.md).
- **Device records accumulate** in Cognito, one per browser. Fine at NUMUN's scale; prune unremembered ones later if needed.
- **Cost**: TOTP, device tracking and the extra Cognito calls are free. Net cost: $0/mo.

#### Verification

- `make proto`, `make lint` (includes staticcheck), `make lint-proto`, `make typecheck`, `make test`, `make sam-validate` and `scripts/check-scope-helpers.sh` pass.
- `cd api && go test ./internal/auth ./internal/handlers` covers the session gate and its allowlist, the 30-day expiry with an injected clock, and remembering never extending trust.
- Vitest: the storage adapter persists only device keys.
- `make e2e ARGS="tests/mfa.spec.ts"`, then the full `make e2e`; "the API only accepts genuine ID tokens" still passes.
- After PR-0, the IAM policy simulator allows `AdminSetUserMFAPreference` for `numun-test-api-execution`.
- On `test` after PR-C: the QR scans in 1Password and Google Authenticator; a trusted browser skips the code; replace and admin reset work; localStorage holds only device keys; CloudWatch and Sentry show no passwords or secrets.

---

## Inter-milestone dependencies

```
M0 ── M1 ── M2 ── M2.7 ── M3 ── M4 ── M6 ── M7 ── M10 ── M11 ── M12
            │             │     │     │     │
            │             └──── M5    │     │
            │                   │     │     │
            │                   │     │     M8
            │                   │     │
            │                   └─── M9 (triggered by M3/M8/M7 events; templates can land later)
            │
            (M2 has internal M2.5 SES-Cognito wiring step that depends on M1's
             SES domain identity verification done as an out-of-SAM manual step.
             M2.7 reshapes the prod AWS account into a `test` staging environment
             and parameterizes the IaC so a future real-prod stack can come up
             in a new account.)
```

Critical chains:
- **M2 blocks M2.7, M3, M4** (auth needed for both).
- **M2.7 blocks M3** only in the sense that M3's new entities should land on the renamed table — it isn't a hard sequencing requirement on the code, but is on the runtime resource shape.
- **M3 blocks M4, M5, M6, M7, M8, M9** (entities + repos + scope helpers).
- **M5 needs the Lambdalith and PublicService deployed** (M3 slice), but is otherwise independent of M4 — can run in parallel.
- **M6 needs DelegateService (M3) + S3 uploads + safe-http-client.**
- **M7 needs committees + positions defined (M7 itself) and delegates populated (M6) to be runnable on real data, but the algorithm and protos can be built against synthetic data first.**
- **M9 needs M3 (User entity) and ideally M7/M8 audit-event writers in place to have real triggers, but the worker + feedback + template infrastructure can be built earlier.**
- **M1 SES domain identity** must be completed before M2's tail (M2.5 Cognito-SES wiring), or else prod is stuck on Cognito's 50/day default sender.
- **M16 needs M2's auth stack and the Lambda permissions boundary (SECURITY.md §3.2.1).** Its own five PRs ship in a fixed order (see M16).

Items that look like dependencies but aren't:
- M5 (CMS) and M4 (portal) are independent — they share only the Lambdalith host.
- M8 (payments) does not block M7 (algorithm).

---

## Within-milestone sequencing notes

Where the order matters:

- **Protos before code, code before tests.** Each milestone that introduces new RPCs: edit `.proto`, run `make proto`, commit generated code, then write the handler + test against the generated server stub. This catches breaking-change errors at the lint gate.
- **Repos before handlers.** Repositories with optimistic-lock + soft-delete plumbing land first; handlers wire them. The lint rule that flags handlers reading repos without a preceding scope check requires the scope helpers to exist before any handler is merged.
- **Audit-event writers as part of the same change.** Don't defer audit. Every mutating handler ships with its audit-event writer.
- **Manual AWS console / DNS / OAuth-app steps are runbook-first.** Write the runbook, then execute it, then commit the runbook with the verified-correct values inlined.
- **Cognito user pool changes are write-once-careful.** Custom attributes and password policy on a user pool are not freely editable after users exist. Get them right in M1.
- **SAM template edits are deploy-and-verify.** A bad SAM template can leave a stack in `UPDATE_ROLLBACK_FAILED`. Prefer small SAM PRs and check the CloudFormation console after each deploy.

---

## Forthcoming files to author

Per the design corpus, these documents are referenced but not yet written. The plan creates each as a one-paragraph **stub in M0** and **fills out per-milestone** when the corresponding feature lands:

| File | Filled in milestone |
|---|---|
| `/docs/runbooks/account-takeover.md` | M12 (auth context exists from M2; full content M12) |
| `/docs/runbooks/data-breach-suspected.md` | M12 |
| `/docs/runbooks/site-defacement.md` | M12 (depends on M5) |
| `/docs/runbooks/email-reputation-collapse.md` | M9 |
| `/docs/runbooks/ddos-or-api-abuse.md` | M12 |
| `/docs/runbooks/sign-up-abuse.md` | M12 |
| `/docs/runbooks/breakglass-access.md` | M1 (created when the IAM user exists) |
| `/docs/runbooks/mfa-enrollment.md` | M2 (Cognito pool live) |
| `/docs/runbooks/first-admin-bootstrap.md` | M2 (executed once for real) |
| `/docs/runbooks/dns-cutover.md` | M1 |
| `/docs/runbooks/ses-domain-setup.md` | M1 |
| `/docs/cms-editor-onboarding.md` | M5 |
| `/docs/cms-oauth-app-setup.md` | M5 |
| `/docs/seed-users.md` | M2 (advisor seeded earlier as part of M0 dev-loop; full content M2) |
| Privacy notice (CMS content) | M11 or earlier (required before public launch) |

---

## Risky / first-time-tricky items

Each of these is a known landmine; build a tiny end-to-end proof for it before relying on it in a real milestone.

1. **Cognito-via-SES wiring (M2.5).** The Cognito email config's `SourceArn` must be the **exact** ARN of the verified SES identity, not the friendly name. Misconfig silently disables outbound auth mail. Validate by triggering a real signup verification email after wiring.
2. **Decap OAuth `postMessage` handshake (M5).** Decap (at `cms.numun.org`) waits for a `postMessage` of the literal string `authorization:github:success:{"token":"..."}` from the popup. Wrong origin, wrong format, or stringly-typed JSON inside breaks the dance silently. Test by opening the popup with browser devtools attached.
3. **Connect + Lambda response shape (M0/M1).** `aws-lambda-go-api-proxy/httpadapter` must correctly stream the Connect responses — Connect uses chunked Transfer-Encoding for streaming RPCs in some modes. v1 has no streaming RPCs, but verify a non-streaming Connect call works end-to-end through API Gateway HTTP API → Lambda → adapter at the start of M1.
4. **Local API reachability (M0).** No longer applies: local dev runs the Go API as a plain HTTP server on the host (`make dev-api`, `LOCAL_HTTP=true`), not inside SAM Local's Docker containers, so `localhost:8000` reaches `dynamodb-local` directly. See INFRASTRUCTURE.md §4.
5. **CloudFront OAC vs. OAI (M1).** OAC is the current recommended pattern, but bucket policies + OAC permissions must be set together; an OAI lying around from copy-pasted templates causes 403s. Build the bucket + distribution + OAC in one SAM stack.
6. **GitHub OIDC trust policy (M1).** The IAM role's trust policy must constrain `token.actions.githubusercontent.com:sub` to the specific `repo:org/repo:ref:refs/heads/main` so a fork's workflow can't assume the role.
7. **ACM cross-region cert reference (M1).** SAM templates in `us-east-2` must reference the ACM cert ARN in `us-east-1` (CloudFront requirement) as a string parameter, not a `Ref`.
8. **SES sandbox-exit lag (M1→M2).** Approval can take a day or two and AWS sometimes asks follow-up questions. Submit at M1 to avoid blocking M2.
9. **DMARC tightening discipline (M1→M12).** Starting at `pct=10` is intentional; remember to actually step it up. Calendar reminders, not informal intent.
10. **DDB optimistic-lock 409 ergonomics (M3).** Returning `aborted` (HTTP 409) is correct, but the portal must distinguish version-conflict from CSRF-mismatch (both share 409 territory) and prompt re-fetch rather than retry blindly.
11. **`numun-org-uploads` presign + CORS (M6).** The bucket's CORS config must allow `PUT` from `https://portal.numun.org`. Easy to forget; test by hand.
12. **Algorithm 20s soft cap inside a 29s API Gateway ceiling (M7).** If the algorithm ever exceeds, the request returns a misleading API Gateway 504 with no diagnostic from Lambda. The 20s soft cap + Phase C 15s budget exist to guarantee headroom; respect them.
13. **Branch protection exception for `/content/**` (M5).** GitHub branch protection rules don't natively support path-based exceptions; the workaround is a "Restrict who can push to matching branches" allowlist with the Decap GitHub user explicitly listed, plus broad-PR-required for everything else enforced via CODEOWNERS / required reviews.
14. **Session refresh-token encryption at rest (M2).** DDB encrypts the table by default; the open item is whether to additionally application-layer-encrypt the token. M2 ships with DDB-default; SECURITY.md re-evaluates in M12.

---

## Ambiguities and decisions still needed

These are items the design docs leave open, marked TBD, or that downstream choices depend on. Each should be resolved before the milestone that needs it; calling them out here so they don't ambush an unsuspecting later milestone.

1. **Northwestern brand tokens (M5).** APPLICATION.md §2 commits to "extracting brand tokens into `tailwind.config.js`" but doesn't list the concrete values (exact purple hex(es), approved typeface families, type scale, spacing). Resolve before M5 ships the Astro shell. Source: https://www.northwestern.edu/brand/visual-identity/.
2. **`/docs/seed-users.md` exact roster (M0/M2).** DEVELOPERS.md references it but doesn't enumerate the users. Need three real seed users (advisor, staff-staffer with at least one delegation assignment and one committee assignment, staff-admin), their seed delegation, their pre-populated session cookie values for `DEV_BYPASS_AUTH=true`.
3. **`.env.local` schema (M0).** DEVELOPERS.md doesn't enumerate the local env vars. Minimum needed: `DEV_MODE`, `DEV_BYPASS_AUTH`, `AWS_REGION` (locally `us-east-2`), `AWS_ENDPOINT_URL_DYNAMODB`, `AWS_ENDPOINT_URL_S3`, `AWS_ENDPOINT_URL_SES`, `COGNITO_USER_POOL_ID` (unused locally), `SES_FROM_*` addresses, MailHog SMTP config. Author this with M0.
4. **`DEV_BYPASS_AUTH` middleware shape (M2).** The doc commits to the env var + `X-Dev-User-Id` header but doesn't specify whether scope helpers are bypassed too, whether CSRF is bypassed, or how the synthetic Session looks. Default proposal: scope helpers and audit logging still run; CSRF is skipped (no real cookie); a synthetic `Session` row is loaded for the named user. Confirm before M2.
5. **`ExportService` Connect RPC vs. only `GET /v1/exports/*.csv` (M8, M11).** API.md §16 explicitly flags this as undecided. Cheapest path: skip the RPC shim, keep only the HTTP routes. Decide before M8.
6. **XLSX library final choice (M6).** Design says `xuri/excelize/v2` is the candidate. Confirm + pin a specific version.
7. **`UpdatePayment` semantics (M8).** API.md lists it but DATA_MODEL.md treats `PaymentRecord` as append-only. The likely intent: edit only `notes` and `reference`; never `amount`, `kind`, `method`. Codify in the handler.
8. **First-admin bootstrap mechanic (M2).** SECURITY.md §7.1 lists the runbook but doesn't fix the procedure. Options: (a) `aws cognito-idp admin-create-user` via the break-glass IAM user; (b) a one-shot `bootstrap-admin` CLI tool in `/api/cmd/`. Recommend (a).
9. **`password_reset_completed` audit-event source (M2).** AUTH.md §13.2 leaves this open: Cognito doesn't emit a native trigger. Options: portal calls an `AuditService.RecordEvent` RPC after success, OR a Cognito post-authentication trigger detects the flow. Recommend the portal RPC (simpler).
10. **Application-layer encryption of Session refresh tokens (M2/M12).** SECURITY.md §10 leaves open. v1 lands without it; M12 confirms decision.
11. **License selection (any time before first external PR).** README.md flags this. Doesn't block any milestone.
12. **CSV-export idempotency-key TTL of 24h (M3).** API.md flags as a guess. Acceptable v1; tune later.
13. **Privacy notice content (before launch).** SECURITY.md §10. Required before opening signups beyond seed users.
14. **`security@numun.org` mailbox (any).** SECURITY.md §7.3 flags it. Operational, not a code decision.
15. **Branch-protection-vs-Decap reconciliation specifics (M5).** Path-based exception requires the workaround in §13 of risks above; confirm exact GitHub config before relying on it.
16. **Astro image optimization for CMS uploads (M11).** M5 ships plain `<img>` tags for CMS-hosted images. Upgrade path documented at https://docs.astro.build/en/guides/images/#using-images-from-a-cms-or-cdn: add `image.remotePatterns` (or `image.domains`) to `site/astro.config.mjs` and switch to `<Image>` for the perf win (WebP/AVIF, responsive `srcset`). Decide where binaries live for build-time access (symlink `site/public/uploads` → `../../content/uploads`, dedicated `aws s3 sync` step, or move to `assets.numun.org`). Revisit when galleries become content-heavy or Lighthouse flags it.

---

## Verification strategy

Per milestone, verification is the combination of:
1. **CI green** — lint, typecheck, unit tests, `buf lint`, `buf breaking`.
2. **Integration tests against LocalStack + DDB Local** — `make integration-tests`. Nice-to-have until M3, then mandatory for each repository.
3. **Hand-run of the milestone's primary user flow** through the portal in both `make dev` (local) and prod.
4. **Audit log spot-check** — every mutating action of the milestone produces the expected `AuthAuditEvent` row.
5. **Negative tests** — wrong scope returns `not_found`; missing CSRF returns `permission_denied`; expired Session returns `unauthenticated`. These three are the most-likely-broken paths; rerun them every milestone.

A milestone is **done** when steps 1–5 pass and any runbooks owned by the milestone are filled in (not stubs).
