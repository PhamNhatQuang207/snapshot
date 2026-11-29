---
name: "Snapshot"
description: "Cinema-dark vertical scroll-snap moment stream with left feed navigation and right utility rail."
world: "pop-culture-shelf-vertical-video-feed-surface"
colors:
  accent: "#ff5a36"
  accent-hover: "#ff7152"
  sky: "#38bdf8"
  sky-soft: "rgba(56, 189, 248, 0.16)"
  ground: "#0e1015"
  surface: "#161922"
  surface-elevated: "#1e222e"
  ink: "#f5f7fa"
  ink-muted: "#9ea6ba"
  ink-inverse: "#ffffff"
  hairline: "#272c3b"
  amber: "#f59e0b"
  danger: "#fca5a5"
  danger-soft: "rgba(239, 68, 68, 0.16)"
  ok: "#6ee7b7"
  ok-soft: "rgba(16, 185, 129, 0.16)"
typography:
  display:
    fontFamily: "'Bricolage Grotesque', system-ui, sans-serif"
    fontSize: "clamp(1.42rem, 2.2vw, 1.92rem)"
    fontWeight: 600
    lineHeight: 1.34
    letterSpacing: "-0.015em"
  headline:
    fontFamily: "'Bricolage Grotesque', system-ui, sans-serif"
    fontSize: "1.3rem"
    fontWeight: 800
    lineHeight: 1.2
    letterSpacing: "-0.02em"
  title:
    fontFamily: "'Bricolage Grotesque', system-ui, sans-serif"
    fontSize: "1.02rem"
    fontWeight: 700
    lineHeight: 1.2
    letterSpacing: "-0.02em"
  body:
    fontFamily: "'Figtree', system-ui, -apple-system, sans-serif"
    fontSize: "1.06rem"
    fontWeight: 400
    lineHeight: 1.65
    letterSpacing: "0em"
  label:
    fontFamily: "'JetBrains Mono', ui-monospace, monospace"
    fontSize: "0.78rem"
    fontWeight: 400
    lineHeight: 1.5
    letterSpacing: "0em"
    fontFeature: "tnum"
rounded:
  xs: "8px"
  sm: "9px"
  md: "10px"
  lg: "14px"
  stage-mobile: "18px"
  stage: "22px"
  pill: "999px"
  full: "50%"
spacing:
  xs: "6px"
  sm: "10px"
  md: "16px"
  lg: "20px"
  xl: "24px"
  2xl: "28px"
components:
  button-primary:
    backgroundColor: "{colors.accent}"
    textColor: "{colors.ink-inverse}"
    rounded: "{rounded.md}"
    padding: "9px 16px"
  button-primary-hover:
    backgroundColor: "{colors.accent-hover}"
  button-secondary:
    backgroundColor: "{colors.surface-elevated}"
    textColor: "{colors.ink}"
    rounded: "{rounded.md}"
    padding: "9px 16px"
  button-following:
    backgroundColor: "{colors.sky-soft}"
    textColor: "{colors.sky}"
    rounded: "{rounded.md}"
    padding: "9px 16px"
  rail-btn:
    backgroundColor: "{colors.surface-elevated}"
    textColor: "{colors.ink}"
    rounded: "{rounded.full}"
    width: "44px"
    height: "44px"
  rail-btn-accent:
    backgroundColor: "{colors.accent}"
    textColor: "{colors.ink-inverse}"
  rail-btn-following:
    backgroundColor: "{colors.sky-soft}"
    textColor: "{colors.sky}"
  nav-tab:
    backgroundColor: "transparent"
    textColor: "{colors.ink-muted}"
    rounded: "{rounded.md}"
    padding: "11px 12px"
  nav-tab-active:
    backgroundColor: "{colors.surface-elevated}"
    textColor: "{colors.ink}"
  input-field:
    backgroundColor: "{colors.ground}"
    textColor: "{colors.ink}"
    rounded: "{rounded.md}"
    padding: "10px 12px"
  following-chip:
    backgroundColor: "{colors.sky-soft}"
    textColor: "{colors.sky}"
    rounded: "{rounded.pill}"
    padding: "2px 8px"
  stage-card:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.ink}"
    rounded: "{rounded.stage}"
    width: "490px"
---

# Design System: Snapshot

## Overview

**Creative North Star: "The Nocturne Film Strip"**

