# TerminalPhone Chat — UI Polish + Threading Hardening

**Date:** 2026-06-22
**Status:** Approved
**Author:** User + Claude
**Scope:** Bring the Android UI to production quality in a "refined terminal" style,
and move all `Mobile.*` (Go/file-I/O) calls off the main thread. No Go core
changes; Kotlin/Compose only.

## Overview

The app works end-to-end (1:1 + group chat through G4) but the UI looks rusty:
raw truncated onions as sender labels, flat undifferentiated monospace lines, a
timestamp on every line, floating reaction glyphs, no per-sender identity, boxy
inputs, no empty/loading states. Separately, most `Mobile.*` calls run
synchronously on the main thread (only `Identity`/`Settings` use
`Dispatchers.IO`), risking jank/ANR on slow Tor/dial.

This redesign keeps the terminal aesthetic (monospace, green-on-black) but makes
it clean and consistent via a small shared design system, and threads all core
calls off-main.

## Hard Rules (inherited / constraints)

1. **Terminal aesthetic preserved:** monospace, black background, green-family
   palette. No Material-style surfaces, elevation, or rounded card chrome.
2. **No Go core changes.** Kotlin/Compose only; reuse the existing `mobile.Mobile`
   API and `Repo` wrapper.
3. **No new heavy dependencies.** Use Compose + kotlinx-coroutines already present.
4. **No behavior change** beyond threading and presentation — same features, same
   data, same navigation.
5. **Voice/image shells (`VoiceRecord`, `ImageAttach`, `ImageViewer`) are out of
   scope** — they will be polished alongside their backends later.

## Goals

- A consistent, polished, unmistakably-terminal UI across all functional screens.
- Per-sender identity (nickname + stable color) replacing raw onions.
- Message grouping (one header/timestamp per consecutive run), reaction chips,
  date separators, status markers, empty + loading states.
- Zero synchronous Go/file-I/O on the UI thread.

## Non-Goals

- No bubble/avatar chat redesign (chose "refined terminal", not "terminal-bubble").
- No voice/image backend or shell polish.
- No new features, settings, or navigation.

## Design System

A shared foundation (new `Components.kt`; tokens extend `Theme.kt`).

### Color tokens (extend `Term`)

Keep: `bg #000000`, `green #33FF66` (primary text), `dim #1F8A4C`
(secondary/meta/labels), `amber #FFB000` (mine/active/unread), `red #FF5555`
(errors/destructive).

Add a **per-sender accent palette** — terminal-friendly hues distinct on black:

```
cyan   #4FD6E0
pink   #FF6FCF
yellow #E8D44D
orange #FF9F4F
lavender #B58CFF
```

Self is always `green`. Every other sender gets a **stable** color:
`onionColor(onion) = ACCENTS[abs(onion.hashCode()) % ACCENTS.size]`.

### Type scale (Monospace)

`header 16sp`, `body 14sp`, `meta 12sp`; line height tuned (~1.35).

### Spacing scale

`Space.xs = 4.dp`, `Space.sm = 8.dp`, `Space.md = 12.dp`, `Space.lg = 16.dp` —
replaces scattered hardcoded paddings.

### Reusable components (`Components.kt`)

- `ScreenHeader(title: String, subtitle: String? = null, actions: @Composable RowScope.() -> Unit = {})`
  — consistent top bar with a `< back` affordance; replaces each screen's ad-hoc
  back row.
- `MessageGroup(senderName: String, senderColor: Color, time: String, bodies: List<@Composable>, ...)`
  — colored sender name + one timestamp at the head, bodies stacked/indented
  beneath, optional status marker and reaction chips.
- `ReactionChip(emoji: String, count: Int, mine: Boolean, onClick: () -> Unit)`
  — bordered `[👍 1]`; border/text amber when `mine`, else dim.
- `DateSeparator(label: String)` — centered `─── today ───` style divider.
- `EmptyState(text: String)` — centered dim message for empty lists/chats.
- Refined `TermField` / `TermButton` (kept): consistent padding, visible focus
  state, a `disabled` mode that dims and ignores taps.

### Pure helpers (unit-testable, no Compose)

- `onionColorIndex(onion: String): Int` — stable index into the accent palette.
- `relativeTime(ts: Long, now: Long): String` — `HH:mm` today, `Jun 21` older,
  `--:--` when `ts <= 0`.
- `dayLabel(ts: Long, now: Long): String` — `today` / `yesterday` / `Jun 21`.
- `groupMessages(list)` — fold a flat message list into per-sender consecutive
  groups, inserting day boundaries.
- `displayName(onion, contacts, selfOnion): String` — nickname if a known
  contact, `you` if self, else short onion (`onion.take(8)+"…"`).

## Screen Designs

### Group Chat (`GroupChat.kt`)

- `ScreenHeader("#<name>", "<N> members", actions = { members; leave })` — title
  green, subtitle dim, `members` action dim, `leave` amber.
- Messages folded via `groupMessages` into `MessageGroup`s: sender name in
  `onionColor` (self `green`, shown as `you`), one timestamp at the head, bodies
  beneath. No per-line timestamps.
