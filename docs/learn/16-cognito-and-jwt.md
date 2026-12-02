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
- **Free plan check (2026-12-02):** creating and then deleting an empty `ESSENTIALS` user pool in `ap-southeast-1` worked. Cognito is allowed on this account's Free plan.

## Interview talking points

- "Our services don't know Cognito exists; they know an issuer URL and a client ID. Locally that URL points at a fake OIDC server, so the exact same token-checking code runs on my laptop and in EKS."
- "We never added a 'skip auth in dev' switch. That switch is a classic way for production to end up with no auth."
- PKCE exists because a browser app can't keep a client secret: anyone can read its JavaScript.

## How to tear down

- Local: `docker compose down` stops `mock-oauth2`. It keeps nothing on disk; every restart gives fresh signing keys, so log in again after a restart.