Snapshot treats every shared update as a self-contained vertical frame inside a calm, cinema-dark darkroom. Rather than stacking bright micro-blogging cards in a scrolling feed, the interface anchors one tall scroll-snap stage in the center of a three-zone Operate shell—pairing immediate publishing and profile controls with uninterrupted, frame-by-frame reading.

The visual language balances editorial warmth against nocturnal restraint. Deep obsidian and charcoal surfaces keep the viewport quiet so typography, subtle per-author radial lighting, and future full-bleed photographs carry the emotional weight. Color is reserved as a crisp signal: vermilion-coral marks creation and new connections, while cool sky-cyan confirms active following relationships and keyboard focus.

**Key Characteristics:**
- Cinema-dark tonal layering built on `#0e1015` obsidian ground, `#161922` darkroom slate, and `#1e222e` elevated charcoal separated by `1px` `#272c3b` hairlines.
- Full-height mandatory vertical scroll-snap stage (`min(490px, 100%)` wide, up to `740px` tall on desktop) paired with a circular SVG action rail and bottom darkroom scrim.
- Expressive three-family typography pairing `Bricolage Grotesque` for stage headlines and short captions, `Figtree` for body prose and controls, and `JetBrains Mono` with tabular figures for handles, frame indices, and counters.
- 100% consumer-facing moment-sharing vocabulary, custom 1.75px-stroke inline SVGs, deterministic six-tone author monograms and backdrops, and full `prefers-reduced-motion` support.

## Colors

Snapshot uses a dark-mode cinema palette where low-chroma blue-charcoal neutrals absorb visual noise so a single vermilion-coral action accent and a cool sky-cyan state signal read cleanly across every surface.

### Primary
- **Vermilion Coral** (`accent`, `#ff5a36`): Reserved exclusively for primary publishing and follow actions (`Post` submit, `Follow` action buttons, `Choose profile` / `Share a moment` empty-state CTAs, the brand mark badge, text selection, and form carets).
- **Coral Flare** (`accent-hover`, `#ff7152`): Hover state for active Vermilion Coral primary buttons and the accent stage-rail follow button.

### Secondary
- **Sky Cyan** (`sky`, `#38bdf8`) & **Sky Mist Tint** (`sky-soft`, `rgba(56, 189, 248, 0.16)`): Signals established connection and keyboard focus—used for `Following` / `Unfollow` badges and buttons, global `:focus-visible` outlines (`2px`), and input/select focus borders.

### Neutral
- **Obsidian Cinema Ground** (`ground`, `#0e1015`): Root viewport canvas, left navigation rail backdrop, and recessed background of textareas, inputs, and selects.
- **Darkroom Slate** (`surface`, `#161922`): Primary container surface for the vertical stage card, composer zone, and right utility panel.
- **Elevated Charcoal** (`surface-elevated`, `#1e222e`): Interactive resting surface for active navigation tabs, circular stage-rail controls, secondary buttons, guest avatar fallback, empty-state icon badges, and mobile drawer triggers.
- **Luminous Frost White** (`ink`, `#f5f7fa`): High-contrast primary copy, post captions, author display names, active frame dot, and active navigation labels.
- **Pure White** (`ink-inverse`, `#ffffff`): Foreground ink inside Vermilion Coral surfaces (primary buttons, brand mark, text selection).
- **Blue-Slate Mist** (`ink-muted`, `#9ea6ba`): Secondary metadata including timestamps, `@handles`, field labels, inactive navigation tabs, character counters, and placeholders.
- **Dusk Hairline** (`hairline`, `#272c3b`): `1px` structural borders dividing the three shell zones, framing stage cards, outlining buttons and inputs, and styling thin scrollbars.

### Semantic
- **Amber Caution** (`amber`, `#f59e0b`): Warns inside the monospace caption counter once a draft reaches `1900` of `2200` characters.
- **Coral Rose Alert** (`danger`, `#fca5a5`) on **Crimson Veil** (`danger-soft`, `rgba(239, 68, 68, 0.16)`): Error status banners inside the composer and profile sections.
- **Mint Signal** (`ok`, `#6ee7b7`) on **Emerald Veil** (`ok-soft`, `rgba(16, 185, 129, 0.16)`): Confirmation status banners after publishing a moment.

*Note on generative author identity (`frontend/src/avatar.ts`):* Author monograms cycle deterministically across six darkroom-tuned translucent tones (coral `#FF8A70`, sky `#7DD3FC`, amber `#FCD34D`, emerald `#6EE7B7`, violet `#C4B5FD`, pink `#F9A8D4`), and stage cards pair them with six radial-gradient darkroom backdrops fading into `#101218`–`#0F1117`. (`--accent-soft` is declared in CSS `:root` as `rgba(255, 90, 54, 0.16)` for future tinted coral states.)

