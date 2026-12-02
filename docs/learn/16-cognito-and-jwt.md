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
  - **`sub` is a UUID**: it becomes the user's ID in our database.
- Keys are fetched **lazily** and refetched when a token names an unknown key (key rotation). If the login server is down when a pod starts, the pod still starts and is ready; logged-in requests get `401` until the keys load, then recover by themselves. Readiness never depends on the login server.
- The services refuse to start without `AUTH_ISSUER` and `AUTH_CLIENT_ID`, so there is no "auth accidentally off" state.
- `pkg/auth/authtest` is a fake login server for Go tests: an RSA key, a JWKS `httptest` server, and `Token(t, sub, username, edits…)`. CI runs the module's own tests in the user-service workflow.
- **Profiles appear on first use.** The token's `sub` *is* the Snapshot user ID, so there's no table mapping "Cognito user → our user". `GET /api/me` (and following someone) calls `EnsureUser`: `INSERT … ON CONFLICT (id) DO NOTHING`, then read it back. Two tabs logging in at the same moment both get the same row; a username already owned by a different `sub` gets `409`.
- **Usernames follow Cognito's rules**, not ours: we only trim them and cap them at 128 bytes (Cognito's limit), and the display name starts as the username, cut to 64 characters. Our old `[a-z0-9_.-]` rule would have left someone who signed up as `Quang` with an account that can never get a profile. `POST /api/users` is gone: the only way to get a profile is to log in.
- **Follow and unfollow use the caller from the token.** A `follower_id` in the body or query is ignored.
- **post-service** takes the author from the token; an `author_id` in the body is ignored. It does **not** ask user-service whether the author has a profile yet: that would add a gRPC call and couple the two services. The author is always a real logged-in user now, and if their profile doesn't exist yet, `GetFollowers` simply returns nobody, so the post reaches no feeds until they follow/are followed. Accepted gap, on purpose.
- **feed-service and notification-service** return only *your* feed and inbox: the user comes from the token, and a `?user_id=` in the URL is ignored. This closes the gap noted in Milestone 2B, where anyone could read anyone's notifications by changing the URL.
- **Migration lock (2B leftover fixed):** two pods starting on an empty database both ran `CREATE SCHEMA IF NOT EXISTS`, and one crashed with a duplicate-key error (reproduced by `TestMigrate_ConcurrentOnFreshSchema`). `Migrate` in both user-service and post-service now runs inside a transaction that takes `pg_advisory_xact_lock`, so pods take turns.
- **Frontend:** `frontend/src/auth.ts` is the only file that knows about `oidc-client-ts` (authorization code + PKCE). Login settings are fixed at build time: `VITE_AUTH_AUTHORITY` and `VITE_AUTH_CLIENT_ID` (plus `VITE_AUTH_LOGOUT_URL` for Cognito, whose `/logout` isn't in its discovery document). Locally they come from `frontend/.env.development`.
- Tokens live in **`sessionStorage`**, so each tab or window has its own login. That's what makes the demo work: a normal window logged in as Alice, a private window as Bob.
- After the login redirect the app swaps the one-time `?code=` for tokens, removes it from the address bar, then calls `GET /api/me`. Every protected call goes through `withToken`, which renews an expired token silently (refresh token) and, if that fails or the API answers `401`, shows **"Session expired, log in again"** with a Log in button instead of an empty feed.
- The user switcher and "Create profile" form are gone. Guests can still browse all posts and profiles; anything else offers **Log in** (sign-up is on the login page).
- **Free plan check (2026-12-02):** creating and then deleting an empty `ESSENTIALS` user pool in `ap-southeast-1` worked. Cognito is allowed on this account's Free plan.

## Interview talking points

- "Our services don't know Cognito exists; they know an issuer URL and a client ID. Locally that URL points at a fake OIDC server, so the exact same token-checking code runs on my laptop and in EKS."
- "We never added a 'skip auth in dev' switch. That switch is a classic way for production to end up with no auth."
- Why check `token_use`: with Cognito, an ID token is signed by the same key and has the same `iss`. A service that only checks the signature would accept it, so a token meant for the browser could be used against the API.
- Why each service checks instead of the ALB: if a request reaches a pod some other way (another pod, a misconfigured ingress, port-forward), the pod still refuses it.
- Advisory locks: a lock on a number, not a row. Handy for "only one instance runs this at a time" (migrations, cron jobs) without a separate lock service.
- Where to keep browser tokens: `sessionStorage`/`localStorage` can be read by any script on the page, so an XSS bug could steal them. The stricter pattern is a "backend for frontend" that keeps tokens server-side in an HttpOnly cookie. We accept the trade-off here: React escapes text, there's no third-party script, and tokens expire in an hour.
- PKCE exists because a browser app can't keep a client secret: anyone can read its JavaScript.

## How to tear down

- Local: `docker compose down` stops `mock-oauth2`. It keeps nothing on disk; every restart gives fresh signing keys, so log in again after a restart.
