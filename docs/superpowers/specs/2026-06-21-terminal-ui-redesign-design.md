# TerminalPhone Chat — Terminal UI Redesign (Android)

**Date:** 2026-06-21
**Status:** Approved
**Author:** User + Claude
**Scope:** Android Compose frontend only. Go core unchanged except small additive APIs noted below.

## Overview

Reskin the Android app to look like a terminal (black background, green monospace,
bitchat-style sections) while behaving like a normal tap-driven chat app. A
command line is available for power users but is never required. Text messaging is
fully functional today; voice and image screens are built as real UI but are not
wired to a transmit backend until Phases 4/5.

Reference aesthetic: bitchat (permissionlesstech/bitchat) — terminal look only;
features are our own.

## Goals

- Every screen reads as a terminal: black/green/monospace, UPPERCASE section labels.
- Normal chat UX: tap a conversation to open it, tap to send; no commands needed.
- Optional command line on Home for power users (`/add`, `/msg`, `/id`, `/list`).
- Cover the full feature surface that actually works, plus UI shells for media.

## Non-Goals

- No new runtime dependencies for navigation (small sealed-state nav instead).
- No voice/image transmit backend in this effort (Phase 4/5 — tracked below).
- No QR scan-to-add (QR is display-only; peer types/pastes the onion).
- No theme switching — terminal-green is the only theme.

## Interaction Model

Hybrid, tap-first. Tap to navigate (conversation list → chat) and to send.
A command line on Home accepts the same actions for power users. Commands are a
convenience, not the primary path.

## Design System

One `ui/Theme.kt` overriding Compose `MaterialTheme` with a dark colorScheme and
custom tokens. No font dependency required (`FontFamily.Monospace`); bundling
JetBrains Mono is a later nicety.

| Token | Value | Use |
|-------|-------|-----|
| `bg` | `#000000` | screen background |
| `green` | `#33FF66` | primary text, prompts |
| `dim` | `#1F8A4C` | labels, secondary text, section headers |
| `amber` | `#FFB000` | pending / queued status |
| `red` | `#FF5555` | failed / error |

- Title rendered lowercase: `terminalphone*`.
- Section headers UPPERCASE in `dim` (e.g. `CONVERSATIONS`, `FEATURES`).
- All text monospace. No elevation/shadows; flat, divider lines drawn with `─`.

## Navigation

Single `MainActivity`. A sealed `Screen` type held in Compose state with a simple
back stack list (`List<Screen>`); the system back button pops it. Screens:

`Boot → Home` ; from Home: `Chat(onion)`, `AddContact`, `Identity`, `About`,
`Settings`. From `Chat`: `VoiceRecord`, `ImageAttach`, `ImageViewer(msgId)`.

The UI polls the `Mobile` API every 2s for status, onion, contacts, and (when a
chat is open) that conversation's messages — the existing mechanism.

## Screens

### 1. Boot
Restyle of the current loading screen as a boot log. Lines append as Tor
progresses; ends with the onion and `ready`, then auto-advances to Home.
```
terminalphone*
secure chat over tor

[ok] identity loaded
[..] starting tor
[ok] bootstrapped 100%
[ok] onion published

> 4basw2lj…tydm4yd.onion
  ready
```
Data: `Mobile.status()`, `Mobile.myOnion()`. Bootstrap % parsed from status text.

### 2. Home / Conversations
Header shows your onion (truncated) + status. List of conversations with
last-message preview and unread count; tap to open. `[+ contact]` opens Add
Contact. Optional command line at the bottom. `[≡]` opens a menu → Identity,
About, Settings.
```
terminalphone*                    [≡]
4basw2lj…onion · ready

CONVERSATIONS
> alice                       2m
  ← hey, you there?          ·2
> ob7idivg…onion             1h
  → delivered ✓
──────────────────────────────────
[+ contact]                > _
```
Data: `Mobile.contacts()` (JSON; now includes nickname + last msg + unread),
per-conversation preview from `Mobile.messages(onion)`. Commands parsed locally:
`/add <onion> <secret>`, `/msg <onion|nick>`, `/id`, `/list`.

### 3. Chat
Terminal log. Outgoing `→`, incoming `←`, timestamp `[HH:MM]`, status marker on
outgoing (`·queued` amber, `·sent`, `delivered ✓`, `failed ✗` red). Input bar with
voice (`🎤`) and attach (`📎`) actions plus the text field and send.
```
< alice            ob7idivg…onion
──────────────────────────────────
 [12:30] → hello              ✓
 [12:31] ← hi there
 [12:32] → how are you     ·sent
──────────────────────────────────
🎤 📎 > message…          [send]
```
Data: `Mobile.messages(onion)` (poll), `Mobile.send(onion, text)`. Status from
the stored message `status` field.

