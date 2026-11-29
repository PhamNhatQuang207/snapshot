---
version: 1
slug: "frontend-src-app-tsx"
primary_target: "frontend/src/App.tsx"
related_targets: ["frontend/src/index.css","frontend/index.html"]
---

# Surface Brief: Snapshot App

## Scope & Mode

- **Surface:** Primary web application (`frontend/src/App.tsx`, `frontend/src/index.css`, `frontend/index.html`)
- **Mode:** `operate`

## Audience, Job & Constraints

- **Audience:** Everyday people sharing short daily moments and catching up with people they follow on desktop or mobile web.
- **Job:** Browse All Posts or a personalized Home Feed, switch or create a profile, follow/unfollow people, and publish captions (up to 2,200 characters).
- **Constraints:** Preserve every endpoint and behavior in `frontend/src/api.ts`; use 100% consumer-facing language (zero DevOps terms); stay responsive across `1440x900` desktop and `390x844` mobile; follow `craft-floor.md` bans (no kickers/eyebrows above headings, no Unicode icon glyphs, no nested cards).

## Direction contract

- **THESIS:** Snapshot elevates every shared moment into a full-height vertical stage anchored in a cinema-dark shell, refusing stacked white micro-blogging cards in favor of one focused scroll-snap moment frame paired with a right-edge vertical action rail.
- **OWN-WORLD:** Deep obsidian cinema ground (`#0E1015`), elevated charcoal stage cards (`#161922` / `#1E222E`), crisp luminous white ink (`#F5F7FA`), blue-slate tinted secondary text (`#9EA6BA`), committed vermilion-coral primary action (`#FF5A36`) for Publish/Follow, sky-cyan (`#38BDF8`) for active Following state, subtle per-author atmospheric dark backdrop inside each vertical moment stage (ready for full-bleed photos), `Bricolage Grotesque` display/stage quotes, `Figtree` UI/body, and `JetBrains Mono` for handles, frame counters, and character counts.
- **STORY:** A visitor immediately reads Snapshot as a real consumer social moment stream: the latest moment commands center stage with author and caption anchored at the bottom-left and quick actions stacked along the right edge; they switch between All Posts and Home Feed in the left rail, create or switch profiles, follow/unfollow people, publish new moments, and snap smoothly between frames.
- **FIRST VIEWPORT:** Three-zone Operate shell at 1440×900 collapsing to a full-bleed vertical mobile stream at 390×844: (1) committed 240px left rail with Snapshot brand mark, `All Posts` / `Home Feed` switcher with live counts, and active profile footer; (2) center scroll-snap vertical stage (`~500px` wide × `min(740px, calc(100vh - 56px))` tall on desktop, edge-to-edge on mobile) displaying one complete moment frame with top frame counter & timestamp, editorial caption over a soft bottom scrim, author monogram & handle, and a right-edge stacked SVG action rail (Follow/Unfollow author, Prev/Next snap buttons, Compose shortcut, Refresh on Home Feed); (3) 316px right utility column (slide-over drawer on mobile) housing the always-ready Compose section (`0 / 2200` counter + `#FF5A36` Post button) and Profiles & People section (`Acting as` select, `New profile` form, `People` follow list).
- **FORM:** Challenger `pop-culture-shelf-vertical-video-feed-surface` (ranked competitive in direction hand), `seed:88cc842c18b2193b`.
- **FINISH:** unreviewed and undocumented is unfinished; this build ends with the finish review, the verdict, DESIGN.md, and every shipping raster carrying its provenance