- Own messages show a trailing status marker (`✓ delivered` / `·sent` / `✗` /
  `·queued`). Reaction chips render under the last body of a group; long-press a
  body opens the existing emoji picker; tapping a chip toggles via
  `Mobile.reactGroup`.
- `DateSeparator` between days. `EmptyState("no messages yet — say hello")`.
- Sender→name resolution needs the contact list: the screen also loads
  `Repo.contacts()` and passes it to `displayName`.

### 1:1 Chat (`Chat.kt`)

- `ScreenHeader(peerName, peerOnionShort, actions = {})`.
- Same `groupMessages` treatment (`you` vs. peer nickname/color), status markers,
  date separators.
- Existing `voice` / `image` rows kept but restyled to consistent dim form.
- `EmptyState("no messages yet")`.

### Home (`Home.kt`)

- Two `SectionHeader`s: `CONTACTS` and `GROUPS`.
- Contact row: name (accent), last-message preview (dim, one line, truncated),
  relative time (dim, trailing), unread as an amber count badge. Tap → `Chat`.
- Group row: `#name` (accent), last preview, time, unread. Tap → `GroupChat`.
- Header actions `[+ contact]` / `[+ group]`.
- `EmptyState("add a contact to begin")` when both lists are empty.

### Auxiliary screens

`AddContact`, `CreateGroup`, `GroupMembers`, `Identity`, `Settings`, `About`,
`Boot` adopt `ScreenHeader`, the spacing/type scale, and refined
`TermField`/`TermButton`. Each gains:

- a **loading state** (dim `loading…`) while its data is in flight,
- a clear **red inline error** on failure,
- a **disabled action button while a write is in progress** (e.g. `[ sending… ]`,
  `[ adding… ]`, `[ creating… ]`) to prevent double-fire,
- **empty states** where a list can be empty (`CreateGroup`/`GroupMembers`:
  "no contacts to add yet").

## Threading Hardening

- `Repo` read functions become `suspend` and wrap their bodies in
  `withContext(Dispatchers.IO){ … }`. The polling `LaunchedEffect` loops keep
  working unchanged; the Go call now runs off-main.
- Every `Mobile.*` write is wrapped in `scope.launch { val e =
  withContext(Dispatchers.IO){ runCatching { Mobile.x(...) }.exceptionOrNull() };
  /* update state on Main */ }` via `rememberCoroutineScope()` (Main-dispatched,
  so post-`withContext` state writes are safe). Mirrors the existing `Settings.kt`
  pattern.
- `Chat.markRead` moved off-main inside its poll loop.
- Result: no synchronous Go/file-I/O on the UI thread anywhere.

## Components & Boundaries

- `Theme.kt` — tokens only (colors, type, spacing). No screen logic.
- `Components.kt` — reusable stateless composables (`ScreenHeader`,
  `MessageGroup`, `ReactionChip`, `DateSeparator`, `EmptyState`) + pure helpers.
- `Model.kt` (`Repo`) — async data access (`suspend` + IO); the only place that
  touches `Mobile.*` reads.
- Screen files — composition + per-screen state + action `scope.launch` wrappers.

## Testing

- **Unit (JVM, no instrumentation):** pure helpers — `onionColorIndex` stability
  (same onion → same index; spread across palette), `relativeTime`/`dayLabel`
  formatting incl. `ts <= 0`, `groupMessages` folding (consecutive same-sender
  grouping + day boundaries), `displayName` (nickname / self / short-onion). Add a
  `test/` source set if absent (plain `kotlin.test`/JUnit; no Android runtime).
- **Build + manual smoke (emulator):** APK builds; navigate every functional
  screen; send a 1:1 and a group message; add a reaction; create a group; verify
  empty/loading states render; confirm no main-thread stalls (StrictMode
  thread-policy log clean). Capture before/after screenshots.

## Phasing (one plan, built in order)

- **P1 — Design system:** tokens (colors/type/spacing), `Components.kt`
  components, pure helpers + their unit tests.
- **P2 — Threading hardening:** `Repo` → `suspend`+IO; action handlers →
  `scope.launch`+IO across all screens; `markRead` off-main.
- **P3 — Group Chat:** `MessageGroup`, sender identity, reaction chips, date
  separators, header, empty state.
- **P4 — 1:1 Chat:** grouping, identity, status, separators, empty state.
- **P5 — Home:** sectioned list, identity, previews, unread badges, empty state.
- **P6 — Auxiliary screens:** `ScreenHeader` + spacing + loading/error/disabled +
  empty states across Add Contact, Create Group, Group Members, Identity,
  Settings, About, Boot.
- **P7 — Verify:** APK build + manual smoke + StrictMode check + screenshots.

## Limitations (accepted)

1. Voice/image shells remain unpolished until their backends land.
2. No instrumented (Espresso) UI tests — verification is unit tests on helpers +
   manual smoke, consistent with the project's existing practice.
3. Per-sender color is a hash → rare collisions (two senders sharing a hue) are
   acceptable; nickname disambiguates.
