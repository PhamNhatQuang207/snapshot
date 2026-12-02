# Milestone 3: Cognito authentication — design

Date: 2026-12-02. Status: draft for owner approval.
Parent spec (binding): `2026-10-26-devops-learning-platform-design.md` §4 "Auth: Amazon Cognito user pool with the hosted UI; callback URL is the CloudFront domain. Each Go service validates the Cognito JWT itself."
Agreed order of the remaining milestones: **Cognito (this)** → photos and thumbnail Lambda → observability → HPA and resilience demos → Ansible.

## 1. Intent

Today Snapshot has no identity. The browser picks a user from a switcher and sends that ID with each request (`author_id` on posts, `follower_id` on follows, `user_id` on the feed and notifications). Anyone can act as anyone. In Milestone 2B a post was even accepted from an author who doesn't exist.

This milestone replaces that with real login. Amazon Cognito issues tokens, and each Go service checks the token itself. The owner is learning DevOps, so the point is to understand how large companies handle identity:

- a managed identity provider issues the tokens;
- the app talks only to a standard login server (OpenID Connect), so it doesn't care which one;
- every service checks tokens on its own (zero trust at the edge of each service);
- local development keeps working without AWS.

## 2. Decisions made with the owner

| # | Decision | Owner's choice |
|---|---|---|
| D1 | How the "Alice posts, Bob sees it" demo works | **Two browser windows** (e.g. a normal and a private window), each logged in as a different user. The user switcher is removed; there is no "log in as" shortcut. |
| D2 | How a Cognito login becomes a Snapshot profile | **Automatically, on first use.** The Cognito `sub` (a permanent UUID) *is* the Snapshot user ID. The username is chosen on Cognito's sign-up page. The first time user-service sees a valid token for an unknown `sub`, it creates the profile from the token's claims. |
| D3 | How local development works | **Standard OIDC everywhere, with a fake login server locally.** Frontend and services know only "a standard login server at this URL". On AWS that's Cognito; locally it's `mock-oauth2-server` in `docker compose`. The token-checking code is identical in both. |

## 3. Goals

1. Users sign up and log in through Cognito's managed login page (authorization code flow with PKCE). There is no password form in our own code.
2. All four Go services check the access token on protected routes. They check the signature against the issuer's public keys (JWKS), plus `iss`, `exp`, `token_use = access` and `client_id`.
3. Who you are comes only from the token. Request fields that named the acting user (`author_id`, `follower_id`, `user_id`) are removed from the browser API.
4. The profile is created automatically on first use (D2).
5. `docker compose up` gives working login locally through the fake login server, with no AWS involved.
6. `make up` creates the user pool, app client and login domain. It points the callback and logout URLs at that session's CloudFront domain, wires the settings into services and frontend, and seeds Alice and Bob with known demo passwords. `make down` removes all of it, and `verify-clean.sh` proves that.
7. A learning note, `docs/learn/16-cognito-and-jwt.md`, with the usual headings.

## 4. Non-goals

- Social or enterprise login (Google, SAML), MFA, user groups and roles, an admin UI.
- Profile editing, account deletion, password-reset UI beyond what Cognito's page already gives.
- Authenticating service-to-service traffic: gRPC between services and SNS/SQS events stay as they are. mTLS and a service mesh are covered in the learning note as interview talking points only.
- Login enforced at the ALB, CloudFront or an API Gateway. The parent spec chose per-service checks; the note explains the alternatives.
- AWS Amplify or other Cognito-specific frontend SDKs.

## 5. Anti-goals (failure even if it "works")

- Any "pretend to be user X" bypass: a dev flag, a header, or a query parameter that skips token checks. This includes local development.
- Demo passwords, client secrets or tokens committed to the public repo, or printed into committed docs.
- Cognito resources that survive `make down`, or that collide on the next `make up` (e.g. a fixed login-domain prefix that is still being deleted).
- Anything that moves Cognito off the free allowance: the Plus plan, or features that bill per use.

## 6. Constraints

- Cognito **Essentials** feature plan: free up to 10,000 monthly active users and includes the newer managed login page. Never Plus, which has no free allowance.
- The AWS Free plan is believed, not confirmed, to include Cognito. **The first AWS step is a $0 probe**: create an empty user pool with the CLI, then delete it. Ask the owner before running it. If Cognito is blocked, stop and come back to the owner.
- The CloudFront domain changes on every `make up`, so callback and logout URLs come from Terraform, never hard-coded.
- Region `ap-southeast-1`. Everything for Cognito lives in `infra/env` (disposable). Nothing goes in `infra/bootstrap`.
- The repo is public. Terraform state already holds secrets; demo passwords may live in state, as the DB password does, but never in git.
- The existing rules in `CLAUDE.md` all still apply (TDD, ask before apply/push/destroy, teardown hygiene).

