# MFA.md

This document is the plan for **portal-native MFA**: users set up, use and replace a TOTP authenticator in the portal, and every staff account must have one. **Not built yet.** It replaces the AWS CLI flow in [mfa-enrollment.md](../runbooks/mfa-enrollment.md) and closes the two MFA items in [SECURITY.md](../SECURITY.md) §10 (enrollment UI, enforcement for staff).

It builds on [AUTH.md](../AUTH.md) (sessions, Cognito, audit log), [API.md](../API.md) and [DATA_MODEL.md](../DATA_MODEL.md).

## 1. Decisions

- **TOTP only.** The pool already allows `SOFTWARE_TOKEN_MFA` with `MfaConfiguration: OPTIONAL`, and stays `OPTIONAL`. No SMS, email codes, passkeys or backup codes (Cognito has no backup codes).
- **Required for `staff-admin` and `staff-staffer`; opt-in for advisors.** Enforced by an API session gate rather than Cognito, so advisors aren't forced.
- **No self-service disable.** Once a user turns MFA on it stays on (`MfaLocked`) until an admin resets it.
- **Replacing an authenticator is self-service with step-up.** The user re-enters their password and a current code, and the API checks both with Cognito itself, without a device key, so a remembered browser can't skip the code.
- **Admin reset lives on `/admin/staff`**: a button on each staff row (not your own) and a "reset an advisor's MFA" form that takes an email. Advisors are told to email registration@numun.org from their account address. The CLI runbook remains the break-glass path for a sole admin.
- **Trusted browsers** for all roles, for 30 days, with the expiry tracked by the API.
- **Audit log only**, no notification emails.
- **Tokens stay off the browser.** Setup, replacement and reset go through the API using the session's cached Cognito access token. Only the sign-in TOTP challenge goes browser → Cognito, like the password step today.
- **An admin reset signs the user out everywhere.** A reset often follows a takeover, and an attacker's open session would otherwise land on `/setup-mfa` and enroll their own authenticator. The reset deletes the user's `Session` rows, revokes each one's refresh token, and calls `AdminUserGlobalSignOut` for Cognito tokens that never reached a session.
- **Replacing an authenticator signs out the user's other sessions** and keeps the one that made the change.
- **Step-up has its own rate limit:** 5 failed `BeginReplacement` attempts per user per 15 minutes, on top of Cognito's lockout and the general per-user limit, since a session holder could otherwise use it to guess the password.
- **Behind a runtime feature flag**, so MFA can be switched on and off without a deploy (§3).

## 2. Constraints found while planning

- **Replacing can drop the old secret.** `AssociateSoftwareToken` may disassociate the existing secret if the new one is never verified, leaving the account without MFA. So step-up is checked server-side, `BeginEnrollment` refuses when Cognito says MFA is already on, and `MfaLocked` forces re-enrollment if MFA disappears.
- **Remembered browsers change token refresh.** Once the pool's `DeviceConfiguration` is on, refresh needs the browser's device key, so `Session` stores it. Turning it on before the portal sends device keys ends every new session after an hour.
- **The Cognito library caches tokens in localStorage.** `portal/src/lib/cognito.ts` passes no `Storage`, so `amazon-cognito-identity-js` falls back to localStorage, contradicting AUTH.md §5.3. A storage adapter that persists only device keys fixes this, and trusted browsers need it anyway.
- **IAM.** Cognito calls authorized by the user's access token need no IAM. The `Admin*` calls do, and the API role is capped by `numun-${Env}-lambda-boundary` in `infra/bootstrap/oidc-roles.yaml`, which is a break-glass deploy.
- **`infra.yml` deploys base-data on merge**, so the `DeviceConfiguration` change is sequenced by merge order.
- **`Exchange` reads MFA state with `AdminGetUser`**, not the access token: the e2e test "the API only accepts genuine ID tokens" posts a placeholder access token.
- **Sessions can't be listed by user.** `Session` rows are keyed `SESSION#<id>` only (AUTH.md §13.1), so signing someone out everywhere needs a GSI1 key `USER#<userId>` / `SESSION#<sessionId>`. Rows written before it ships lack the key; the global sign-out still ends them at their next token refresh, within an hour.

## 3. Feature flag

MFA ships dark and is switched on and off at runtime:

- **Source.** An SSM String parameter `/numun/${env}/flags/mfa`, `on` or `off`; missing means off. The API reads it through a small `api/internal/flags` package that caches it for 60 seconds per Lambda instance, so a change applies within a minute. `MFA_FLAG=on|off` in the environment overrides SSM for `scripts/dev.env` and the e2e API. The API role can already read `/numun/${env}/*`.
- **Portal.** `GetMeResponse.mfa_available` carries the flag, so the portal needs no rebuild. With it off, `/profile/security`, `/setup-mfa`, the MFA column on `/admin/staff` and the "Trust this browser" checkbox are hidden.
- **API with the flag off.** `BeginEnrollment`, `CompleteEnrollment` and `BeginReplacement` return `failed_precondition` `mfa_unavailable`, the staff session gate is skipped, and `Exchange` doesn't remember new devices. `GetMfaStatus`, `ForgetTrustedDevice` and `ResetUserMfa` keep working, and trusted browsers still expire after 30 days.
- **What it can't switch off.** Cognito challenges anyone who already turned TOTP on, flag or not. So the sign-in code step and device-key refresh ship unflagged in PR-B, and turning the flag off never removes anyone's MFA; only an admin reset does.
- **`MFA_ENFORCE_STAFF`** only applies while the flag is on, so turning the flag off is also the quick way to lift enforcement if staff get locked out mid-event.
- **Toggle:** `aws ssm put-parameter --name /numun/<env>/flags/mfa --type String --value on --overwrite` (or `off`). CloudTrail records who changed it. PR-D documents this in PROCEDURES_ADMIN.md.
- **Cost:** a standard-tier parameter and cached reads are free.

## 4. Phase 0 — Spike

In a throwaway user pool in the test account (deleted afterwards), confirm:

1. Whether the old secret still works after an unverified `AssociateSoftwareToken`.
2. That `amazon-cognito-identity-js` finds the cached device key on the next sign-in when the username is an email, and answers `DEVICE_SRP_AUTH` itself.
3. That the library caches tokens in localStorage today.
4. That `REFRESH_TOKEN_AUTH` needs `DEVICE_KEY` once remembering is on.
5. That the pool's feature plan supports remembered devices, and the name of the remembered-status attribute `GetDevice` returns.

## 5. Scope of work

Ships as five PRs, in this order.

**PR-0 — Permissions boundary (break-glass deploy; blocks PR-A).**

1. Add `cognito-idp:AdminSetUserMFAPreference`, `AdminListDevices`, `AdminUpdateDeviceStatus` and `AdminUserGlobalSignOut` to `LambdaExecutionBoundary` in `infra/bootstrap/oidc-roles.yaml`, and deploy it to `test` under break-glass. Prod picks it up at PROD_PLAN.md R3.

**PR-A — Contract, data, API and fake Cognito.**

2. Protos, all additive: a new `mfa.proto` with `MfaService` (`GetMfaStatus`, `BeginEnrollment`, `CompleteEnrollment`, `BeginReplacement(password, current_code)`, `ForgetTrustedDevice`); `ExchangeRequest.device_key = 6` and `remember_device = 7`; `User.mfa_enabled = 12`; `GetMeResponse.mfa_enrollment_required = 2` and `mfa_available = 3`; `UserService.ResetUserMfa` taking a user id or an email.
3. Domain and store: `User.MfaEnabled`, `MfaEnabledAt`, `MfaLocked` and `TrustedDevices` (device key → name, remembered-at), written with targeted updates (the `AddDismissedAward` pattern); `Session.DeviceKey` and `Session.DevBypass`; the Session GSI1 key and `DeleteSessionsForUser(userID, keepSessionID)`, which returns the deleted rows' refresh tokens for revocation; audit kinds `mfa_enabled`, `mfa_replaced`, `mfa_reset`, `mfa_step_up_failed`, `mfa_device_remembered`, `mfa_device_forgotten`, `mfa_dropped_detected`.
4. `api/internal/auth/cognito.go`: `GetMfaState(sub)` via `AdminGetUser`; token-authorized associate, verify and enable, plus get and set a device's remembered status; `StepUpTotp` (password sign-in without a device key, answer `SOFTWARE_TOKEN_MFA`, revoke the refresh token it got); `AdminDisableMfa`, `AdminUnrememberDevices` and `AdminGlobalSignOut`; `RefreshAccessToken` sends `DEVICE_KEY` when one is stored.
5. `api/internal/auth/mfa.go` with pure decision functions. Middleware refreshes with the device key, and while the flag is on, a session that needs enrollment may only call `UserService/GetMe`, `MfaService/GetMfaStatus`, `BeginEnrollment`, `CompleteEnrollment` and `AuthService/Logout`; anything else gets `failed_precondition` `mfa_enrollment_required`. Dev-bypass sessions are exempt.
6. `api/internal/flags`: the cached SSM reader with the env override (§3), unit-tested with a fake SSM and an injected clock.
7. `Exchange`: reconcile the MFA mirror with Cognito (enrolled via CLI → enable and lock; locked but gone → `mfa_dropped_detected` and force re-enrollment); handle trusted browsers (an expired remembered device is marked not remembered, its refresh token revoked, and `Exchange` returns `failed_precondition` `device_trust_expired`; only an untrusted device can be remembered, so trust is never extended); store the device key; add `mfa=totp|device|none` to the `sign_in_succeeded` metadata.
8. `api/internal/handlers/mfa.go`, and `UserService.ResetUserMfa` (`auth.MustBeStaffAdmin`, never yourself, email resolved via `store.FindUserByEmail`). The reset signs the user out everywhere and a successful `BeginReplacement` signs out their other sessions (§1). `BeginReplacement` failures count toward the step-up limit. The `otpauth` URI is built server-side from `MFA_ISSUER`.
9. Redact `secret_code`, `otpauth_uri` and `current_code` in `api/internal/log/redact.go`.
10. `infra/api/template.yaml`: the four IAM actions, `MFA_ENFORCE_STAFF=false` and `MFA_ISSUER`. Mirror them in `scripts/dev.env` and the e2e API env (with `MFA_ENFORCE_STAFF=true` and `MFA_FLAG=on`).
11. `e2e/fakes/server.ts`: MFA fields on `AdminGetUser` and every new operation, including `AdminUserGlobalSignOut`; device keys on sign-in; `DEVICE_SRP_AUTH` with a loose signature check; refresh requires `DEVICE_KEY` only for tokens issued with one. Add a shared `e2e/support/totp.ts` and a `totpSecret` option on `putCognitoUser`.
12. Update AUTH.md, DATA_MODEL.md and API.md.