### Named Rules
**The Two-Signal Accent Rule.** Vermilion Coral (`#ff5a36`) means "create or connect now" (`Post`, `Follow`), while Sky Cyan (`#38bdf8`) means "connected or focused" (`Following`, focus rings). Never swap these meanings or dilute them across decorative chrome.

## Typography

**Display Font:** `'Bricolage Grotesque'` (fallback `system-ui, sans-serif`; weights `600`, `700`, `800`)
**Body Font:** `'Figtree'` (fallback `system-ui, -apple-system, sans-serif`; weights `400`, `500`, `600`, `700`)
**Label/Mono Font:** `'JetBrains Mono'` (fallback `ui-monospace, monospace`; weights `400`, `500`)

**Character:** Expressive geometric display warmth paired with a clean neo-grotesque reading voice and crisp tabular telemetry, giving short thoughts editorial gravity while keeping long captions effortless to scan.

### Hierarchy
- **Display** (`600`, `clamp(1.42rem, 2.2vw, 1.92rem)`, `1.34` line-height, `-0.015em` tracking): Editorial stage treatment (`.post-caption-lead`) applied automatically when a post caption is `160` characters or fewer, anchored near the bottom scrim.
- **Headline** (`800` / `700`, `1.3rem`–`1.35rem`, `1.2` line-height, `-0.02em` tracking): `Snapshot` brand mark wordmark (`1.3rem` desktop, `0.96rem` mobile) and stage empty-state headings (`1.35rem`).
- **Title** (`700`, `1.02rem`, `1.2` line-height, `-0.02em` tracking): Utility section headings (`New moment`, `Profile`, `People`, and `1.05rem` mobile drawer header).
- **Body** (`400`–`600`, `0.92rem`–`1.06rem`, `1.5`–`1.65` line-height): Longer captions (`1.06rem`, `1.65` line-height, capped at `65ch` width) and interactive form/button/tab copy (`0.88rem`–`0.94rem`).
- **Label** (`400`–`500`, `0.74rem`–`0.8rem`, `1.5` line-height, `tabular-nums`): Monospace metadata via `.mono` for frame counters (`01 / 08`), relative timestamps, navigation counts, `@handles`, and the `0 / 2200` character counter.

### Named Rules
**The Editorial Length Pivot Rule.** Captions of `160` characters or fewer scale up into `Bricolage Grotesque` display lead type (`1.42rem`–`1.92rem`), while longer updates automatically settle into `1.06rem` `Figtree` prose bounded to `65ch` so long-form writing never overflows the stage.

**The Tabular Telemetry Rule.** Every numeric counter, timestamp, and `@handle` uses `JetBrains Mono` with `font-variant-numeric: tabular-nums` so frame indices and character counts never jitter as values update.

## Layout

Desktop viewports (`> 960px`) lock into a full-viewport (`100dvh`, `max-width: 1480px`) three-zone Operate grid (`240px minmax(0, 1fr) 320px`) separating navigation, the vertical moment stream, and the always-ready composer and people rail. *(Note: the shipped build resolves the right column at `320px` and the stage card at `min(490px, 100%)` vs. the initial `316px`/`~500px` brief.)*

- **Left Rail (`240px`):** Fixed-width navigation column (`padding: 24px 18px`) housing the brand header, `All Posts` / `Home Feed` tab switcher with live counts, and the active profile footer pill separated by a top hairline.
- **Center Scroll-Snap Stage (`minmax(0, 1fr)`):** Full-height vertical stream (`overflow-y: auto; scroll-snap-type: y mandatory; scroll-behavior: smooth`) with hidden scrollbars. Each slide (`padding: 24px 28px`) centers a `.stage-frame-group` (`height: min(740px, 100%)`, `gap: 16px`) holding the `min(490px, 100%)` stage card alongside the bottom-aligned `44px` action rail.
- **Right Utility Column (`320px`):** Split vertically into the top `composer-card` (`padding: 20px`) and scrollable `utility-panel` housing `Profile` creation/switching and the `People` follow list (`padding: 20px` per section, divided by a `1px` hairline).
- **Mobile Collapse (`<= 960px`):** Collapses into a single-column `rail / stage / composer` stack (`100dvh`). The top rail compacts to `8px 12px` horizontal row with a pill drawer trigger; the stage card fills `100%` width (`padding: 10px 12px` slide gutter) while the circular action rail (`38px` buttons) docks inside the bottom-right corner (`right: 12px; bottom: 36px`, with `60px`–`64px` right padding clearance); the composer compacts to a single inline `42px` input + submit row; and the utility panel becomes a `min(340px, 90vw)` fixed slide-over drawer (`200ms ease-out`) behind a `rgba(0, 0, 0, 0.62)` backdrop.

