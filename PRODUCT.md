# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

## Users

Everyday people browsing and sharing short daily moments on desktop or mobile web. The interface speaks directly to end users as a genuine consumer social app, never exposing backend or DevOps terminology.

## Product Purpose

Snapshot is a mini photo-and-moment social network where people create profiles, follow others, publish short updates (up to 2,200 characters), and switch effortlessly between a public stream ("All Posts") and a personalized "Home Feed" containing only posts from people they follow. Success means the app feels genuinely crafted, intuitive, and enjoyable to use — never like a generic template or cluttered prototype.

## Positioning

A calm, personal moment-sharing circle focused on chronological feeds from people you deliberately follow, rather than algorithmic engagement traps.

## Operating Context

- Runs as a single-page React 19 + Vite + TypeScript web application served over relative `/api/*` paths (proxied locally via Vite to Docker Compose services; routed via CloudFront and ALB in production).
- Currently supports text captions with profile switching and follow/unfollow actions; upcoming milestones add photo uploads (S3 + thumbnails), likes, comments, notifications, and Cognito sign-in.

## Capabilities and Constraints

- **Must preserve:** creating profiles (`POST /api/users`), switching active user (`GET /api/users`), following/unfollowing (`POST`/`DELETE /api/users/{id}/follow`, `GET /api/users/{id}/followers`), publishing posts (`POST /api/posts`; events update followers' feeds in the background, so the browser must never trigger fan-out), and viewing both All Posts (`GET /api/posts`) and Home Feed (`GET /api/feed?user_id=...`).
- **Caption limit:** 1–2,200 characters.
- **API contract:** Keep `frontend/src/api.ts` endpoints and payloads compatible with the running Go microservices (`user-service`, `post-service`, `feed-service`).
- **Voice & terminology:** 100% consumer-facing language — zero DevOps, Kubernetes, Redis, gRPC, or fan-out jargon visible in the UI.
- **Future readiness:** Card structure and composer should naturally accommodate photo attachments, likes, and comments in upcoming milestones without cluttering today's screen.
- **Undecided:** Final authentication UX (Cognito hosted UI arrives in a later milestone; profile switcher remains active until then).

## Brand Commitments

- Name: **Snapshot**
- Keep all existing functionality intact and accessible while completely replacing the previous visual design.

## Evidence on Hand

- Live local backend running via `docker-compose.yml` (`post-service`, `user-service`, `feed-service`, Postgres, Redis) with real seeded/interactive profiles and posts.
- No user-uploaded photos yet (photo upload arrives in Milestone 2B); do not fabricate fake engagement metrics, customer counts, or commercial claims.

## Product Principles

1. **Consumer-first clarity:** Every label, empty state, and confirmation reads in plain, human social-app language.
2. **Effortless switching:** Creating a profile, switching who you act as, following people, and checking your Home Feed should feel immediate and unmistakable.
3. **Chronological calm:** Highlight the people you follow and their words with generous readability and zero visual clutter.
4. **Honest states:** Empty feeds, loading, and API errors guide the user clearly without inventing fake content or metrics.

## Accessibility & Inclusion

- Responsive across desktop and mobile web viewports.
- Keyboard-navigable controls, clear focus visibility, semantic landmarks/roles, and `prefers-reduced-motion` support.
