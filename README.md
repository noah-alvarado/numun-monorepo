# NUMUN

This repository holds the design, code, and operational docs for the **Northwestern University Model United Nations (NUMUN)** public website and conference-management portal.

## What this is

Two products in one codebase:

1. **The landing site** at `numun.org` — public-facing, content-managed by NUMUN leadership, replaces the current operational site at https://numun.org.
2. **The conference portal** at `portal.numun.org` — used by faculty advisors to register and manage school delegations, and by NUMUN staff to run the annual conference end-to-end.

Plus the supporting surfaces: an editorial CMS at `cms.numun.org` (Decap CMS), a backend API at `api.numun.org`, and CloudFront-served public assets at `assets.numun.org`.

## Project status

**Built and running in the `test` environment** (`test.numun.org`). Standing up `prod` is tracked in [PROD_PLAN.md](./PROD_PLAN.md). Portal MFA is planned but not built ([MFA.md](./docs/subsystems/MFA.md)).

The design documents below predate the code and still describe the intended shape of the system.

## Where to start

| You are… | Start here |
|---|---|
| A new developer joining the project | [DEVELOPERS.md](./DEVELOPERS.md) |
| A NUMUN **admin** running the conference | [PROCEDURES_ADMIN.md](./PROCEDURES_ADMIN.md) |
| A NUMUN **staffer** (limited scope) | [PROCEDURES.md](./PROCEDURES.md) |
| A non-technical content editor (board changes, news, photos) | [docs/cms-editor-onboarding.md](./docs/cms-editor-onboarding.md) |
| Trying to understand the architecture | The design docs below in order |

## Design documents

Read in this order to build a full picture of the system:

1. **[PROJECT.md](./docs/PROJECT.md)** — the product requirements: who the audiences are, what NUMUN does, what gets built.
2. **[INFRASTRUCTURE.md](./docs/INFRASTRUCTURE.md)** — AWS services, DNS, deployment topology, cost ceiling.
3. **[APPLICATION.md](./docs/APPLICATION.md)** — frameworks, repo layout, build/deploy pipelines.
4. **[DATA_MODEL.md](./docs/DATA_MODEL.md)** — the DynamoDB single-table schema and access patterns.
5. **[API.md](./docs/API.md)** — the Connect/Protobuf API contract between portal and backend.
6. **[AUTH.md](./docs/AUTH.md)** — authentication, sessions, authorization enforcement.
7. **[SECURITY.md](./docs/SECURITY.md)** — integrative threat model, controls, incident response.

Subsystem deep-dives (read on demand):

- **[ASSIGNMENT_ALGORITHM.md](./docs/subsystems/ASSIGNMENT_ALGORITHM.md)** — how the delegate-to-committee algorithm works.
- **[BULK_IMPORT.md](./docs/subsystems/BULK_IMPORT.md)** — CSV/XLSX/Google Sheets advisor uploads.
- **[EMAIL.md](./docs/subsystems/EMAIL.md)** — outbound mail pipeline, templates, deliverability.
- **[CMS_CONTENT_MODEL.md](./docs/subsystems/CMS_CONTENT_MODEL.md)** — Decap CMS schema and editorial workflow.
- **[MFA.md](./docs/subsystems/MFA.md)** — planned portal MFA: TOTP setup, staff enforcement, and the on/off flag.

Operational docs:

- **[PROCEDURES.md](./PROCEDURES.md)** — staff-staffer user guide.
- **[PROCEDURES_ADMIN.md](./PROCEDURES_ADMIN.md)** — staff-admin user guide.
- **[DEVELOPERS.md](./DEVELOPERS.md)** — developer onboarding, local dev, testing, deployment, VS Code setup.

## Repository layout

```
/                          — design docs, README

/.github/workflows/        — GitHub Actions deploy and CI workflows

/api/                      — Go backend (api.numun.org)
  /cmd/api/                — Lambdalith entrypoint
  /cmd/email-feedback/     — SES feedback handler
  /cmd/email-worker/       — SQS consumer entrypoint
  /internal/               — handlers, middleware, store, domain, email
  /proto/numun/v1/         — Protobuf service definitions
  /templates/email/        — email HTML + plaintext templates

/cms/                      — Decap CMS static admin bundle

/content/                  — CMS-managed content (markdown, images, uploads)

/docs/                     — runbooks, onboarding guides

/infra/                    — AWS SAM templates

/packages/tailwind-tokens/ — Tailwind theme shared by /portal and /site

/portal/                   — SolidJS portal (portal.numun.org)

/site/                     — Astro landing site (numun.org)
```

Not fully inclusive. See [APPLICATION.md §1](./docs/APPLICATION.md) for the canonical layout spec.

## Cost target

Under **$100/year** total AWS spend (see [INFRASTRUCTURE.md §6](./docs/INFRASTRUCTURE.md)). Achieved via a serverless-first stack (S3 + CloudFront, API Gateway HTTP API, Lambda, DynamoDB on-demand) that costs essentially nothing at idle.

## License

The source code is released under the [MIT License](./LICENSE). Site content under `/content` (copy, photos, documents, logos) is not: it's © NUMUN, all rights reserved, as described in [content/LICENSE.md](./content/LICENSE.md).

## Maintainers

NUMUN's web/tech committee. Contact via the relevant staff-admin distribution list (operational; not yet defined in this repo).