### Named Rules
**The Viewport-Locked Stage Rule.** The outer shell stays locked to `100dvh` (`overflow: hidden`) so vertical scrolling always snaps frame-by-frame inside the center stage rather than dragging the navigation or composer off-screen.

## Elevation & Depth

Snapshot relies primarily on flat tonal layering (`#0e1015` ground -> `#161922` surface -> `#1e222e` elevated charcoal) bounded by `1px` `#272c3b` hairlines, reserving cast shadow strictly for the hero moment stage.

### Shadow Vocabulary
- **Stage Elevation** (`box-shadow: 0 24px 60px rgba(0, 0, 0, 0.55)`): Applied exclusively to `.stage-card` to lift the active vertical frame above the obsidian darkroom ground.
- **Stage Bottom Scrim** (`background: linear-gradient(to top, rgba(10, 12, 18, 0.94) 0%, rgba(10, 12, 18, 0.62) 60%, rgba(10, 12, 18, 0) 100%)`): Anchors author identity and frame pagination dots cleanly over radial backdrops and future full-bleed photos.
- **Film-Grain Atmosphere** (`opacity: 0.035` SVG `fractalNoise` overlay on `.stage-card::before`): Adds tactile darkroom depth without distracting from caption legibility.

### Named Rules
**The Stage-Only Shadow Rule.** Utility panels, navigation rails, inputs, and buttons stay flat with `1px` `#272c3b` hairlines; only the vertical `.stage-card` casts an ambient drop shadow (`0 24px 60px rgba(0, 0, 0, 0.55)`).

## Shapes

Every element shares a disciplined, softly machined radius scale—from `8px`–`10px` functional controls up to `22px` cinema frames and full circles/pills for avatars, circular rail actions, and status chips.

- **Containers & Frames:** Desktop `.stage-card` uses `22px` corners (`18px` on `<= 960px` mobile); empty-state icon badges use `14px`.
- **Interactive Controls & Fields:** Primary/secondary/following buttons, nav tabs, textareas, inputs, selects, and desktop brand mark use `10px` (`8px` for compact `.btn-sm`, mobile brand mark, and drawer close button); inline status banners use `9px`.
- **Circular & Pill Elements:** Action rail buttons, avatars, and stage pagination dots use `50%`; frame index badges, `Following` chips, mobile profile drawer triggers, and scrollbar thumbs use `999px` full-pill rounding.

### Named Rules
**The Concentric Radius Hierarchy Rule.** Functional controls and inputs stay crisp at `8px`–`10px` (`9px` for status banners), reserving sweeping `18px`–`22px` rounding strictly for the focal `.stage-card` and `50%` / `999px` strictly for avatars, circular rail actions, and status pills.

## Components

Every interactive component uses darkroom surfaces, `1px` hairline framing, and `130ms`–`140ms` transitions (disabled automatically under `prefers-reduced-motion: reduce`). All icons are custom inline `1.75px`-stroke SVGs.

### Buttons
- **Shape:** Gently curved rectangular controls (`10px` radius; `8px` on `.btn-sm`).
- **Primary (`.btn-primary`):** Vermilion Coral (`#ff5a36`) fill, pure white (`#ffffff`) `600`-weight text, transparent `1px` border, `9px 16px` padding (`6px 11px` compact).
- **Hover / Focus:** Transitions `background-color` (`140ms ease`) to Coral Flare (`#ff7152`); keyboard `:focus-visible` renders a `2px solid #38bdf8` outline with `2px` offset. Disabled state drops opacity to `0.5`.
- **Secondary (`.btn-secondary`) & Following (`.btn-following`):** Secondary uses Elevated Charcoal (`#1e222e`), `1px solid #272c3b` border (shifts to `#9ea6ba` on hover), and `#f5f7fa` ink. Following uses Sky Mist (`rgba(56, 189, 248, 0.16)`), `1px solid rgba(56, 189, 248, 0.4)`, and `#38bdf8` text.

