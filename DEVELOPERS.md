# DEVELOPERS.md

This document orients a new contributor to the NUMUN repo and provides runbooks for development, testing, deployment, version control, and editor setup.

Operational runbooks ([docs/runbooks/](./docs/runbooks/README.md)):

- **Incident response:** [account-takeover](./docs/runbooks/account-takeover.md), [data-breach-suspected](./docs/runbooks/data-breach-suspected.md), [ddos-or-api-abuse](./docs/runbooks/ddos-or-api-abuse.md), [email-reputation-collapse](./docs/runbooks/email-reputation-collapse.md), [sign-up-abuse](./docs/runbooks/sign-up-abuse.md), [site-defacement](./docs/runbooks/site-defacement.md)
- **Setup / one-time:** [fresh-environment-deploy](./docs/runbooks/fresh-environment-deploy.md), [dns-cutover](./docs/runbooks/dns-cutover.md), [ses-domain-setup](./docs/runbooks/ses-domain-setup.md), [github-app-setup](./docs/runbooks/github-app-setup.md), [first-admin-bootstrap](./docs/runbooks/first-admin-bootstrap.md), [sentry-setup](./docs/runbooks/sentry-setup.md)
- **Privileged access:** [breakglass-access](./docs/runbooks/breakglass-access.md), [mfa-enrollment](./docs/runbooks/mfa-enrollment.md)
- **Operational walks:** [operational-launch-checklist](./docs/runbooks/operational-launch-checklist.md)

**Status note:** v1 is built and deployed to the `test` environment (`test.numun.org`); `prod` stands up from the same templates in a separate AWS account ([fresh-environment-deploy.md](./docs/runbooks/fresh-environment-deploy.md)). The design docs under `/docs` predate the code and still define the target shape — if the code and a doc disagree, fix whichever is wrong in the same PR.

For higher-level context, read [README.md](./README.md) and then [PROJECT.md](./docs/PROJECT.md) before diving in here.

---

## 1. Codebase orientation

Top-level directories:

```
/.github/      — CI + deploy workflows, CODEOWNERS
/.vscode/      — recommended extensions, editor settings, debug configs (§9)
/api/          — Go backend (api.numun.org); Connect/Protobuf service
/cms/          — Decap CMS static bundle (cms.numun.org)
/content/      — CMS-managed Markdown / images / PDFs
/docs/         — design docs, subsystem specs, runbooks, onboarding guides
/e2e/          — Playwright suite + fakes (Cognito, Google Sheets, GitHub)
/infra/        — AWS SAM templates (bootstrap, base-data, base-cdn, api, billing-alarm) + per-env params
/packages/     — shared workspace packages (tailwind-tokens: brand theme)
/portal/       — SolidJS SPA (portal.numun.org)
/scripts/      — dev/CI helpers (doctor, verify-deploy, scope-helper lint, break-glass)
/site/         — Astro static site (numun.org)
```

Hostnames above are for `prod`; other envs insert a subdomain (e.g. `portal.test.numun.org`).

Read [APPLICATION.md](./docs/APPLICATION.md) for the rationale.

Within `/api`:

```
/api
  /cmd/
    api/main.go                — Lambdalith entrypoint (API Gateway HTTP API → Connect → handlers)
    cognito-post-confirmation/ — Cognito trigger Lambda
    email-feedback/main.go     — SNS-subscribed Lambda for SES bounce/complaint events
    email-worker/main.go       — SQS-consumer Lambda for announcements + debounced summaries
    seed/                      — seeds DynamoDB Local (`make seed`)
  /internal/
    auth/                      — session middleware, Cognito verification, mustHaveScopeOn* helpers
    cms/, cmsoauth/            — GitHub App client for award → CMS sync; Decap OAuth proxy
    domain/                    — entity types, business logic, the assignment algorithm
    email/                     — SES send helpers, template rendering
    gen/                       — generated code from protos (committed to repo)
    handlers/                  — one file per service
    httpclient/                — hardened HTTP client wrapper (SSRF defense)
    log/                       — slog wrapper with redaction
    middleware/                — edge (origin verify, client IP), idempotency, rate-limit
    observability/             — Sentry init
    parse/                     — Google Sheets / CSV / XLSX parsing for bulk import
    store/                     — DynamoDB access patterns
  /proto/
    numun/v1/                  — Protobuf service & message definitions (source of truth)
    buf.yaml / buf.gen.yaml    — Buf config
  /templates/email/            — HTML + plaintext email templates
  go.mod / go.sum
```

