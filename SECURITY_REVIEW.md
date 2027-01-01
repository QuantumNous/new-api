# Security & Privacy Review — new-api

> Static, read-only review of the Go gateway + React frontend, performed after
> fast-forwarding to `origin/main` (`276da3bd2`, 110 new commits) on 2027-01-01.
> This is a code-level review (no dynamic testing); it surfaces implementation
> issues, not confirmed live exploits.

> **Status: items M1, M3, M4, M5, M6, M7, M8 are now FIXED** — see
> [Fixes Implemented](#fixes-implemented) at the bottom of this document.

Five parallel reviews covered:
1. Authentication & session management (OWASP ASVS)
2. Authorization & access control (IDOR / privilege escalation / Casbin)
3. Relay SSRF & upstream URL handling
4. Secrets, credential storage & logging/privacy
5. Frontend security

## Headline

The security posture is strong for a self-hosted gateway: Argon2id password
hashing, refresh-token rotation, fail-closed scoped PATs, step-up
re-authentication, sanitized request-target handling, and redacted/masked
secrets are all correctly implemented. Findings are mostly Medium/Low
hardening items — no Critical/High flaws were identified.

---

## Medium severity

| # | Finding | Location | Fix |
|---|---------|----------|-----|
| M1 | **Login has no per-account brute-force protection** — only IP-keyed `CriticalRateLimit` (20 req/20 min). A botnet can brute-force one account indefinitely; lockout exists for TOTP but not passwords. | `controller/user.go:63-109`, `router/api-router.go:89` | Add per-account failed-attempt counter + exponential backoff/lockout, mirroring `TwoFA.IncrementFailedAttempts`. |
| M2 | **Debug mode logs full request bodies** — complete prompts, conversation history, and base64 image payloads to server logs. | `relay/responses_request.go:97`, `relay/claude_handler.go:130`, `relay/gemini_handler.go:132,300`, `relay/image_handler.go:110,182` | Remove full-body `LogDebug` calls or route through a redactor (strip `messages[].content`, image `url`/`b64_json`). |
| M3 | **Channel API keys stored plaintext at rest** — all upstream provider credentials (OpenAI/Claude/Gemini/AWS, OAuth refresh tokens, Vertex service-account JSON) in `channels.key`. | `model/channel.go:31`, `GetKeys()` `:195-217` | AES-GCM encrypt at rest with a key derived from `CRYPTO_SECRET`/KMS; decrypt in `GetKeys()`/`GetNextEnabledKey()`. |
| M4 | **Admin-gated blind SSRF** in pricing-sync — `base_url` from request body fetched with a bare client, no SSRF validation, `github.io` only special-case. | `controller/ratio_sync.go:211-364` | Validate with `ValidateSSRFProtectedFetchURL` + `GetSSRFProtectedHTTPClient()`. |
| M5 | **Unauthenticated first-run setup creates the root account** — first caller to a fresh instance becomes superuser. | `controller/setup.go:46-135`, `router/api-router.go:35` | Restrict to loopback/trusted proxy or require a one-time env setup token. |
| M6 | **Login timing side-channel** — non-existent user returns immediately, existing user runs Argon2id (~50ms); a reliable username oracle despite uniform messages. | `model/user.go:1062-1091` | Always run a dummy hash comparison when the user is not found. |
| M7 | **Forgot-password returns a generated plaintext password in the HTTP response.** | `controller/misc.go:378-392` | Issue a short-lived reset token; let the user submit a chosen password. |
| M8 | **No Content-Security-Policy** anywhere (meta, header, or config), while Turnstile/Telegram scripts are injected at runtime. | `web/index.html`, `web/rsbuild.config.ts` | Add a CSP header/meta with `script-src` entries for the two script hosts. |

---

## Low severity

- **Registration enumerates usernames/emails** — distinct "email in use" vs
  "username exists" messages (`controller/user.go:273,288`). Return a generic
  message (the password-reset path already does this correctly).
- **Committed default DB/Redis/MySQL/ClickHouse passwords (`123456`)** in
  `docker-compose.yml:30-114`. Require `${VAR:?}` env vars.
- **Reverse-tabnabbing** — two-argument `window.open(url,'_blank')` in
  `use-payment.ts:151`, `use-creem-payment.ts:42`, `use-waffo-payment.ts:71`,
  `cc-switch-dialog.tsx:146`, `audio-preview-dialog.tsx:105`,
  `view-details-dialog.tsx:286`, `auth/api.ts:169`. Add `'noopener,noreferrer'`.
- **Provider-plugin relay target not validated against `allowedHosts`** (parity
  gap vs the task-plugin path which does call `ValidateRequestURL`).
  `relay/channel/advancedcustom/adaptor.go:448-507`,
  `relay/channel/providerplugin/chain.go:177-183`.
- **`{model}` substitution uses unsanitized client model name** in Custom
  channels (`relay/channel/openai/adaptor.go:189-192`) — can inject `?`/`#`/`../`
  into path/query. Validate with `IsValidModelPath`/`EncodeModelPath`.
- **Operator base URL never SSRF-validated** (documented trust boundary, but the
  "SSRF protection" setting does not cover relay at all — worth a warning when a
  channel base URL resolves to a private/loopback address).
- **TOTP backup-code modulo bias** (`common/totp.go:75`, `%36` on a byte). Use
  rejection sampling / `crypto/rand.Int`.
- **`channel.secret_view` permission is declared but never enforced** — the route
  is `RootAuth`-only, so the permission is dead/misleading
  (`service/authz/resources_channel.go:50-52`).
- **`HtmlContent` "embedded" footer variant allows `style`/`class`/`iframe`** in
  the page DOM (`web/src/components/html-content.tsx:70-96`) — admin-only, low risk.

---

## Info / defense-in-depth

- **Legacy `users.access_token`** plaintext + unscoped (bypasses PAT route rules
  until the 30-day retirement deadline). Confirm the deadline has passed and
  tokens are rejected after `LegacyAccessTokenRetireAt()`.
- **`SESSION_SECRET`/`CRYPTO_SECRET` default to per-process random UUID** — silent
  multi-node footgun; log a loud warning and document it must be stable + shared.
- **Session cookie not `Secure` by default**, and the Origin guard is disabled in
  that mode (`common/session_cookie.go:44-83`). Set `SESSION_COOKIE_SECURE=true`
  in production.
- **Access JWT returned in body → frontend localStorage** (short 15-min TTL
  mitigates; refresh token correctly HttpOnly). Consider an HttpOnly access token
  + CSP.
- **TOTP secret plaintext at rest** (`model/twofa.go:20`), Argon2id at OWASP
  minimum / bcrypt cost 10, audit logs keep IP/UA with no retention control.
- **Minor frontend items:** `rel=noopener` without `noreferrer` on LLM "open in…"
  links; raw (non-encoded) `{key}` substitution in `chat-links.ts:209`;
  `showSubmittedData` dumps form values to a toast.
- **`User.Password` has `json:"password"`** (not `json:"-"`) — always avoided via
  `Omit`, but add `json:"-"` for defense-in-depth.

---

## Positive controls (already correct)

- **Passwords:** Argon2id (m=19456, t=2, p=1) with bcrypt fallback,
  constant-time compare, hashes omitted from all reads.
- **Sessions:** 15-min access JWT + rotating refresh token with replay-window
  grace and full family revocation on reuse; HttpOnly + SameSite=Strict refresh
  cookie; `AuthVersion` rotation on password/2FA changes.
- **PATs:** SHA-256 fingerprint only; fail-closed scoped route enforcement; CRUD
  is browser-session-only.
- **Step-up auth:** single-use `X-Security-Proof` bound to session + operation for
  password change, 2FA, passkey, account deletion, channel-key disclosure.
- **Authorization:** consistent role-hierarchy checks (`canManageTargetRole`),
  ownership filtering at the query layer, Casbin layered on `AdminAuth`.
- **SSRF:** request targets sanitized via `RequestRelativeURL` /
  `JoinBaseURLAndRequestPath`; relay does **not** follow redirects; plugin
  `fetch`/`submit` allowlisted; header-injection and `//`-host-hijack blocked;
  SSRF protection on-by-default for file/webhook/notify fetch paths.
- **Frontend:** DOMPurify on all `dangerouslySetInnerHTML` sinks; LLM renderer
  builds React elements (no `innerHTML`); sandboxed web-preview iframe (no
  `allow-same-origin`); OAuth popup origin/source/state validation; masked key
  display.
- **Logging:** consume logs store billing summaries, not raw prompts; role-scoped
  log metadata; `MaskSensitiveInfo`/`MaskEmail` applied; no `Authorization` /
  cookie / API-key values logged.

---

## Recommended priority

1. **M1** (per-account login throttling) and **M4** (ratio-sync SSRF) — the two
   most concrete server-side risks.
2. **M2** (debug full-body logging) and **M3** (channel-key encryption at rest) —
   highest privacy/credential impact.
3. **M5** (first-run setup) + **M6/M7** (enumeration) + **M8** (CSP) — quick
   hardening.
4. Then the Low/Info items as routine hardening.

---

## Self-hosting: are my LLM provider API keys safe?

> **Updated:** channel keys are now encrypted at rest (see
> [Fixes Implemented](#fixes-implemented)). New and updated keys are stored as
> AES-256-GCM ciphertext; only legacy rows written before this change remain
> plaintext until their next write. Encryption derives from `CRYPTO_SECRET`
> (falling back to `SESSION_SECRET`), so preserving that secret across restarts
> and nodes is essential or encrypted keys become undecryptable.

**In transit and in the UI: yes. At rest in the database: now encrypted for new writes.**

Protected:
- Keys are masked in the admin UI/API responses; full values need root role + a
  single-use step-up proof (`controller/channel.go:450-479`).
- Keys are not logged; `Authorization`/cookie/API-key values are never written,
  and URL/error logging masks `api_key=…` and query secrets.
- Relay targets come from the operator-configured channel base URL; client input
  cannot redirect them to another host.

Not protected:
- Legacy channel keys written before this change remain plaintext in
  `channels.key` until their next write. New/updated keys are encrypted at rest.
- First-run setup is unauthenticated (`controller/setup.go`) — whoever reaches a
  fresh instance first becomes root (mitigate with `SETUP_TOKEN`).
- Default DB/Redis passwords in `docker-compose.yml` are `123456`.

Deployment checklist:
1. Finish `/setup` immediately, on localhost, before exposing the port publicly
   (or set `SETUP_TOKEN`).
2. Set strong, unique DB/Redis/MySQL passwords — don't use the committed defaults.
3. Set a stable, high-entropy `SESSION_SECRET` (and `CRYPTO_SECRET`), and preserve
   it across restarts/nodes — it is the channel-key encryption key.
4. Keep `DEBUG=false` in production.
5. Use HTTPS + `SESSION_COOKIE_SECURE=true`.
6. Restrict DB access (private network, no public port) and encrypt disk/backups —
   the DB files and backups are still the crown jewels.
7. Firewall/allowlist the gateway if public admin access isn't required.

---

## Fixes Implemented

The following findings were fixed (and verified with the Go test suite,
`gofmt`, `go vet`, and the frontend typecheck/build):

- **M1 — per-account login throttling.** Added `password_failed_attempts` and
  `password_locked_until` columns to `users`, enforced inside
  `User.ValidateAndFill` with a compare-and-set update (reusing
  `common.MaxFailAttempts` = 5 and `common.LockoutDuration` = 300s), plus reset
  on success. OWASP ASVS V2.2.1.
- **M3 — channel keys encrypted at rest.** `Channel.Key` is now
  `common.EncryptedString`, a GORM type that AES-256-GCM encrypts on write and
  decrypts on read. The key is derived from `CryptoSecret`; the nonce is derived
  deterministically from the plaintext so the channel-key optimistic lock still
  works. Legacy plaintext rows remain readable and are re-encrypted on their next
  write.
- **M4 — SSRF in ratio sync.** `FetchUpstreamRatios` now validates each upstream
  URL with `service.ValidateSSRFProtectedFetchURL` before dialing, and surfaces a
  generic (non-leaking) error on rejection.
- **M5 — first-run setup hardening.** `PostSetup` now requires the
  `X-Setup-Token` header when `SETUP_TOKEN` is configured, and logs a warning when
  setup completes from a non-loopback address.
- **M6 — login timing equalization.** `ValidateAndFill` runs a dummy bcrypt
  comparison for unknown accounts so login timing no longer reveals account
  existence. OWASP ASVS V2.1.1.
- **M7 — forgot-password no longer returns a plaintext password.** The reset
  endpoint now accepts a user-chosen `new_password` (validated with
  `ValidateNewAccountPassword`) and returns no credential; the frontend collects
  and confirms the new password. OWASP ASVS V2.4 / Forgot Password Cheat Sheet.
- **M8 — Content-Security-Policy.** Added a CSP `<meta>` to `web/index.html`
  (restricts `object-src`, `base-uri`, `form-action`, `frame-src`, `connect-src`,
  `img-src`, `font-src`). `script-src` keeps `'unsafe-inline'`/`'unsafe-eval'` for
  the inline theme boot script and dev HMR; tightening that is a follow-up.

### New / changed configuration

- `SETUP_TOKEN` (env, optional): when set, initial setup requires the matching
  `X-Setup-Token` header.
- A startup warning is logged when neither `SESSION_SECRET` nor `CRYPTO_SECRET`
  is set, because channel-key encryption (M3) and HMAC-signed tokens both derive
  from `CryptoSecret`. Set a stable, high-entropy value so encrypted keys survive
  restarts and match across nodes.

### Residual (not fixed in this pass)

- M2 (debug-mode full request-body logging), and the remaining Low/Info findings
  (committed default DB passwords, missing per-node `SESSION_SECRET` enforcement,
  reverse-tabnabbing `window.open` calls, etc.) are documented above and not yet
  changed.
