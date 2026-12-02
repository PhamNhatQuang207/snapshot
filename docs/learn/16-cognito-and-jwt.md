# 16. Cognito, OIDC and JWT checks

## What it is

- **Login server (identity provider):** a service whose only job is to know who people are. On AWS that's an **Amazon Cognito user pool**. It stores users and passwords, shows the login page, and hands out tokens.
- **OpenID Connect (OIDC):** the standard way an app talks to any login server. The app only needs two things: the server's address (the *issuer*) and its own app ID (the *client ID*). The server publishes a "discovery document" at `<issuer>/.well-known/openid-configuration` that lists every other address the app needs.
- **JWT (JSON Web Token):** the token itself. It has three parts separated by dots: a header, the claims (`sub` = who you are, `exp` = when it expires, `iss` = who issued it…), and a signature. Anyone can *read* a JWT; only the login server can *sign* one.
- **JWKS (JSON Web Key Set):** the login server's public keys. A service downloads them once and uses them to check signatures, without ever calling the login server per request. It's like checking a passport's hologram instead of phoning the passport office.
- **Authorization code flow + PKCE:** how a browser app logs in safely. The app sends you to the login page with a one-time secret's fingerprint, you come back with a short-lived code, and the app trades code + secret for tokens. A stolen code is useless without the secret.

## Why big tech uses it

- Passwords live in exactly one hardened place, not in every app.
- Every service checks tokens on its own ("zero trust"), so a request that sneaks past the edge still can't act as someone else.
- Apps speak OIDC, not "Cognito", so the login server can be swapped (Okta, Auth0, Keycloak, a fake one in tests) by changing a URL.

## How it's wired here