Within `/portal`:

```
/portal
  /src/
    components/                — UI primitives (no external library)
    gen/                       — generated Connect clients + TS types (Buf output, committed)
    lib/                       — API client, Cognito, session, form schemas (Valibot), Sentry
    routes/                    — Solid Router route components
    index.css                  — imports brand tokens from @numun/tailwind-tokens
    main.tsx
  package.json
  vite.config.ts               — also the Vitest config
```

Within `/site`:

```
/site
  /src/
    components/                — Astro components
    data/, lib/                — build-time data loaders, URL helpers
    layouts/                   — Astro layouts (includes the brand layout)
    pages/                     — file-system routing
    styles/global.css          — imports brand tokens from @numun/tailwind-tokens
    content.config.ts          — content collections over /content
  astro.config.mjs
  package.json
```

---

## 2. Required tools

Install once:

| Tool | Version | How |
|---|---|---|
| Node.js | **26.15.0** (pinned in `.node-version`) | `fnm install` from repo root |
| pnpm | as pinned in `package.json` `packageManager` | `curl -fsSL https://get.pnpm.io/install.sh \| sh -` (Node 26 ships no corepack); if older than the pin, `pnpm self-update <version>` |
| Go | as pinned in `/api/go.mod` | https://go.dev/dl/ |
| AWS CLI v2 | 2.32+ (for `aws login`) | https://aws.amazon.com/cli/ |
| AWS SAM CLI | latest | `brew install aws-sam-cli` (macOS) |
| Docker Desktop | latest | https://www.docker.com/products/docker-desktop/ |
| Buf | latest | `brew install bufbuild/buf/buf` |
| `golangci-lint` | latest | `brew install golangci-lint` |
| `govulncheck` | latest | `go install golang.org/x/vuln/cmd/govulncheck@latest` |

Verify with `make doctor` (runs [scripts/doctor.sh](./scripts/doctor.sh), which checks each tool and the pinned versions).

---

## 3. First-time setup

```bash
# Clone and enter the repo
git clone <repo-url> numun-monorepo
cd numun-monorepo

# Pin Node version
fnm use   # reads .node-version → 26.15.0

# Install JS/TS dependencies across the workspace (also installs the lefthook pre-commit hooks)
pnpm install

# Initialize Go modules + verify
cd api && go mod download && go build ./... && cd -

# Check tool versions
make doctor

# Bring up the local prod mirror (containers + seed data)
make dev

# Then, each in its own terminal:
make dev-api      # Go API (plain HTTP server) on :3000
make dev-portal   # Vite dev server on :5173
make dev-site     # Astro dev server on :4321
```

Generated code from the protos is committed, so there's no codegen step on a fresh clone; run `make proto` only after editing a `.proto` (§6).

Once everything is up, the following are running locally (see [INFRASTRUCTURE.md §4](./docs/INFRASTRUCTURE.md)):

- `localhost:8000` — DynamoDB Local
- `localhost:4566` — LocalStack (S3, SQS, SNS; SES v1 stub)
- `localhost:3000` — Go API (the portal dev server proxies API paths here)
- `localhost:5173` — Vite dev server (portal)
- `localhost:4321` — Astro dev server (site)
- `localhost:1025` — Mailpit SMTP (captured emails for inspection)
- `localhost:8025` — Mailpit web UI

A first-time `make dev` may take several minutes (Docker pulls). Subsequent runs are fast.

---

## 4. Local development

### 4.1 The local prod mirror