### Stage Action Rail Buttons (`.rail-btn`)
- **Style:** Circular (`50%`) `44px × 44px` buttons (`38px × 38px` translucent `rgba(22, 25, 34, 0.84)` on `<= 960px` mobile) stacked with `10px` vertical gaps beside the stage card.
- **Variants & States:** Default uses `#1e222e` with `1px solid #272c3b`, lifting `-1px` (`130ms ease`) with `#9ea6ba` border on hover; Follow CTA variant (`.rail-btn-accent`) uses `#ff5a36` -> `#ff7152`; Active Following variant (`.rail-btn-following`) uses `rgba(56, 189, 248, 0.16)` with `rgba(56, 189, 248, 0.45)` border and `#38bdf8` icon; disabled previous/next controls drop to `0.35` opacity.

### Chips (`.following-chip`, `.frame-index`)
- **Style:** Full-pill (`999px`) metadata capsules. `.following-chip` uses `rgba(56, 189, 248, 0.16)` fill and `#38bdf8` `600`-weight `0.72rem` label (`2px 8px` padding). `.frame-index` uses `rgba(14, 16, 21, 0.65)` fill, `1px solid rgba(255, 255, 255, 0.14)` border, and `0.78rem` monospace `#f5f7fa` text (`4px 10px` padding).

### Cards / Containers (`.stage-card`)
- **Corner Style:** `22px` radius on desktop (`18px` on mobile).
- **Background:** `#161922` base layered with a deterministic per-author radial backdrop and `0.035`-opacity fractal film-grain overlay, capped at the bottom by `--scrim`.
- **Shadow Strategy:** Sole carrier of `--shadow-stage` (`0 24px 60px rgba(0, 0, 0, 0.55)`).
- **Border:** `1px solid #272c3b`.
- **Internal Padding:** `18px 22px 10px` top bar, `16px 28px 8px` body (`padding-bottom: 18px` when lead-sized), `24px 22px 22px` bottom scrim.

### Inputs / Fields (`textarea`, `input`, `select`)
- **Style:** Recessed `#0e1015` ground fill, `1px solid #272c3b` border, `10px` radius, `10px 12px` padding, `0.92rem` `#f5f7fa` text, `#9ea6ba` placeholders, and `#ff5a36` caret. Textareas have `min-height: 84px` (`42px` fixed single-row on mobile).
- **Focus:** `140ms ease` border-color shift to `#38bdf8` (`outline: none` on the field focus rule).
- **Labels & Validation:** Field labels sit `6px` above controls (`0.82rem`, `600`, `#9ea6ba`); draft limit warning switches counter to `#f59e0b` at `>= 1900` chars; status banners use `9px` radius (`--danger-soft`/`--danger` or `--ok-soft`/`--ok`).

### Navigation (`.nav-rail`, `.nav-tab`)
- **Style & States:** Full-width `11px 12px` tab buttons (`10px` radius, `0.94rem`, `600` weight, `#9ea6ba` text) with `18px` inline SVG icon and right-aligned `.mono` count (`0.76rem`). Hover surfaces `#161922` with `#f5f7fa` text; `.nav-tab-active` locks onto `#1e222e` with a `1px solid #272c3b` border. On `<= 960px`, tabs collapse inline into `6px 9px` pills (`0.78rem`) without icons or counts.

## Do's and Don'ts

### Do:
- **Do** preserve the three-zone darkroom shell (`#0e1015` ground, `#161922` surfaces, `#272c3b` hairlines) and frame-by-frame vertical `scroll-snap-type: y mandatory` stage.
- **Do** restrict Vermilion Coral (`#ff5a36`) to primary creation/follow triggers and the brand mark, and use Sky Cyan (`#38bdf8`) for Following state and focus indicators.
- **Do** use custom `1.75px`-stroke inline SVGs for every icon and keep all UI copy 100% consumer-facing.
- **Do** honor `prefers-reduced-motion: reduce` by disabling smooth scroll-behavior and CSS transitions on interactive controls and drawers.

### Don't:
- **Don't** replace the single-frame scroll-snap stage with stacked white cards, nested card-in-card borders, or multi-column masonry grids.
- **Don't** add eyebrow/kicker labels above section headings (`Snapshot`, `New moment`, `Profile`, `People`) or use Unicode emoji/glyphs in place of inline SVGs.
- **Don't** drop shadow onto utility panels, tabs, inputs, or buttons—reserve `box-shadow` strictly for `.stage-card`.
- **Don't** fabricate engagement metrics (like counts, view totals, or follower claims) or expose backend/infrastructure terminology anywhere in UI copy.