**PR-B — Portal and e2e specs (after PR-A deploys).**

13. `portal/src/lib/cognito.ts`: the device-key-only storage adapter plus a purge of cached tokens; a TOTP challenge result (also after `NEW_PASSWORD_REQUIRED`); `submitTotpCode`; pass the device key to `Exchange`.
14. `SignIn.tsx`: a code step with "Trust this browser for 30 days", retrying without the device key on `device_trust_expired`.
15. `QrCode` (`uqr`, rendered as SVG without `innerHTML`) and `TotpEnrollment` components; `/profile/security` (status, set up, replace with step-up, trusted browsers, how to get a reset); a forced `/setup-mfa` page reached from `AppShell` and a transport interceptor.
16. `AdminStaff.tsx`: an MFA column, a Reset MFA button on each row except your own, and the advisor reset-by-email form.
17. `e2e/tests/mfa.spec.ts` (including the flag-off state and a reset ending the user's open session), and the invited-staffer flows in `auth.spec.ts` and `admin-pages.spec.ts` updated to go through `/setup-mfa`.

Once PR-B is live, turn the flag on in `test` to try it; leave it off in `prod` until you're ready.

**PR-C — Remembered browsers (merge only after PR-B is live; deploys on merge).**

18. `DeviceConfiguration` on the pool in `infra/base-data/template.yaml` (`ChallengeRequiredOnNewDevice: false`, `DeviceOnlyRememberedOnUserPrompt: true`), and add it to the fields-to-preserve list in `fresh-environment-deploy.md` T1.

**PR-D — Enforce for staff and update user docs.**

19. Set `MFA_ENFORCE_STAFF=true` (it only bites while the flag is on). Update SECURITY.md (§4.2, the §7.1 runbook table, §9 and §10), `mfa-enrollment.md` (break-glass recovery only) and the runbooks README, `account-takeover.md`, `data-breach-suspected.md`, `first-admin-bootstrap.md`, DEVELOPERS.md, PROCEDURES.md (§1.1, §1.2, §8, §9, §10) and PROCEDURES_ADMIN.md (§1.2, a reset procedure, and turning the flag on and off). Mark this document as built.

## 6. Constraints and risks

- **Advisor reset requests** need an identity check: the request must come from the account's email address, followed by a call to the phone number on file (PROCEDURES_ADMIN.md).
- **Device records accumulate** in Cognito, one per browser. Fine at NUMUN's scale; prune unremembered ones later if needed.
- **Cost**: TOTP, device tracking and the extra Cognito calls are free. Net cost: $0/mo.

## 7. Verification

- `make proto`, `make lint` (includes staticcheck), `make lint-proto`, `make typecheck`, `make test`, `make sam-validate` and `scripts/check-scope-helpers.sh` pass.
- `cd api && go test ./internal/auth ./internal/handlers ./internal/flags` covers the session gate and its allowlist, the 30-day expiry with an injected clock, remembering never extending trust, the flag's cache and override, and the step-up limit.
- Store integration test: `DeleteSessionsForUser` removes every session of one user and keeps the named one.
- Vitest: the storage adapter persists only device keys.
- `make e2e ARGS="tests/mfa.spec.ts"`, then the full `make e2e`; "the API only accepts genuine ID tokens" still passes.
- After PR-0, the IAM policy simulator allows `AdminSetUserMFAPreference` and `AdminUserGlobalSignOut` for `numun-test-api-execution`.
- On `test` after PR-C: the QR scans in 1Password and Google Authenticator; a trusted browser skips the code; replace and admin reset work, and a reset ends the user's open sessions; localStorage holds only device keys; CloudWatch and Sentry show no passwords or secrets.
- On `test`, with the flag flipped through SSM and no deploy: off hides the setup screens and lifts the staff gate while an enrolled user still signs in with a code; on brings both back within a minute.
