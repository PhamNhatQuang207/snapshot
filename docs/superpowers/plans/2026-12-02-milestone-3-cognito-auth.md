# Milestone 3: Cognito Authentication Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. `CLAUDE.md` and the owner's memory note take precedence: inside this approved plan, work without pausing after every step, but **ASK** before every push, `terraform apply`, `make up`/`make down` and any other AWS change.

**Goal:** Replace "pick a user" with real login. Cognito (on AWS) or a fake OIDC server (locally) issues access tokens, every Go service checks them itself, and who you are comes only from the token.

**Architecture:** One shared Go module, `pkg/auth`, checks tokens against the issuer's public keys (JWKS). Each service wraps its protected routes with it. user-service creates a profile the first time it sees a new `sub`. The React app uses `oidc-client-ts` (authorization code + PKCE) and sends `Authorization: Bearer`. Terraform creates the user pool, domain, app client and demo users in `infra/env`, so they go away on every `make down`.

**Tech Stack:** Go 1.27, `github.com/coreos/go-oidc/v3`, pgx/v5, React 19 + `oidc-client-ts`, Vitest, `ghcr.io/navikt/mock-oauth2-server`, Terraform AWS provider `~> 6.59`, Argo CD, GitHub Actions.

**Spec:** `docs/superpowers/specs/2026-12-02-milestone-3-cognito-auth-design.md` (read it with this plan; § numbers below refer to it).

## Global Constraints

**Working rules**
- Work on a new local branch, `milestone-3`, created from the current `milestone-2b` HEAD, which holds the two unpushed doc commits. Push only with `git push origin HEAD:main`, and only after the owner says yes.
- Tick each step in this file once it's proven, and include the ticks in that task's commit.
- Before every commit: read `git status`, stage only the task's files plus this plan, use the repo-local identity, and end the message with the current Claude attribution line. Never commit Terraform plans or state, tokens, or demo passwords.
- TDD: write the failing test, watch it fail, implement, watch it pass.
- **Every task adds to learning note 16** (`docs/learn/16-cognito-and-jwt.md`) under exactly these headings: `## What it is`, `## Why big tech uses it`, `## How it's wired here`, `## Interview talking points`, `## How to tear down`. Commit the note with the task.

**Fixed values**
- Environment variables, for all four services: `AUTH_ISSUER` (required), `AUTH_CLIENT_ID` (required), `AUTH_JWKS_URL` (optional; default `<AUTH_ISSUER>/.well-known/jwks.json`). If a required one is missing, the service exits at startup.
- Token checks: RS256 signature from JWKS, `iss == AUTH_ISSUER`, `exp` (with 60 s clock skew allowed), `token_use == "access"`, `client_id == AUTH_CLIENT_ID`, and `sub` must parse as a UUID. On any failure: `401`, header `WWW-Authenticate: Bearer`, body `{"error":"unauthorized"}`. Never log the token.
- Usernames: trimmed, 1–128 bytes, any characters. `display_name` = the username cut to 64 runes. The DB checks are widened to match.
- Local:
  - Issuer `http://localhost:8090/default`.
  - JWKS URL inside the network: `http://mock-oauth2:8080/default/jwks`.
  - Client ID `snapshot-local`.
  - Host port `8090` → container `8080`.
  - Fixed subjects:
    - `alice` → `11111111-1111-4111-8111-111111111111`
    - `bob` → `22222222-2222-4222-8222-222222222222`
    - `carol` → `33333333-3333-4333-8333-333333333333` (for trying out the "new user" path)
    - Any other name gets its typed name as `sub`, which isn't a UUID, so it's rejected with `401`.
- AWS:
  - User pool `snapshot`, tier `ESSENTIALS`.
  - Domain `snapshot-<random 6 lowercase>`, managed login version 2.
  - Public app client `snapshot-web`.
  - Issuer `https://cognito-idp.ap-southeast-1.amazonaws.com/<pool id>`.
  - Demo users `alice` and `bob`, with emails `alice@example.com` and `bob@example.com`, sharing one Terraform `random_password`.