### 4. Add Contact
Restyle of the current dialog as a full terminal screen. Onion + shared-secret
entry, with the keyboard-aware behavior already proven.
```
ADD CONTACT
onion  > ______________________________
secret > ______________________________
[cancel]                          [add]
```
Data: `Mobile.addContact(onion, secret)`.

### 5. Identity / QR
Your onion large + copyable, plus a QR encoding the onion for the peer to scan
visually (they still type it — scan-to-add is deferred). QR generated locally
(small pure-Kotlin QR encoder or a tiny lib — decide at plan time; no network).
```
YOUR IDENTITY
┌──────────────┐
│  ██▄▄ ██ ▄█  │   (QR of onion)
│  ▀█ ████▀ █  │
└──────────────┘
4basw2lj…tydm4yd.onion
[copy]
```
Data: `Mobile.myOnion()`.

### 6. About / Info
bitchat-style static screen. `FEATURES` and `PRIVACY` sections describing only
true capabilities.
```
terminalphone*
secure chat over tor

FEATURES
🔒 end-to-end encryption   AES-256-CBC + PBKDF2
🧅 tor onion routing        no IP, no servers
✉  store & forward          offline messages auto-retry
🔔 notifications            heads-up on receive

PRIVACY
👁 no tracking              no servers, accounts, or data
🧅 identity = .onion        no phone number, no email
```
Data: none (static).

### 7. Settings
```
SETTINGS
> rotate identity       (new onion; destroys old)
> clear conversation
> about
theme: terminal-green (fixed)
```
Data: `Mobile.rotateIdentity()`, `Mobile.clearConversation(onion)` (new, below).

### Media sub-pages (UI shells — Option A)

These screens are fully built; the **send** action shows a "coming in Phase N"
banner and does not transmit. Recording/preview may work locally.

**8. Voice Record** — record with timer + simple level meter, preview, cancel/send.
```
VOICE NOTE
  ● recording   0:04
  ▁▃▅▇▅▃▁▃▅
[cancel]                          [send]
banner: voice notes — Phase 4
```

**9. Voice Playback** — inline in the chat log: play button, duration, progress.
(Rendered as a chat row; no separate screen.)

**10. Image Attach** — open system picker / capture → preview → send.
```
IMAGE
[ pick from gallery ]  [ camera ]
┌──────────────┐
│   preview    │
└──────────────┘
[cancel]                          [send]
banner: images — Phase 5
```

**11. Image Viewer** — tap a chat thumbnail → fullscreen (zoom, save). Shell until
images transmit.

## Small Go-core additions (additive, non-breaking)

Required even for the text-only happy path + Settings:

- `Mobile.SetNickname(onion, name string) error` — stores into the existing
  `ConversationMeta.DisplayName`.
- `Mobile.Contacts()` JSON extended to include `nickname`, `lastBody`, `lastTs`,
  `lastDir`, `unread` so Home renders without N extra calls. (Unread = incoming
  messages newer than a per-conversation "last read" timestamp; store last-read in
  meta.)
- `Mobile.RotateIdentity() error` — regenerate onion identity (stop Tor, clear
  identity dir, restart). Confirm-gated in UI.
- `Mobile.ClearConversation(onion) error` — delete a conversation's messages/queue.

These are thin wrappers over existing storage/tor functions; no protocol changes.

## Error / edge handling

- Tor not ready: screens show status; send is disabled until `ready`.
- Send to unknown contact: blocked (must add first) — surfaced as a terminal error
  line.
- Oversized text (>4 KB): rejected at send with a red error line (already enforced
  in core).
- Offline peer: message shows `·queued (peer offline)`; auto-updates to
  `delivered` when the retry worker succeeds (poll reflects it).
- Media send (Phase 4/5 not done): "coming soon" banner; no transmit attempt.

## Testing

- Go core additions: unit tests for nickname/clear/rotate where logic is
  non-trivial (e.g. unread counting, clear removes files); reuse the existing
  storage test patterns.
- UI: manual verification on the 4 KB emulator (the harness we used to prove
  two-device messaging) — boot → add contact → send → receive notification →
  reply, now on the terminal UI. No Compose UI test framework added.

## Deferred / parallel work (tracked)

- [ ] **16 KB-aligned Tor build** (`-Wl,-z,max-page-size=16384`) so the app runs on
  Android 15+/16 (16 KB-page) devices. Today: 4 KB devices only.
- [ ] **Voice backend (Phase 4)** — record → Opus → encrypt → `VOICE_NOTE` →
  playback. Wires the voice shells.
- [ ] **Images backend (Phase 5)** — pick → WebP → encrypt → `IMAGE` → view. Wires
  the image shells.
- [ ] **QR scan-to-add** — camera + QR decode to import a contact (currently
  display-only).