[INFRASTRUCTURE.md §4](./docs/INFRASTRUCTURE.md) defines the local mirror. `make dev-api` runs the *same Go binary* as production, but as a plain HTTP server (`LOCAL_HTTP=true`) rather than behind the Lambda adapter, with its env from [scripts/dev.env](./scripts/dev.env) plus optional per-machine overrides in a gitignored `/.env.local` (see [.env.local.example](./.env.local.example)). The Vite dev server proxies API paths to it, so the portal and API share an origin and need no CORS — the job API Gateway does in prod. The Playwright suite runs the API the same way.

| Command | What it does |
|---|---|
| `make dev` | Recreates the Docker Compose containers (DynamoDB Local, LocalStack, Mailpit) and seeds them |
| `make dev-api` / `make dev-portal` / `make dev-site` | Go API (:3000) / Vite (:5173) / Astro (:4321) — one terminal each |
| `make dev-worker` | Runs the email worker against LocalStack SQS, delivering to Mailpit |
| `make api-restart` | Stops a running `make dev-api` and rebuilds + restarts it in the current terminal |
| `make dev-down` | Stops the containers |
| `make seed` | Seeds DynamoDB Local with a representative test dataset (idempotent) |
| `make reset` | Drops the DynamoDB Local + LocalStack volumes, recreates them, and re-seeds (`make dev` does this) |

### 4.2 Editing flow

- **Portal**: edit `/portal/src/...` → Vite hot-reloads in your browser.
- **Site**: edit `/site/src/...` or `/content/...` → Astro hot-reloads.
- **API**: edit `/api/...` → Ctrl-C and re-run `make dev-api` (or `make api-restart` from another terminal); there's no auto-reload.
- **Protos**: edit `/api/proto/...` → `make proto` → commit generated files → restart the API.

### 4.3 Testing as different users

The seed dataset includes representative users (one advisor, one staff-staffer, one staff-admin). Their IDs and example requests are in [seed-users.md](./docs/seed-users.md).

For Cognito flows locally, **we do not stand up a local Cognito.** Instead, with `DEV_BYPASS_AUTH=true` **and** `DEV_MODE=true` (set in [scripts/dev.env](./scripts/dev.env)), the API accepts an `X-Dev-User-Id` header and synthesizes a Cognito-shaped session for that user; `Exchange` also accepts dev tokens so you can mint a real session cookie. The API refuses the bypass unless both are set; never in production. To exercise the real sign-in, sign-up and password-reset screens, use the e2e fake Cognito (§5.3).

---

## 5. Testing

### 5.1 Unit tests

```bash
# Go
cd api && go test ./...

# Portal
pnpm --filter portal test

# Site
pnpm --filter site test
```

Or all at once: `make test` (also runs the CloudFront-function tests, `pnpm run test:infra`). All of these run in CI on every PR (`.github/workflows/ci.yml`).

### 5.2 Integration tests

The store and handler tests under `/api/internal/` run against DynamoDB Local + LocalStack from `make dev` (they share the `numun-test` table with Playwright). CI runs them as the required `Go integration tests (DDB Local)` check. Run locally with:

```bash
make integration-tests
```

### 5.3 End-to-end tests (Playwright)