- Frontend build variables: `VITE_AUTH_AUTHORITY`, `VITE_AUTH_CLIENT_ID`, `VITE_AUTH_LOGOUT_URL` (empty locally, which means use the discovery document's `end_session_endpoint`).
- SSM parameters: `/snapshot/auth_authority`, `/snapshot/auth_client_id`, `/snapshot/auth_logout_url`.
- Pinned versions:

| Dependency | Version |
|---|---|
| `github.com/coreos/go-oidc/v3` | v3.21.0 |
| `oidc-client-ts` (npm, exact) | 3.5.0 |
| `ghcr.io/navikt/mock-oauth2-server` | 7.0.2 |

## Review Focus

1. **The access token expires while the page is open** (default 1 h). The app renews it silently. If renewal fails, the user sees "Session expired, log in again", not an empty feed or a raw error (Task 6).
2. **The same new user opens two tabs at once**, so `/api/me` runs twice. Both get the same profile, and neither gets a 500 (Task 3).
3. **A token is valid but its username belongs to a different `sub`** (a re-created Cognito user, or a mapping changed locally). The answer is `409` with a clear message, not a 500 (Task 3).
4. **The login server's keys can't be reached when a service starts.** The service still starts and reports ready. Requests get `401` until the keys load, then work again without a restart (Task 2).
5. **Someone sends the ID token, or `author_id`/`user_id`/`follower_id`, to act as someone else.** It is rejected or ignored, and the action always uses the token's `sub` (Tasks 2–5).

## File Map

| Path | Responsibility |
|---|---|
| `pkg/auth/` | New Go module: `Config`, `ConfigFromEnv`, `Verifier`, middleware, `FromContext` |
| `pkg/auth/authtest/` | Test helper: an in-memory issuer (RSA key + JWKS `httptest` server) that mints tokens for service tests |
| `local/mock-oauth2/config.json` | `JSON_CONFIG` that makes the fake server issue Cognito-shaped tokens |
| `local/auth-check.sh` | Proves the fake server's tokens look like Cognito's; rerun it when the image is upgraded |
| `services/user-service/internal/users/` | `/api/me`, `EnsureUser`, follow/unfollow by token, username rule, `POST /api/users` removed |
| `services/{post,feed,notification}-service/internal/*/handler.go` | Protected routes read the caller from the token |
| `frontend/src/auth.ts` | The only file that knows about `oidc-client-ts` |
| `infra/env/auth.tf` | User pool, domain, branding, client, demo users |
| `scripts/{seed,up,deploy-frontend,verify-clean}.sh` | Tokens in the seed, `401` probes, frontend auth config, Cognito/IAM leftover checks |

## Execution

Native (owner, 2026-12-02): I implement every task in this session; one fresh whole-branch review (Task 9 Step 1) before any push. ASK before every push, apply, `make up`/`make down` and AWS change.

---

### Task 1: Branch, fake login server check, and the $0 Cognito probe

**Files:**
- Create: `local/mock-oauth2/config.json`, `local/auth-check.sh`, `docs/learn/16-cognito-and-jwt.md`
- Modify: `docker-compose.yml` (add only the `mock-oauth2` service)

**Interfaces:**
- Produces: a running `mock-oauth2` service that issues the Fixed-values tokens, and `local/auth-check.sh` (exits 0 when they're right). Also records which non-interactive way to get a token works (password grant with a `requestParam: "username"` mapping, or a scripted code flow). Task 7's seed uses that way.

- [x] **Step 1:** `git switch -c milestone-3`.
- [x] **Step 2: Write the failing check.** `local/auth-check.sh` (bash, curl, jq; needs `openssl` only for PKCE). It must:
  - fetch `http://localhost:8090/default/.well-known/openid-configuration` and check `issuer == "http://localhost:8090/default"`;
  - log in interactively as `alice` (GET authorize with PKCE, POST the login form `username=alice`, take `code` from the `302`, exchange it at the token endpoint);
  - decode the access token's payload and assert `sub == "11111111-1111-4111-8111-111111111111"`, `username == "alice"`, `token_use == "access"`, `client_id == "snapshot-local"`, `iss == "http://localhost:8090/default"`;
  - do the same for `bob`;
  - get a token for `bob` **non-interactively** and assert the same claims.
- [x] **Step 3:** Run it before the service exists. Expected: FAIL (connection refused).
- [x] **Step 4:** Add `mock-oauth2` to Compose:
  - image pinned as in the table, port `8090:8080`;
  - `JSON_CONFIG_PATH` pointing at the mounted read-only `config.json`, with `interactiveLogin: true`;
  - mappings with `requestParam: "subject"` (interactive login) for `alice`/`bob`/`carol` that set `sub`, `username`, `token_use`, `client_id`;
  - the same claims for the non-interactive path;
  - a healthcheck.
- [x] **Step 5:** Run `local/auth-check.sh`. Expected: `ok` lines and exit 0. If a claim can't be set (for example `sub` can't be overridden), stop and tell the owner. Don't work around it in service code.
- [x] **Step 6: ASK the owner, then run the $0 probe.** It must pass before any `make up`. In `ap-southeast-1`:
  - `aws cognito-idp create-user-pool --pool-name snapshot-probe --user-pool-tier ESSENTIALS --deletion-protection INACTIVE`
  - then `delete-user-pool` with the returned ID
  - then `list-user-pools --max-results 10` shows no `snapshot-probe`.

  If creation is refused, stop and report it to the owner.
- [x] **Step 7:** Start note 16: what OIDC, JWT, JWKS and PKCE are, and why there's a fake server locally. Commit: `chore(local): fake OIDC server with Cognito-shaped tokens`.

### Task 2: `pkg/auth` shared module

**Files:**
- Create: `pkg/auth/go.mod` (module `github.com/PhamNhatQuang207/snapshot/pkg/auth`, `go 1.27.3`), `pkg/auth/auth.go`, `pkg/auth/auth_test.go`, `pkg/auth/authtest/authtest.go`
- Modify: `.github/workflows/{post,user,feed,notification}-service.yml` (add `"pkg/auth/**"` to both `paths` lists, and run `go vet`/`go test` for `pkg/auth` in the `test` job of one workflow, `user-service.yml`)

**Interfaces:**
- Produces:
  - `type Config struct { Issuer, ClientID, JWKSURL string }`
  - `func ConfigFromEnv() (Config, error)`: reads the three env vars, applies the JWKS default, and errors if `AUTH_ISSUER` or `AUTH_CLIENT_ID` is empty.
  - `type Identity struct { Subject, Username string }`
  - `func NewVerifier(cfg Config) *Verifier`: does no network I/O. Keys are fetched lazily and refetched when a token has an unknown `kid` (`oidc.NewRemoteKeySet` + `oidc.NewVerifier` with `SkipClientIDCheck: true`; the key fetches use an HTTP client with a 5 s timeout).
  - `func (v *Verifier) Verify(ctx context.Context, raw string) (Identity, error)`
  - `func (v *Verifier) Require(next http.Handler) http.Handler`: returns the 401 described in Fixed values, or puts the Identity on the request context.
  - `func FromContext(ctx context.Context) (Identity, bool)`
  - `authtest`:
    - `func NewIssuer(t testing.TB) *Issuer` (starts an `httptest` JWKS server; closed by `t.Cleanup`);
    - `func (i *Issuer) Config() auth.Config` (issuer URL, client `test-client`, JWKS URL);
    - `func (i *Issuer) Token(t testing.TB, sub, username string, edit ...func(claims map[string]any)) string`: a valid access token unless `edit` changes the claims;
    - `func (i *Issuer) SetDown(down bool)`: makes the JWKS endpoint answer 503.

- [x] **Step 1: Write the failing tests** in `auth_test.go`, table-driven. Each request goes through `Require` to a handler that echoes the Identity:
  - `TestRequire_ValidToken`: 200, with the body showing the sub and username.
  - `TestRequire_Rejects` returns `401`, the `WWW-Authenticate: Bearer` header and body `{"error":"unauthorized"}` for each of these cases:
    - no header
    - `Basic …` instead of a bearer token
    - an empty bearer token
    - a garbage token
    - an expired token (`exp` = now − 2 min)
    - a wrong `iss`
    - a wrong `client_id`
    - `token_use: "id"`
    - a non-UUID `sub` (`"alice"`)
    - a token signed by another key
    - an unknown `kid`
    - `alg: none`
  - `TestRequire_AcceptsLowercaseBearer`.
  - `TestRequire_ClockSkew`: `exp` = now − 30 s is accepted.
  - `TestVerifier_KeysUnavailableThenRecover`: with `SetDown(true)` the request gets 401. After `SetDown(false)`, the same token gets 200 from the same Verifier.
  - `TestConfigFromEnv`: it errors without the issuer and errors without the client ID, and the JWKS URL defaults to `<issuer>/.well-known/jwks.json`.
- [x] **Step 2:** `go test -C pkg/auth ./...`. Expected: FAIL (it doesn't compile).
- [x] **Step 3:** Implement `auth.go` and `authtest.go` to the interfaces above, then `go mod tidy`.
- [x] **Step 4:** `go vet -C pkg/auth ./... && go test -C pkg/auth -race ./...`. Expected: PASS.
- [x] **Step 5:** Add the CI path filters and the `pkg/auth` test run. Note 16: why each service checks tokens itself, and what `token_use` and `client_id` guard against. Commit: `feat(auth): shared JWT verifier module`.

### Task 3: user-service: `/api/me`, profiles from tokens, follows by token

**Files:**
- Modify:
  - `services/user-service/{go.mod,Dockerfile}` (add `replace … pkg/auth => ../../pkg/auth`, and copy `pkg/auth` the same way `gen/go` is copied)
  - `internal/users/{user.go,handler.go,postgres.go,schema.sql}`
  - `cmd/server/main.go`
- Test: `internal/users/{handler_test.go,postgres_test.go,fake_store_test.go}`

**Interfaces:**
- Consumes: `auth.ConfigFromEnv`, `auth.NewVerifier`, `(*Verifier).Require`, `auth.FromContext`, `authtest.NewIssuer` (Task 2).
- Produces:
  - `Store.EnsureUser(ctx context.Context, id, username, displayName string) (User, error)`. It replaces `CreateUser` and returns `ErrUsernameTaken` when the username belongs to a different `id`.
  - `NewHandler(store Store, publisher EventPublisher, verifier *auth.Verifier, logger *slog.Logger) http.Handler`
  - `GET /api/me` → `200 User`.
  - Follow and unfollow no longer read `follower_id`.

- [x] **Step 1: Write the failing handler tests**, using the fake store and an `authtest` issuer:
  - `TestMe_CreatesProfileOnFirstCall`: 200, `id` = token sub, `username` = token username, `display_name` = username.
  - `TestMe_SecondCallReturnsSameProfile`.
  - `TestMe_UsernameRules`: `"Quang"` and `"quang@home"` are accepted; a 128-byte name is accepted; a whitespace-only name gives 422; a 200-rune name has its display name cut to 64 runes.
  - `TestMe_UsernameOwnedByOtherSub`: 409 with `{"error":"username already taken"}`.
  - `TestMe_NoToken`: 401.
  - `TestFollow_UsesTokenSubject`: the body's `follower_id` is ignored; the store gets follower = token sub; the follower's profile is ensured first; the response is 204; the event is published as before.
  - `TestUnfollow_UsesTokenSubject`: the query's `follower_id` is ignored.
  - `TestFollow_NoToken`: 401.
  - `TestCreateUserRouteRemoved`: `POST /api/users` gives 405.
  - The public routes (`GET /api/users`, `/api/users/{id}`, `/followers`) still answer without a token.
- [x] **Step 2: Write the failing Postgres tests** (`USERS_TEST_DATABASE_URL`):
  - `TestEnsureUser_Idempotent`.
  - `TestEnsureUser_ConcurrentSameID`: 10 goroutines → one row, no errors.
  - `TestEnsureUser_UsernameTakenByOtherID`.
  - `TestMigrate_ConcurrentOnFreshSchema`: drop schema `users`, run `Migrate` from 4 goroutines at once, all succeed. This is the leftover 2B finding.
  - `TestMigrate_WidensUsernameCheck`: works on an existing table that has the old `CHECK`.
- [x] **Step 3:** Run both test sets. Expected: FAIL.
- [x] **Step 4: Implement.**
  - `EnsureUser`: `INSERT … ON CONFLICT (id) DO NOTHING`, then `SELECT` by id; a unique violation on `username` → `ErrUsernameTaken`.
  - `Migrate`: run the schema inside one transaction that first takes `pg_advisory_xact_lock(<constant key>)`.
  - `schema.sql`: idempotent `ALTER … DROP CONSTRAINT IF EXISTS` / `ADD CONSTRAINT` for `username` length 1–128.
  - Route wiring: `verifier.Require` on `GET /api/me`, `POST /api/users/{id}/follow` and `DELETE /api/users/{id}/follow`. Remove `createUser`, `ValidateUsername`'s character rule and `normalizeUsername`'s lowercasing.
  - `main.go`: `auth.ConfigFromEnv`, and exit on error.
- [x] **Step 5:** `go vet ./... && go test ./...` plus the Postgres tests. Expected: PASS.
- [x] **Step 6:** `docker build -f services/user-service/Dockerfile .` succeeds. Note 16: profiles created on first use, and why `sub` is the ID. Commit: `feat(user-service): profiles and follows from the login token`.

### Task 4: post-service: author from the token

**Files:**
- Modify: `services/post-service/{go.mod,Dockerfile}`, `internal/posts/{handler.go,post.go,postgres.go}`, `cmd/server/main.go`
- Test: `internal/posts/{handler_test.go,postgres_test.go}`

**Interfaces:**
- Consumes: Task 2's API.
- Produces: `NewHandler(store Store, verifier *auth.Verifier, logger *slog.Logger) http.Handler`. `Store.Create(ctx, authorID, caption)` is unchanged.

- [x] **Step 1: Write the failing tests:**
  - `TestCreate_AuthorFromToken`: a body with `author_id: "someone-else"` → the store gets the token sub.
  - `TestCreate_NoToken`: 401, and nothing is stored.
  - `TestList_Public`: works without a token.
  - Postgres `TestMigrate_ConcurrentOnFreshSchema`: same as in Task 3, for schema `posts`.
- [x] **Step 2:** Run them. Expected: FAIL.
- [x] **Step 3: Implement.**
  - Put `Require` on `POST /api/posts`.
  - Drop `author_id` from the request struct, and drop `ValidateAuthorID`/`MaxAuthorIDLen` and their tests.
  - Add the advisory-lock migration.
  - Wire `main.go`.
- [x] **Step 4:** Tests, `go vet`, and `docker build`. Expected: PASS. Note 16: the accepted "author without a profile yet" gap (spec §7.4). Commit: `feat(post-service): author comes from the login token`.

### Task 5: feed-service and notification-service: your own feed and inbox

**Files:**
- Modify: `services/{feed,notification}-service/{go.mod,Dockerfile,cmd/server/main.go}`, `internal/feed/handler.go`, `internal/notifications/handler.go`
- Test: the matching `handler_test.go` files

**Interfaces:**
- Consumes: Task 2's API.
- Produces: each `NewHandler(…)` gains a `verifier *auth.Verifier` parameter, just before `logger`.

- [x] **Step 1: Write the failing tests** for each service:
  - `TestGetFeed_UsesTokenSubject`: `?user_id=other` is ignored, and the store is asked for the token sub.
  - `TestGetFeed_NoToken`: 401.
  - `TestListNotifications_UsesTokenSubject` and `TestListNotifications_NoToken`, the same way.
  - `/healthz` and `/readyz` still answer without a token.
- [x] **Step 2:** Run them. Expected: FAIL.
- [x] **Step 3:** Put `Require` on `GET /api/feed` and `GET /api/notifications`, read `auth.FromContext`, remove the `user_id` parsing, and wire both `main.go` files.
- [x] **Step 4:** Run the four-service unit test loop from `CLAUDE.md` and both `docker build`s. Expected: PASS. Note 16: closing the "public inbox" gap. Commit: `feat(feed,notification): read your own feed and inbox from the token`.

### Task 6: Frontend: log in, log out, tokens on API calls

**Files:**
- Create: `frontend/src/auth.ts`, `frontend/src/auth.test.ts`, `frontend/.env.development`
- Modify: `frontend/src/{api.ts,App.tsx,App.test.tsx,Notifications.tsx,Notifications.test.tsx}`, `frontend/vite.config.ts`, `frontend/package.json`, `frontend/package-lock.json`

**Interfaces:**
- Produces:
  - `auth.ts`:
    - `login(): Promise<void>`
    - `logout(): Promise<void>` (uses `VITE_AUTH_LOGOUT_URL` with Cognito's `client_id` and `logout_uri` parameters when it's set; otherwise the standard end-session flow)
    - `completeLoginIfCallback(): Promise<void>` (handles `?code=&state=`, then cleans the URL)
    - `getAccessToken(): Promise<string | null>` (silent renew when expired)
    - `onSessionExpired(cb: () => void): () => void`
  - `api.ts`: `getMe(token)`, `followUser(followeeId, token)`, `unfollowUser(followeeId, token)`, `createPost(caption, token)`, `getFeed(token)`, `listNotifications(token)`. A `401` throws an `UnauthorizedError`. `createUser` is removed.
  - The `UserManager` uses `sessionStorage`, `redirect_uri = window.location.origin + "/"` and `scope = "openid profile"`.

- [x] **Step 1: Write the failing tests.** Mock `auth.ts`; `fetch` is already faked.
  - `App.test.tsx`:
    - Logged out, all posts and profiles show, plus a "Log in" button; Home Feed and Notifications prompt for login; there's no user switcher and no create-user form.
    - Logged in, `/api/me` is called once, with the bearer token, and the pill shows "@alice".
    - Posting sends `Authorization: Bearer <token>` and no `author_id`.
    - Follow sends no `follower_id`.
    - A 401 from any call shows "Session expired, log in again".
    - "Log out" calls `logout()`.
  - `Notifications.test.tsx`: the inbox request carries the token and no `user_id`.
  - `auth.test.ts`: `completeLoginIfCallback` cleans the URL after a callback and does nothing without one.
- [x] **Step 2:** `npm test -- --run`. Expected: FAIL.
- [x] **Step 3:** `npm install --save-exact oidc-client-ts@3.5.0`. Implement `auth.ts`, `api.ts` and the `App` changes in the existing visual language (`DESIGN.md`).
  - Add the Vite proxy entry `'/api/me': 'http://localhost:8081'`.
  - `.env.development` sets `VITE_AUTH_AUTHORITY=http://localhost:8090/default` and `VITE_AUTH_CLIENT_ID=snapshot-local`.
- [x] **Step 4:** `npm test -- --run && npm run build && npm run lint`. Expected: PASS. Note 16: PKCE, why tokens live in `sessionStorage` (one login per tab, which is what makes the two-window demo work), and the XSS trade-off. Commit: `feat(frontend): log in with OIDC and send bearer tokens`.

### Task 7: Local wiring, the seed, and the local proof

**Files:**
- Modify: `docker-compose.yml` (auth env vars on all four services; they depend on `mock-oauth2` being healthy), `scripts/seed.sh`, `scripts/up.sh` (seed step), `docs/learn/16-cognito-and-jwt.md`

**Interfaces:**
- Consumes: the token method from Task 1, and the routes from Tasks 3–5.
- Produces: `scripts/seed.sh <base_url>`. For a `localhost` base it gets tokens from `mock-oauth2`. Otherwise it gets them with `aws cognito-idp admin-initiate-auth --auth-flow ADMIN_USER_PASSWORD_AUTH`, using pool and client IDs from `terraform -chdir=infra/env output` and the password from `terraform output -raw demo_password`. It never prints the password.

- [x] **Step 1:** Add the Compose env from Fixed values. For the local schema change, `docker compose down -v` is allowed, because local data is throwaway.
- [x] **Step 2: Rewrite the seed.**
  - Get tokens for alice and bob, then call `GET /api/me` for both.
  - Bob follows alice.
  - Create the 5 captions **only if alice has fewer than 5 posts**.
  - **Always** run the feed check and the notification check, using bob's and alice's tokens.
  - In `up.sh`, always run the seed (the "skip if posts exist" branch goes away). This fixes the 2B finding: a rerun after a failed seed now finishes the checks.
- [x] **Step 3:** `docker compose up -d --build && ./scripts/seed.sh http://localhost:5173`, then run it a second time. Expected: both runs exit 0, and the second creates no posts.
- [x] **Step 4: Prove it in the browser** with Playwright, two browser contexts:
  - log in as `alice` in one and `bob` in the other;
  - alice posts, and it appears in bob's Home Feed;
  - bob follows `carol`'s profile after carol logs in once in a third context, and carol's Notifications show it;
  - log out, and Home shows the login prompt;
  - `curl` without a token to `/api/feed` gives 401.

  Save the results table in note 16.
- [x] **Step 5:** Commit: `feat(local): login-backed local stack and seed`.

### Task 8: AWS wiring (Terraform and scripts, no apply)

**Files:**
- Create: `infra/env/auth.tf`
- Modify: `infra/env/{outputs.tf,params.tf,addons.tf,edge.tf}`, `scripts/{up.sh,deploy-frontend.sh,verify-clean.sh,verify-clean_test.sh}`

**Interfaces:**
- Produces:
  - outputs `cognito_user_pool_id`, `cognito_client_id`, `auth_issuer`, and `demo_password` (sensitive);
  - the three SSM parameters from Fixed values;
  - `env.AUTH_ISSUER` and `env.AUTH_CLIENT_ID` on all four Argo CD apps.

- [ ] **Step 1: Write the failing tests** in `verify-clean_test.sh`:
  - a leftover user pool → `LEFT: Cognito user pools`, exit 1;
  - an IAM role `snapshot-feed-service` → `LEFT: IAM roles`;
  - with only `snapshot-github-actions` present, the result is clean.

  Teach the fake `aws` to answer `cognito-idp list-user-pools` (from `POOL`) and `iam list-roles` (from `ROLES`).
- [ ] **Step 2:** `bash scripts/verify-clean_test.sh`. Expected: the new cases FAIL.
- [ ] **Step 3:** Add both checks to `verify-clean.sh`:
  - pools whose name starts with `snapshot`;
  - roles whose name starts with `snapshot`, except `snapshot-github-actions`.

  Rerun the test. Expected: all `ok`.
- [ ] **Step 4: Write `auth.tf`** from spec §7.6 and Fixed values:
  - **user pool:** `deletion_protection = "INACTIVE"`, `username_configuration { case_sensitive = false }`, required `email`, `auto_verified_attributes = ["email"]`, `email_configuration` `COGNITO_DEFAULT`;
  - **domain:** `managed_login_version = 2`, plus `aws_cognito_managed_login_branding` with `use_cognito_provided_values = true`;
  - **client:** no secret; flows `["code"]`; scopes `["openid", "profile"]`; identity provider `COGNITO`; callback and logout URLs `["https://${aws_cloudfront_distribution.this.domain_name}/"]`; `explicit_auth_flows = ["ALLOW_REFRESH_TOKEN_AUTH", "ALLOW_ADMIN_USER_PASSWORD_AUTH"]`; `prevent_user_existence_errors = "ENABLED"`;
  - **demo users:** `random_password` (length 20, at least one of each class) and two `aws_cognito_user` with `message_action = "SUPPRESS"` and `email_verified = "true"`.

  Add the `/api/me` path to the `user_service` listener rule, plus the outputs, SSM parameters and Argo CD env.
- [ ] **Step 5: Update the scripts.**
  - `up.sh` step 4: expect `401` from `/api/feed` and `/api/notifications` without a token. Add a line saying how to read the demo password.
  - `deploy-frontend.sh`: read the three SSM parameters and export them as the `VITE_AUTH_*` build variables. If they're missing, stop.
- [ ] **Step 6:** In `infra/env`, run `terraform fmt -check && terraform validate && tflint`, then `terraform plan -out=$SCRATCH/m3.tfplan`, with the plan file kept outside the repo. Expected: only additions, which are the Cognito resources and the new parameters, plus updates to the listener rule and the Argo CD apps. Show the summary to the owner. Note 16: the AWS wiring and the teardown checks. Commit: `feat(infra): Cognito user pool, login domain and demo users`.

### Task 9: Reviews, push, and the AWS session

- [ ] **Step 1:** Have a fresh reviewer, who didn't write this code, check the branch from its start to `HEAD` against the spec, this plan and Review Focus (superpowers:requesting-code-review). Fix Critical and Important findings test-first, and rerun the affected suites. Show the owner every finding, fix and deferred item.
- [ ] **Step 2: ASK, then push** (`git push origin HEAD:main`). Wait for every workflow to be green and for the image-tag bump commits. Then `git pull --rebase` onto them.
- [ ] **Step 3: ASK, then `make up`.** Expected: the stack is up, the seed passes, and the API probes get `401`.
- [ ] **Step 4: Prove it on AWS** and record each result in note 16's table:
  - sign up a brand-new user on the managed login page (a real email code arrives) and see the profile appear;
  - log in as alice and bob in two windows, then post → Bob's feed → notification;
  - each protected route without a token, and with an ID token, gets `401`;
  - pods show 0 restarts on first start (checks the migration-lock fix).
- [ ] **Step 5: ASK, then `make down`.** Expected: `verify-clean` prints `clean: nothing billable left`, which now includes the Cognito and IAM checks.

### Task 10: Wrap up

- [ ] **Step 1:** Finish note 16, including the interview talking points: ALB or API Gateway auth vs checking in each service, why service-to-service traffic isn't authenticated here (mTLS / service mesh), and the accepted gaps.
- [ ] **Step 2:** Update `CLAUDE.md`:
  - Milestone 3 is completed;
  - next is photos;
  - this plan is the latest plan;
  - add `pkg/auth/` and `local/mock-oauth2/` to the layout;
  - add the `pkg/auth` test command.

  Update `README.md` to match.
- [ ] **Step 3:** Commit: `docs: complete Milestone 3`. Show the commits that aren't pushed yet, then **ASK** before pushing. The environment is down, so the push must not trigger `make up`.