## 7. Design

### 7.1 Login flow (both environments)

```
Browser ── redirect ──> login server (/oauth2/authorize, PKCE)
        <── redirect with ?code= ──
        ── POST /oauth2/token ──> access token (+ id, refresh)
        ── GET /api/... Authorization: Bearer <access token> ──> Go service
                                                     checks signature via cached JWKS,
                                                     iss, exp, token_use, client_id
```

- **AWS:** the login server is the Cognito user pool. Its issuer is `https://cognito-idp.ap-southeast-1.amazonaws.com/<pool id>`, and the login pages are on the pool's prefix domain.
- **Local:** the login server is `mock-oauth2-server`, with interactive login on.

### 7.2 Frontend

- Use `oidc-client-ts` for the authorization code + PKCE flow, the redirect back to `/`, token storage (default `sessionStorage`, so each window or tab has its own login, which is what D1 needs) and token refresh.
- Config at build time: `VITE_AUTH_AUTHORITY` and `VITE_AUTH_CLIENT_ID`, plus whatever logout needs (Cognito's `/logout` endpoint is not in its discovery document). Locally these come from `frontend/.env.development`. On AWS, `scripts/deploy-frontend.sh` reads them from new SSM parameters under `/snapshot/`, the same way it reads the bucket today. The CI role can already read `/snapshot/*`.
- `api.ts` adds `Authorization: Bearer` on protected calls and stops sending `author_id`, `follower_id` and `user_id`.
- The user switcher and "create user" form go away. The page has Log in and Log out buttons and shows "Signed in as …". Right after login it calls `GET /api/me` (§7.4) so the profile exists before anything else.
- Logged out, the page still shows all posts and profiles (public reads). Actions that need login prompt you to log in.

### 7.3 Token checking in Go: one shared module

- New module `pkg/auth` (`github.com/PhamNhatQuang207/snapshot/pkg/auth`), pulled into each service with a `replace` directive, the same pattern as `gen/go`. Each service's Dockerfile copies it like `gen/go`.
- It provides HTTP middleware that:
  - reads `Authorization: Bearer <token>`;
  - checks the signature against JWKS (fetched once, cached, refreshed when it sees an unknown key ID), plus `iss`, `exp` (small clock-skew allowance), `token_use == "access"` and `client_id == <configured client>`;
  - puts `{Subject, Username}` in the request context;
  - on any failure, answers `401` with a JSON error in the same shape as today's errors, and never logs the token.
- Config, through environment variables:
  - `AUTH_ISSUER` (required);
  - `AUTH_CLIENT_ID` (required);
  - `AUTH_JWKS_URL` (optional; defaults to `<issuer>/.well-known/jwks.json`). It exists because locally the browser sees the issuer as `http://localhost:<port>/…` while containers have to fetch keys from `http://mock-oauth2:…`.

  A service refuses to start if the required values are missing, so there's no silent "auth off" mode.
- **Library: builder's call.** It must check the signature and claims as above and handle key rotation. The proposal is `github.com/coreos/go-oidc/v3` with its client-ID check turned off, because Cognito access tokens have no `aud`, plus our own `token_use` and `client_id` checks. Any other mature JWKS-aware library is fine; hand-rolled crypto is not.
- `/healthz` and `/readyz` stay public. Readiness must not depend on reaching the issuer; JWKS is fetched lazily and the fetch is retried.

### 7.4 What changes in each service

| Service | Route | Before | After |
|---|---|---|---|
| user-service | `GET /api/me` | — | **New, auth.** Returns your profile, creating it on first call from token claims (`sub` → `id`, `username` → `username` and `display_name`). Safe to call many times, and safe if two calls race. |
| user-service | `POST /api/users` | create a user by hand | **Removed.** Profiles come only from tokens. |
| user-service | `POST`/`DELETE /api/users/{id}/follow` | follower in body/query | **Auth.** Follower = token `sub`. Makes sure the follower's profile exists first (same create-if-missing path as `/api/me`). The `user.followed` event is unchanged. |
| user-service | `GET /api/users`, `GET /api/users/{id}`, `GET /api/users/{id}/followers` | public | public, unchanged |
| post-service | `POST /api/posts` | optional `author_id` in body | **Auth.** Author = token `sub`. `author_id` in the body is ignored. Outbox/SNS flow unchanged. post-service does **not** check that the author's profile exists *(my call)*: that would need a new gRPC call and a new dependency between the services. The author is always a real Cognito user now. If their profile doesn't exist yet (e.g. a script that never called `/api/me`), `GetFollowers` on that valid UUID returns an empty list, so fan-out does nothing and nothing fails. The profile appears the first time they use the app. Recorded as an accepted gap in the learning note. |
| post-service | `GET /api/posts` | public | public, unchanged |
| feed-service | `GET /api/feed` | `?user_id=` | **Auth.** Your own feed only, from the token. `user_id` is removed. |
| notification-service | `GET /api/notifications` | `?user_id=` | **Auth.** Your own inbox only. (This closes the "inboxes are public until Cognito" gap recorded in 2B.) |

- `users.users.id` stays `uuid`. Cognito `sub` is a UUID, and the insert sets `id` explicitly instead of using the default. The local login server must therefore issue UUID `sub`s (§7.5).
- **Usernames: trust Cognito's rule, drop ours** *(my call)*. user-service's `[a-z0-9_.-]{1,32}` rule existed to check hand-typed input from `POST /api/users`, which is gone. Cognito has no pool setting that limits which characters a username can use; only a pre-sign-up Lambda could. Keeping our rule would leave someone who signs up as `Quang` with an account that can never get a profile. So user-service stores the token's `username` as given: trimmed, length 1–128 (Cognito's maximum), with the DB `CHECK` widened to match. The pool is case-insensitive, so Cognito already guarantees uniqueness; the `UNIQUE` constraint stays as a backstop. `display_name` starts as the username, cut to 64 characters. No pre-sign-up Lambda (Lambda belongs to the photos milestone). React escapes rendered text, so unusual characters are safe to show.
- gRPC servers and clients, SNS/SQS consumers and event contracts: no change.