`/e2e` drives the built portal in Chromium against the local stack: DDB Local + LocalStack (docker compose), the Go API as a plain HTTP server (`LOCAL_HTTP=true`, `:3000`), the portal served by `vite preview` (`:4173`, which proxies API paths to `:3000` so no CORS is needed), and `e2e/fakes/server.ts` (`:4599`), a fake Cognito + Google Sheets. The portal talks to the fake Cognito exactly as it would to the real one, so sign-in, sign-up, verification and password-reset errors are testable. It signs real RS256 tokens: with `COGNITO_ISSUER_URL` (`DEV_MODE` only) the API verifies them against the fake's JWKS and refreshes expired access tokens through it, and the fake runs the real post-confirmation trigger (`cmd/cognito-post-confirmation -local`) on sign-up. The API's `DEV_SHEETS_ORIGIN` (honoured only with `DEV_MODE=true`) sends Google Sheets fetches there too. Tests publish sheets, create Cognito users, read emailed codes, queue Cognito errors, mint bad tokens and revoke refresh tokens via `e2e/support/fakes.ts`, and deliver SES bounces/complaints with `e2e/support/ses.ts`, which pipes a notification into `go run ./cmd/email-feedback -local` (`DEV_MODE` only). Email is real end to end: with `DEV_SMTP_ADDR` set (`DEV_MODE` only) the API and the email worker (`go run ./cmd/email-worker -local`, which polls the LocalStack queue like the SQS trigger) deliver over SMTP to Mailpit instead of SES — LocalStack's free tier has no SES v2 — and tests read messages back with `e2e/support/mail.ts`. `DEV_REGISTRATION_SUMMARY_DELAY` shortens the 15-minute new-registration summary. Award syncs go to a fake GitHub in the same server (`DEV_CMS_GITHUB_API_URL`), which tests read and break with `committedFile` / `failGitHub`. `DEV_BULK_IMPORT_FAIL_SURNAME` fails the first import batch that creates a delegate whose last name starts with it (once per last name), to exercise Resume. Outside e2e, `make dev-worker` runs the worker the same way; open http://localhost:8025 to read mail. A second Playwright project (`--project=site`, specs in `e2e/site/`) builds the landing site and serves it like CloudFront does (`e2e/fakes/static-site.ts`), along with the Decap CMS bundle with its deploy-time config; it renders every sitemap page, checks every internal link and image, and checks the CMS reaches its GitHub sign-in. Most tests skip the sign-in form and start a session as a [seed user](./docs/seed-users.md) by calling `Exchange` directly, so they get a real session cookie + CSRF token with no secrets.

```bash
make e2e                                   # compose up (keeps data) + seed + run
make e2e ARGS="tests/awards.spec.ts"       # one spec
pnpm --filter @numun/e2e run e2e:report    # open the HTML report
```