- **Locally**, `docker compose` runs `mock-oauth2` (`ghcr.io/navikt/mock-oauth2-server:7.0.2`) on `http://localhost:8090/default`. It is a real OIDC server with a simple login page where you type a name.
- `local/mock-oauth2/config.json` makes its tokens look like Cognito access tokens: `token_use: "access"`, `client_id: "snapshot-local"`, a `username` claim, and a fixed UUID `sub` per demo user (`alice` → `1111…`, `bob` → `2222…`, `carol` → `3333…`). Cognito's `sub` is always a UUID, so ours must be too.
- Scripts (the seed) can't click a login page, so they use the **password grant**: they post a username and password straight to the token endpoint. Our config matches on that username too. Real Cognito does the same thing for us with `admin-initiate-auth`.
- `local/auth-check.sh` proves all of this: discovery, an interactive login with PKCE for alice and bob, and a script login for bob. Rerun it whenever the image is upgraded.
- **`pkg/auth`** is one small Go module that all four services import (like `gen/go`, through a `replace` line in each `go.mod`). `Verifier.Require` wraps a route: no valid `Authorization: Bearer <token>` → `401 {"error":"unauthorized"}` with `WWW-Authenticate: Bearer`. Otherwise the handler gets `auth.FromContext(ctx)` → `{Subject, Username}`.
- What it checks, and why each one matters:
  - **signature** against the issuer's JWKS: only the real login server can mint tokens;
  - **`iss`**: a token from some other Cognito pool (or anyone's OIDC server) is useless here;
  - **`exp`**, with 60 s of slack for clock drift: stolen tokens stop working;
  - **`token_use == "access"`**: Cognito also issues *ID tokens*, meant for the app to read your name, not to call APIs. Accepting them is a known Cognito mistake;
  - **`client_id`**: Cognito access tokens have no `aud`; `client_id` says which app the token was for;
  - **no `aud` at all**: only ID tokens carry an audience. This second barrier against ID tokens was added after the local browser test, where the fake server's ID token copied `token_use: "access"` and got `200` from `/api/me`. Now it gets `401`, as a Cognito ID token would;
  - **`sub` is a UUID**: it becomes the user's ID in our database.
- Keys are fetched **lazily** and refetched when a token names an unknown key (key rotation). If the login server is down when a pod starts, the pod still starts and is ready; logged-in requests get `401` until the keys load, then recover by themselves. Readiness never depends on the login server.
- The services refuse to start without `AUTH_ISSUER` and `AUTH_CLIENT_ID`, so there is no "auth accidentally off" state.
- `pkg/auth/authtest` is a fake login server for Go tests: an RSA key, a JWKS `httptest` server, and `Token(t, sub, username, edits…)`. CI runs the module's own tests in the user-service workflow.
- **Profiles appear on first use.** The token's `sub` *is* the Snapshot user ID, so there's no table mapping "Cognito user → our user". `GET /api/me` (and following someone) calls `EnsureUser`: `INSERT … ON CONFLICT (id) DO NOTHING`, then read it back. Two tabs logging in at the same moment both get the same row. That needed care: `ON CONFLICT (id)` doesn't cover a second insert that collides on the username index first, so when the username clashes `EnsureUser` checks whether a row for *this* `sub` now exists (the other tab won) before answering `409`. The reviewer reproduced it (962 of 2000 rounds failed); `TestEnsureUser_ConcurrentSameID` now starts all callers on one signal. A username owned by a different `sub` still gets `409`.
- **Usernames follow Cognito's rules**, not ours: we only trim them and cap them at 128 characters (Cognito's limit, counted in characters, not bytes: a Vietnamese letter can take 3 bytes), and the display name starts as the username, cut to 64 characters. Our old `[a-z0-9_.-]` rule would have left someone who signed up as `Quang` with an account that can never get a profile. `POST /api/users` is gone: the only way to get a profile is to log in.
- **Follow and unfollow use the caller from the token.** A `follower_id` in the body or query is ignored.
- **post-service** takes the author from the token; an `author_id` in the body is ignored. It does **not** ask user-service whether the author has a profile yet: that would add a gRPC call and couple the two services. The author is always a real logged-in user now, and if their profile doesn't exist yet, `GetFollowers` simply returns nobody, so the post reaches no feeds until they follow/are followed. Accepted gap, on purpose.
- **feed-service and notification-service** return only *your* feed and inbox: the user comes from the token, and a `?user_id=` in the URL is ignored. This closes the gap noted in Milestone 2B, where anyone could read anyone's notifications by changing the URL.
- **Migration lock (2B leftover fixed):** two pods starting on an empty database both ran `CREATE SCHEMA IF NOT EXISTS`, and one crashed with a duplicate-key error (reproduced by `TestMigrate_ConcurrentOnFreshSchema`). `Migrate` in both user-service and post-service now runs inside a transaction that takes `pg_advisory_xact_lock`, so pods take turns.
- **Frontend:** `frontend/src/auth.ts` is the only file that knows about `oidc-client-ts` (authorization code + PKCE). Login settings are fixed at build time: `VITE_AUTH_AUTHORITY` and `VITE_AUTH_CLIENT_ID` (plus `VITE_AUTH_LOGOUT_URL` for Cognito, whose `/logout` isn't in its discovery document). Locally they come from `frontend/.env.development`.
- Tokens started in `sessionStorage` so each tab had its own login; during the AWS session we switched to **`localStorage`** so opening another tab in the same browser stays logged in (use an incognito window or a second browser profile when testing a second user).
- After the login redirect the app swaps the one-time `?code=` for tokens, removes it from the address bar, then calls `GET /api/me`. Every protected call goes through `withToken`, which renews an expired token silently (refresh token) and, if that fails or the API answers `401`, shows **"Session expired, log in again"** with a Log in button instead of an empty feed.
- The user switcher and "Create profile" form are gone. Guests can still browse all posts and profiles; anything else offers **Log in** (sign-up is on the login page).
- The people list reloads when the inbox names someone the page doesn't know yet. People now sign up in other windows, so a list loaded at page start goes stale: Alice saw "Someone followed you" for Carol until this was fixed.
- **Local stack:** every service gets `AUTH_ISSUER=http://localhost:8090/default` (what the browser sees, so it's the `iss` in every token), `AUTH_JWKS_URL=http://mock-oauth2:8080/default/jwks` (the same server, reached over the Compose network) and `AUTH_CLIENT_ID=snapshot-local`. The services wait for the fake login server to be healthy.
- **The seed logs in** as alice and bob (locally with the fake server's password grant, on AWS with `admin-initiate-auth` using the Terraform demo password, never printed), calls `/api/me` to create the profiles, has bob follow alice, adds whichever of the 5 captions alice is missing, then always waits for bob's feed and alice's "bob followed you". `make up` now runs it every time, because a rerun is safe.

- **On AWS (`infra/env/auth.tf`):** a user pool `snapshot` on the Essentials tier (free up to 10k monthly users), self sign-up with an email Cognito verifies, case-insensitive usernames, deletion protection off so `destroy` works. Its login pages live on a prefix domain `snapshot-<6 random letters>` (managed login v2, Cognito's default style); the random part avoids colliding with a domain still being released after the last `destroy`. The app client `snapshot-web` is public (no secret, code flow + PKCE, scopes `openid profile`), and its only login/logout address is the CloudFront URL. Its password flows are SRP (what the login page uses: it proves the password without sending it) and `ADMIN_USER_PASSWORD_AUTH`, which needs IAM credentials, so only the seed script can use it.
- **Demo users** `alice` and `bob` are made by Terraform with one `random_password` (a sensitive output), already confirmed, so they vanish on `destroy`. `make up` prints how to read the password.
- **Wiring:** each Argo CD app gets `AUTH_ISSUER` (`https://cognito-idp.ap-southeast-1.amazonaws.com/<pool id>`) and `AUTH_CLIENT_ID`; the JWKS URL defaults to `<issuer>/.well-known/jwks.json`, fetched through the NAT, so pods need no IAM. The ALB sends `/api/me` to user-service. SSM parameters `/snapshot/auth_authority`, `/snapshot/auth_client_id`, `/snapshot/auth_logout_url` feed `deploy-frontend.sh`, which bakes them into the build as `VITE_AUTH_*` and stops if they are missing. `up.sh` now waits for `401` (not `200`) from `/api/feed` and `/api/notifications` without a token.
- **Teardown checks:** `verify-clean.sh` also reports leftover user pools named `snapshot*` and IAM roles named `snapshot*` other than the permanent `snapshot-github-actions` (the 2B gap). The role filter runs in bash, not in an AWS `--query`, so its test can exercise it.

### Local proof (2026-12-02)

| Check | Result |
|---|---|
| Seed on an empty stack, then again | `5 new`, then `0 new`; both exit 0 |
| Alice logs in (tab 1): redirect with PKCE `S256`, back with `?code=` removed | "Signed in as @alice" |
| Alice posts; Bob logs in (separate browser context) and opens Home Feed | Alice's post is there |
| Carol logs in for the first time | Profile created: "Signed in as @carol" |
| Carol follows Alice; Alice opens Notifications | "carol followed you" |
| Alice reloads the page | Still logged in (sessionStorage) |
| Alice logs out | Guest again, no `oidc.*` keys left; Bob's window still logged in |
| No token on `/api/me`, `POST /api/posts`, `/api/feed`, `/api/notifications`, follow | `401` each |
| Garbage token / Alice's token with `sub` changed to Bob's | `401` / `401` |
| ID token on `/api/me`, `/api/feed`, `/api/notifications`, `POST /api/posts` | `401` each (was `200` before the `aud` check) |
| Access token on the same | `200` |
| `GET /api/posts`, `GET /api/users` without a token | `200` (browsing stays public) |
| `POST /api/users` | `405` (removed) |
| Browser console | 0 errors, 0 warnings |
| Container restarts | 0 |

- **Free plan check (2026-12-02):** creating and then deleting an empty `ESSENTIALS` user pool in `ap-southeast-1` worked. Cognito is allowed on this account's Free plan.

### AWS proof (2026-12-02)

| Check | Result |
|---|---|
| `make up` (Cognito `ESSENTIALS` pool + Managed Login v2 + 141 resources) | Up in `15m17s`; `seed.sh` created `5 new`, feed + inbox checked |
| Sign up with a real email on Cognito Managed Login | Verification code arrived; profile created automatically |
| Alice & Bob in two windows, post → Bob's Home Feed → notification | Verified in browser (`All Posts` now also refreshes on tab switch / Refresh button) |
| Protected routes (`POST /api/posts`, `GET /api/me`, `POST/DELETE /api/users/{id}/follow`, `GET /api/feed`, `GET /api/notifications`) without token / with ID token / with invalid token | `401` on every route and case |
| Valid Cognito access token on `GET /api/me`, `GET /api/feed`, `GET /api/notifications` | `200` |
| Public `GET /api/posts`, `GET /api/users` without a token | `200` |
| Pods (`kubectl -n snapshot get pods`) | 8/8 `1/1 Running`, `0` restarts after 21m (confirms migration advisory lock fix) |
| `make down` + `verify-clean.sh` | `141 destroyed`; `clean: nothing billable left` (including Cognito pool + IAM checks) |

## Interview talking points

- "Our services don't know Cognito exists; they know an issuer URL and a client ID. Locally that URL points at a fake OIDC server, so the exact same token-checking code runs on my laptop and in EKS."
- "We never added a 'skip auth in dev' switch. That switch is a classic way for production to end up with no auth."
- Why check `token_use`: with Cognito, an ID token is signed by the same key and has the same `iss`. A service that only checks the signature would accept it, so a token meant for the browser could be used against the API. We also refuse any token with an `aud`, because only ID tokens have one: two independent checks, and the local test showed why (the fake server's ID token passed the first).
- Why each service checks instead of the ALB (ALB OIDC / API Gateway JWT authorizer vs per-service checks): ALB or API Gateway can reject unauthenticated requests centrally at the edge, which saves pods from parsing bad tokens. Checking inside each service gives defense-in-depth: if a request bypasses the edge (another pod, a misconfigured ingress, or `kubectl port-forward`), the pod still refuses it.
- Why service-to-service gRPC traffic isn't authenticated here (mTLS / service mesh): internal gRPC calls (`feed-service` / `notification-service` → `user-service` / `post-service`) stay inside private EKS subnets and aren't exposed by the ALB. In production, big tech adds mutual TLS (mTLS) via a service mesh like Istio or Linkerd (or SPIFFE/SPIRE) so pods cryptographically prove their identity to one another and encrypt pod-to-pod traffic.
- Accepted gaps:
  - No instant token revocation before the 1-hour expiry (short-lived access tokens + refresh tokens are the standard OIDC trade-off).
  - `post-service` accepts posts from any valid token without making a synchronous gRPC check to `user-service` for profile existence (lowers coupling; posts just won't fan out until the user follows/is followed).
  - `localStorage` tokens can be read by scripts on the page if an XSS bug slips in, compared to a BFF keeping tokens in an `HttpOnly` cookie (mitigated here by React escaping, no third-party scripts, and 1-hour access tokens).
  - The Terraform `demo_password` lives in the encrypted remote state bucket and must never be printed in logs or committed.
- Advisory locks: a lock on a number, not a row. Handy for "only one instance runs this at a time" (migrations, cron jobs) without a separate lock service.
- Where to keep browser tokens: `sessionStorage`/`localStorage` can be read by any script on the page, so an XSS bug could steal them. The stricter pattern is a "backend for frontend" that keeps tokens server-side in an HttpOnly cookie. We accept the trade-off here: React escapes text, there's no third-party script, and tokens expire in an hour.
- PKCE exists because a browser app can't keep a client secret: anyone can read its JavaScript.

## How to tear down

- Local: `docker compose down` stops `mock-oauth2`. It keeps nothing on disk; every restart gives fresh signing keys, so log in again after a restart.
- AWS: `AWS_PROFILE=quang-son-free-acc make down` destroys the Cognito user pool (`deletion_protection = "INACTIVE"`), managed login domain, app client, demo users, and SSM parameters along with the rest of `infra/env`, then runs `scripts/verify-clean.sh` to confirm no `snapshot*` user pools or leftover `snapshot*` IAM roles (other than the permanent `snapshot-github-actions` CI role) remain.