### 7.5 Local development

- Add a `mock-oauth2` service to `docker-compose.yml` (image `ghcr.io/navikt/mock-oauth2-server`, pinned version), published on a free host port, with interactive login on.
- It must issue tokens shaped like Cognito's: UUID `sub`, plus `username`, `token_use: "access"` and `client_id` claims, configured with `JSON_CONFIG`. Typing `alice` or `bob` on its login page must always give the same UUID `sub`. How to map them (claims templates, request mappings, or the page's optional-claims box) is the builder's call; it must be repeatable without hand-typing UUIDs.
- All four services get `AUTH_ISSUER` (the browser-visible URL), `AUTH_JWKS_URL` (the in-network URL) and `AUTH_CLIENT_ID`.
- Go unit tests don't use the container. They sign test tokens with a key generated in the test and serve JWKS from `httptest`.
- `scripts/seed.sh` works against both targets: it gets tokens for Alice and Bob from whichever login server it's pointed at, then makes the same calls as today (follow, five posts, wait for Bob's feed), with tokens instead of IDs.

### 7.6 AWS (`infra/env`)

- **New file `auth.tf`** (Terraform AWS provider resources, no community module):
  - **User pool.** Essentials plan. Self sign-up allowed, email required and verified, Cognito's built-in email sender (about 50 emails a day, free). Case-insensitive usernames. Deletion protection off.
  - **Prefix domain** `snapshot-<random suffix>` with managed login (version 2). The random suffix avoids collisions with a domain still being deleted.
  - **Public app client**, no secret. Authorization code flow only, scopes `openid` and `profile`. Callback and logout URLs are `https://<cloudfront domain>/`. Auth flows: refresh tokens, plus `ADMIN_USER_PASSWORD_AUTH` so the seed script can get tokens with IAM credentials. No implicit flow. Token lifetimes left at defaults unless the builder has a reason.
  - **Demo users** Alice and Bob, created by Terraform with a `random_password` (permanent, no forced change), so they disappear on `destroy`. The password is a sensitive Terraform output. `make up` prints how to read it (`terraform output -raw demo_password`). It is never written to a file in the repo.
- **Wiring:**
  - Add `env.AUTH_ISSUER` and `env.AUTH_CLIENT_ID` to each of the four Argo CD apps in `addons.tf`, the same way `EVENTS_TOPIC_ARN` is passed today.
  - Add SSM parameters for the frontend's authority, client ID and login domain in `params.tf`.
  - Pods need no IAM for token checks, because JWKS is public over HTTPS through the NAT.