Playwright starts the fakes, API and portal itself (and reuses them if already running locally — stop a stale API after changing `/api`, and stop `make dev-api` before `make e2e`: it would be reused without the fakes' settings). Global setup registers the seed users with the fake Cognito (password `seed password 1`) and gives the seed advisor a pending delegation if it has none. Wrap each user-visible action in the `step` fixture: it attaches a full-page screenshot per step to the report and writes it to `e2e/test-results/<test>/NN-<step>.png`, and fails the step if a raw UUID is visible on the page (users should only ever see names). Traces are kept on failure. The `E2E` workflow's `Playwright e2e` job is a required check on `main`: it runs on every PR, does the full run when the PR touches `portal/`, `api/`, `site/`, `cms/`, `e2e/` or the local-stack/tooling files (passing immediately otherwise), and uploads the report + screenshots as an artifact.

Tests share one table, so keep them independent of each other and of leftover local data:

- Use the `newAdvisor` fixture for anything that creates or changes a delegation; dev-bypass `Exchange` lazily creates a fresh advisor per test. The seed users are for read-mostly flows.
- Arrange data through `e2e/support/api.ts` (Connect calls with `X-Dev-User-Id`), then drive the behavior under test through the UI.
- Give created rows unique names (`uniqueSchool`, `uniqueSurname`) and locate them by name.
- State only a Lambda outside the API can produce (e.g. a bounced email from the SES feedback handler) is written straight to DynamoDB Local by helpers like `setEmailStatus`.
- Assignment-algorithm tests create their own draft conference (`createDraftConference`); drafts never become the active conference, so the algorithm sees only that test's data.

There are no pixel-diff (`toHaveScreenshot`) assertions yet; their baselines would need generating on CI's Linux runners to avoid font-rendering diffs.

### 5.4 Linting & typecheck

```bash
make lint        # gofmt + go vet + staticcheck, ESLint / astro check, buf lint + buf breaking
make typecheck   # tsc / astro check + go build
pnpm run format:check
bash scripts/check-scope-helpers.sh   # every mutating handler calls mustHaveScopeOn*
cd api && govulncheck ./...
```

CI runs the same checks (plus `pnpm audit --audit-level=high --prod`) and they **block merge** on failure. CI's `buf breaking` compares a PR against its base commit; `make lint-proto` compares against your local `main`.

### 5.5 Email template tests

Each template under `/api/templates/email/` has a test that renders it against a representative `Vars` map and asserts the output contains expected strings + no `<no value>` markers. See [EMAIL.md §3.4](./docs/subsystems/EMAIL.md).

```bash
cd api && go test ./internal/email/...
```

---

## 6. Working with Protobuf and Connect

[API.md](./docs/API.md) defines the contract. The workflow for changing it:

1. **Edit a `.proto` file** under `/api/proto/numun/v1/`.
2. **Run `make lint-proto`** — `buf lint` plus `buf breaking` against `main` (run from `api/proto`, where `buf.yaml` lives). Both block merge in CI.
3. If you intend a breaking change, you need a new package version (`numun.v2`) — see [API.md §13](./docs/API.md). Within `v1`, only additive changes (new fields, new RPCs).
4. **Run `make proto`** — regenerates Go server stubs under `/api/internal/gen/` and TS client code under `/portal/src/gen/`.
5. **Commit the generated files** alongside your `.proto` change.
6. **Implement the handler** in `/api/internal/handlers/<service>.go`.
7. **Add tests** covering happy path + at least one auth-failure + one validation-failure case.
8. **Update the role matrix** in [API.md §9.2](./docs/API.md) if the new RPC changes who can do what.

---

## 7. Version control

### 7.1 Branch model

Trunk-based on `main`. Per [APPLICATION.md §8](./docs/APPLICATION.md), every merge to `main` deploys straight to the live environment (currently `test`) — there is no staging gate.

- **Feature branches:** named `<your-handle>/<short-description>`, e.g., `nick/add-payment-export`.
- **No long-lived branches.** PRs should be small and merge within a day or two of opening. If a change is too big, ship it behind a feature flag, or break it into smaller PRs.
- **No force-push to `main`** (the ruleset blocks it). Force-push on your own feature branches is allowed before review begins; ask for re-review after force-pushing once review has started.

### 7.2 Pull requests

- Open against `main`.
- Title format: imperative, ≤ 70 chars (`Add payment-export CSV column`, not `Added` or `Adding`).
- Description: what changed, why, and the test plan you ran locally.
- Pass all required status checks before requesting review.
- Code-owner approval is required for everything except `/content/` (see §7.4).
- Squash-merge is the default; commit message follows the PR title.

### 7.3 Commit conventions

On your branch, commit freely — squash-merge collapses everything into a single commit at merge time. Aim for:

- Imperative-mood subject line, ≤ 70 chars.
- Optional body explaining the *why*, not the *what*.
- One logical change per commit when possible.

### 7.4 Branch protection rules

Two repository rulesets on `main` (see [SECURITY.md §3.2.1](./docs/SECURITY.md)):

- **Every change lands through a PR** — no direct pushes, including `/content/**` (Decap's `editorial_workflow` opens a PR per entry, and the required `Content file check` limits those PRs to Markdown and media).
- **Code-owner review** — [.github/CODEOWNERS](./.github/CODEOWNERS) assigns everything to the maintainer except `/content/`, which is deliberately unowned so content-only PRs merge without review.
- **Required status checks:** `Content file check`, `Proto lint + breaking-change check`, `Go lint + build + test`, `Go integration tests (DDB Local)`, `JS lint + typecheck + test` (all in `ci.yml`), `Playwright e2e` (`e2e.yml`) and `Site preview` (`site-preview.yml`). Required-check workflows must always report, so they detect changes in a step and skip work instead of using `on.paths`.
- **Signed commits required**; force-push and branch deletion blocked.

---

## 8. Deployment

See [INFRASTRUCTURE.md](./docs/INFRASTRUCTURE.md) for what each artifact deploys to.

### 8.1 Automated deploys

Each merge to `main` triggers a path-filtered workflow that deploys to `test` (every deploy workflow also takes a `workflow_dispatch` with `environment: test|prod` and a semver `bump`, and pushes a version tag):

| Touched paths | Workflow | Target |
|---|---|---|
| `/site/**`, `/content/**`, `/packages/tailwind-tokens/**` | `.github/workflows/site.yml` | S3 `numun-${env}-site` + CloudFront invalidation, then site smoke tests |
| `/portal/**`, `/packages/tailwind-tokens/**` | `.github/workflows/portal.yml` | S3 `numun-${env}-portal` + CloudFront invalidation |
| `/api/**`, `/infra/api/**` | `.github/workflows/api.yml` | SAM deploy of the `numun-${env}-api` stack |
| `/cms/**` | `.github/workflows/cms.yml` | S3 `numun-${env}-cms` + invalidation |
| `/infra/base-data/**`, `/infra/base-cdn/**`, `/infra/billing-alarm/**` | `.github/workflows/infra.yml` | `base-data`, `base-cdn`, `billing-alarm` stacks. The `deploy-infra` role can't create or delete the DynamoDB table, S3 buckets or Cognito user pool/client, so a change that would replace or delete one fails and rolls back; adding one needs break-glass |

All of them also run on changes to `/infra/envs/**` (per-env parameters) and their own workflow file.

No staging environment — see [APPLICATION.md §8](./docs/APPLICATION.md). PRs touching `site/` or `content/` get a throwaway site preview at `https://pr-<n>.preview.test.numun.org` (`.github/workflows/site-preview.yml`), removed when the PR closes. A preview must behave exactly like test: it's built with test's `SITE_APEX` (so Register links to `portal.test.numun.org`; `SITE_BASE` is only the preview's own URL, for canonicals), uploaded with the same object metadata, and served with the same routing, redirects and security headers (`PreviewRouterFunction` mirrors `WwwRedirectFunction`, checked by `pnpm run test:infra`). Like test, previews are closed to search engines; only prod builds with `SITE_INDEXABLE=true` (CMS_CONTENT_MODEL.md §11). Missing pages get the PR's own 404 page from a small failover Lambda (`PreviewNotFoundFunction`), since CloudFront fetches error pages without running the router. After deploying, the workflow runs the site smoke tests (`e2e/site/site.spec.ts` via `e2e/playwright.deployed.config.ts`) against the preview; `site.yml` runs the same tests against test after every deploy. Its `Site preview` job is a required check on `main`: it builds and deploys the preview when the PR touches the site and is skipped (which counts as passing) otherwise or for fork PRs. GitHub API calls retry; if the preview-link comment still can't be posted the check fails, but the `deploy/preview` commit status Decap links to stays "Preview ready" because the preview is live.

### 8.2 Manual deploys

For emergencies or to deploy from a non-`main` commit, you can:

1. **Re-run the previous successful workflow** from GitHub Actions UI (rolls forward).
2. **Trigger `workflow_dispatch`** on a deploy workflow, picking the branch/commit, `environment` (`test` or `prod`) and version `bump`. `infra.yml` takes a `stack` instead of a `bump`. The bootstrap stack (`infra/bootstrap/oidc-roles.yaml`) has no workflow: it stays a break-glass deploy ([SECURITY.md §3.2.1](./docs/SECURITY.md)).
3. **Locally as a last resort** (only break-glass admins should do this): sign in with `aws login --profile numun-prod` (or [scripts/aws-break-glass-session.sh](./scripts/aws-break-glass-session.sh) if browser sign-in is unavailable) per [breakglass-access.md](./docs/runbooks/breakglass-access.md), then run the same `sam deploy` the workflow runs, passing every parameter explicitly from `infra/envs/<env>.yaml` — SAM silently reuses a stack's previous value for any parameter you omit.

### 8.3 Rollback

For the static surfaces (site, portal, cms): re-deploy the previous version tag via `workflow_dispatch`. The site + cms buckets are versioned (S3 versioning, 90-day noncurrent retention per [SECURITY.md §3.1](./docs/SECURITY.md)), so emergency rollback to a prior object version is possible via the AWS CLI:

```bash
aws s3api list-object-versions --bucket "numun-$ENV-site" --prefix index.html --profile "$AWS_PROFILE"
aws s3api copy-object \
  --bucket "numun-$ENV-site" \
  --copy-source "numun-$ENV-site/index.html?versionId=<id>" \
  --key index.html --profile "$AWS_PROFILE"
aws cloudfront create-invalidation --distribution-id <id> --paths '/*' --profile "$AWS_PROFILE"
```

For the API: re-deploy a prior `main` commit via `workflow_dispatch`. SAM creates a new CloudFormation deployment that replaces the live Lambda version. Brief (~30s) blip during transition is acceptable.

### 8.4 Confirming a deploy

After deployment, verify (hosts shown for `test`; drop the `test.` for `prod`):

- The site loads and shows current content: https://test.numun.org (`site.yml` also runs the site smoke tests automatically).
- The portal loads and the sign-in screen renders: https://portal.test.numun.org
- The API health endpoint responds: `curl https://api.test.numun.org/v1/health` → 200
- After an API or auth change, run the end-to-end auth check: `AWS_PROFILE=numun-prod ADMIN_EMAIL=you@example.com scripts/verify-deploy.sh test`
- The Sentry dashboard shows no new error spikes.
- The CloudWatch billing alarm hasn't fired.

---

## 9. VS Code setup

### 9.1 Recommended extensions

[.vscode/extensions.json](./.vscode/extensions.json) recommends:

- **Go** (`golang.go`)
- **Astro** (`astro-build.astro-vscode`)
- **Tailwind CSS IntelliSense** (`bradlc.vscode-tailwindcss`)
- **Buf** (`bufbuild.vscode-buf`)
- **ESLint** (`dbaeumer.vscode-eslint`)
- **Prettier** (`esbenp.prettier-vscode`)
- **EditorConfig** (`editorconfig.editorconfig`) — applies `.editorconfig`
- **Playwright Test** (`ms-playwright.playwright`) — run/debug `/e2e` specs from the editor
- **Vitest** (`vitest.explorer`)
- **AWS Toolkit** (`amazonwebservices.aws-toolkit-vscode`) — CloudFormation/SAM template support, AWS resource browsing

When you open the repo, VS Code prompts to install recommended extensions; accept.

### 9.2 Workspace settings

[.vscode/settings.json](./.vscode/settings.json) sets:

- Format on save, with Prettier as the default formatter (it only formats when it finds the repo's Prettier config, and honours `.prettierignore`)
- Go: the Go extension's formatter (`gofmt` via gopls) and organize-imports on save
- Protobuf: Buf as the formatter
- ESLint auto-fix on save
- `*.css` treated as Tailwind CSS (Tailwind v4 config lives in CSS — `@numun/tailwind-tokens`)
- Generated directories (`/api/internal/gen/`, `/portal/src/gen/`) hidden from the file tree and search; build output and Playwright reports excluded from search

### 9.3 Debugger configurations

[.vscode/launch.json](./.vscode/launch.json) includes:

- **Debug API (Go, local HTTP :3000)** — runs `cmd/api` under Delve exactly as `make dev-api` does (same `scripts/dev.env`; `.env.local` overrides aren't applied), against the `make dev` containers. Stop `make dev-api` first (same port); the portal dev server proxies to it as usual.
- **Debug Go tests (current package)** — debugs the tests in the open file's package, with DynamoDB Local/LocalStack endpoints set. The Go extension's "debug test" CodeLens is handier for a single test.
- **Debug portal tests (Vitest, current file)** — runs the open test file under the Node debugger.

---

## 10. Common-task recipes

### 10.1 Add a new RPC

1. Edit the appropriate `.proto` file under `/api/proto/numun/v1/`.
2. Add `protovalidate` annotations on every input field that has rules.
3. `make proto` and commit the regenerated files.
4. Implement the handler under `/api/internal/handlers/`.
5. Wire the handler into the Connect router in `/api/cmd/api/main.go`.
6. Add the RPC to the role matrix in [API.md §9.2](./docs/API.md).
7. Write tests: happy path, auth failure, validation failure.
8. If the RPC mutates state, ensure your handler enforces `mustHaveScopeOn*` per [SECURITY.md §2.1](./docs/SECURITY.md).

### 10.2 Add a new DDB entity

1. Update [DATA_MODEL.md](./docs/DATA_MODEL.md) §2 with the entity definition, §4 with the PK/SK pattern, §8 decisions log with the rationale.
2. Add a Go struct in `/api/internal/domain/` reflecting the entity.
3. Add a repository file in `/api/internal/store/<entity>.go` with the access methods you need.
4. Add tests for the repository against DynamoDB Local (run with `make integration-tests`).

### 10.3 Add a new email template

1. Create `/api/templates/email/<kind>.html.tmpl` and `<kind>.txt.tmpl`.
2. Add the kind enum to [EMAIL.md §3.4](./docs/subsystems/EMAIL.md) with the required `Vars` keys.
3. Add a test in `/api/internal/email/templates_test.go` that renders the template against a sample `Vars` and asserts the output.
4. Wire a call to the email client's `Send(ctx, req)` (or the queued path for bulk sends) from the appropriate handler.

### 10.4 Add a new CMS collection

1. Update [CMS_CONTENT_MODEL.md §4](./docs/subsystems/CMS_CONTENT_MODEL.md) with the new collection's field schema.
2. Update `/cms/config.yml` (the Decap config) to add the collection.
3. Create a corresponding Astro renderer under `/site/src/pages/<collection>/...`.
4. Add a sample entry under `/content/<collection>/` (committed to repo) so the site has at least one rendered item.

### 10.5 Add a new GitHub Actions workflow step

1. Edit the workflow YAML under `.github/workflows/`.
2. If the step needs AWS access, add the necessary action to the OIDC role policy in `/infra/bootstrap/oidc-roles.yaml` (deployed manually — see [fresh-environment-deploy.md](./docs/runbooks/fresh-environment-deploy.md)).
3. If the workflow is (or will be) a required check, don't filter it with `on.paths` — detect changes in a step and skip the work instead, so the check always reports.
4. Push and observe in the Actions tab.

### 10.6 Bump a dependency

- **Go:** `cd api && go get -u <pkg> && go mod tidy && go test ./...`
- **JS/TS:** `pnpm update <pkg> --filter <workspace>` then run tests
- Always review `pnpm audit` and `govulncheck` output before opening the PR.

---

## 11. Troubleshooting

### `make dev` fails to start

- Docker not running → start Docker Desktop.
- Port already in use → check `lsof -i :<port>`, kill the offender.
- LocalStack image pull failed → `docker pull localstack/localstack` manually.

### `buf generate` fails

- Run it via `make proto` (from `api/proto`, where `buf.yaml` / `buf.gen.yaml` live); running `buf generate` from the repo root writes to the wrong paths.
- Confirm `buf --version` is recent.
- Check `buf.gen.yaml` plugin versions; pinned plugin images live in the Buf Schema Registry.

### Tests pass locally, fail in CI

- Check that you committed regenerated `*_pb.go` / `*connect.go` and `portal/src/gen/` files.
- Integration tests and Playwright share the `numun-test` table; a test that relies on leftover local data passes locally and fails on CI's fresh table.
- Check the Node version in CI matches `.node-version` (26.15.0).
- LocalStack version drift can cause integration-test differences; pin via Docker Compose.

### A deploy broke something

1. Check Sentry for the new error.
2. Check CloudWatch logs for the affected Lambda.
3. If the issue is contained: roll forward with a fix-PR.
4. If the issue is broad: roll back via §8.3.

### A Cognito flow doesn't work locally

- The local mirror **does not** stand up Cognito. Use `DEV_BYPASS_AUTH=true` + `DEV_MODE=true` and the `X-Dev-User-Id` header for local testing.
- To exercise the real sign-in / sign-up / reset screens, use the e2e fake Cognito (`make e2e`, §5.3).
- For the real Cognito, test against the `test` environment with your own account; `scripts/verify-deploy.sh test` checks the full auth round-trip.

### Sentry shows an unfamiliar error

- Cross-reference with the recent deploy hash.
- If the error references a refresh token or session, **do not** include the raw value in any ticket — it's redacted from Sentry by design ([SECURITY.md §5.4](./docs/SECURITY.md)).