- **`scripts/up.sh`:** the step-4 readiness probe expects `401` from `/api/feed` and `/api/notifications` without a token, instead of `200` with `?user_id=probe`. The seed step runs as before.
- **`scripts/verify-clean.sh`** (with its test harness):
  - Add a check that no Cognito user pools are left.
  - Also close the IAM gap left over from 2B: report IAM roles other than the permanent `snapshot-github-actions` role. Builder decides exactly how to tell "ours" apart (name prefix or tags).
- **Leftovers from the 2B review, folded in:**
  - Pods may restart when they first start against a new database. Fix it if it's cheap; otherwise record it as an accepted risk in the plan.
  - Rerunning `make up` after a failed seed skips the feed check, because `up.sh` skips seeding when posts exist. The new seed must make a rerun after a failure finish the seeding (or at least the check).
- **Cost:** Cognito adds $0 at this scale. The environment's hourly cost is unchanged (~$0.26/h).

### 7.7 Proof (what "done" means)

| Claim | Proof |
|---|---|
| Tokens are checked correctly | Go tests: valid token → 200; missing, expired, wrong issuer, wrong `client_id`, `token_use=id`, bad signature, unknown key ID → 401. |
| No acting-as-someone-else | Tests: `author_id`, `follower_id` and `user_id` from the request are ignored or rejected; the identity always comes from the token. |
| Profile auto-creation | user-service Postgres test: first `/api/me` creates the profile, the second returns the same one, and two calls at once don't fail. |
| Local works without AWS | `docker compose up`, log in as Alice and Bob in two windows locally, Alice posts, Bob's feed and notifications show it; `seed.sh` passes locally. |
| AWS works | After the $0 probe and owner approval: `make up`; sign up a brand-new user through the managed login page (email code received); log in as Alice and Bob in two windows; post → feed → notification; protected routes without a token → 401. |
| Clean teardown | `make down`, then `verify-clean.sh` reports no user pools and no unexpected IAM roles. |

## 8. Approaches considered

1. **Standard OIDC everywhere, with a fake login server locally (chosen, D3).** One code path; the services and frontend only know "issuer URL + client ID". Costs one extra container locally, and some config so the fake server's tokens look like Cognito's.
2. **Moto's Cognito locally, with our own login form.** Moto can issue tokens but has no hosted login page. We'd have to write a password form, which contradicts the parent spec's hosted-UI choice, and local login would work differently from AWS. Rejected.
3. **A local "pretend I'm Alice" switch.** The least work, but the token-checking code never runs locally, and a bypass left on in production lets anyone become anyone. Rejected (see anti-goals).

Also rejected, on the parent spec's choice: checking login at the ALB with its built-in Cognito action, or in an API Gateway, instead of in each service. Both are covered in the learning note.

## 9. Left to the builder

- Choice of Go JWT/JWKS library, within §7.3's rules.
- How `mock-oauth2-server` maps demo usernames to fixed UUID subjects (§7.5).
- Exact frontend layout of the login/logout controls, within the existing design language (`DESIGN.md`).
- Token lifetimes and the refresh strategy in `oidc-client-ts`.
- How `verify-clean.sh` tells project IAM roles apart from the permanent CI role.
- How the frontend gets Cognito's logout URL (an extra build variable vs. building it from the login domain).
- Task breakdown and ordering in the plan, including when the $0 probe runs (it must come before any `make up`).

## 10. Calls I made (owner: check these)

- Milestone is named **Milestone 3**.
- What needs login: create post, follow/unfollow, own feed, own notifications, `/api/me`. Everything else stays public.
- `POST /api/users` is removed.
- Service-to-service traffic stays unauthenticated (non-goal, covered in the note).
- Essentials plan, self sign-up with email verification, Cognito's built-in email sender.
- Demo users are created by Terraform with a random password from Terraform state, read with `terraform output`.
- One shared Go module `pkg/auth` instead of four copies.
- The IAM gap in `verify-clean.sh` from 2B is folded into this milestone.
- Usernames follow Cognito's rule (1–128 characters, case-insensitive), not our old `[a-z0-9_.-]{1,32}`, so nobody can sign up and then be stuck without a profile.
- post-service doesn't check that a post's author has a profile (no new gRPC call); this is an accepted, harmless gap.
- Small wiring the plan must cover: ALB rule and Vite proxy for `/api/me`, CI path filters for `pkg/auth`, a reset of local Postgres for the schema change, and fake `@example.com` emails for the Terraform demo users.
