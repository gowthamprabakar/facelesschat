# TerminalPhone Chat — Group Chat (Decentralized, Serverless)

**Date:** 2026-06-21
**Status:** Approved
**Author:** User + Claude
**Scope:** Group messaging over Tor with no server and no host. Builds on the existing 1:1 Go core (crypto, transport, storage, queue) and the terminal Android UI.

## Overview

Add WhatsApp-style group chat to a serverless, P2P, Tor-onion app. A group is fully
decentralized and flat: **every member is equal (all admins)** — anyone can add a
contact, remove anyone, post, react, or leave. There is no host and no relay.
A group is identified by a `group_id`, has a name, a shared **group key**, and a
**member list** replicated on every member's device. Messages are encrypted with the
group key and **fanned out by the sender** to each member's `.onion` using the
existing 1:1 send + store-and-forward path.

## Hard Rules (inherited)

1. **No server. No host.** No member is privileged; no relay node.
2. **No accounts.** Identity is the `.onion`.
3. **Tor only.** All delivery over Tor v3 onion services.
4. **Reuse the existing 1:1 transport/crypto/storage/queue** — do not reinvent delivery.

## Goals

- Create a group, name it, add existing contacts.
- Send/receive group text; every member sees every message.
- Any member can add (a contact), remove (anyone), or leave.
- **Removal is a hard re-key:** the removed member is cryptographically locked out of
  future messages.
- React to messages (emoji), aggregated per message.
- Soft cap **100 members**.

## Non-Goals (v1)

- No history backfill for new members (they see messages from join onward).
- No group voice/images (text + reactions first; group media follows 1:1 media, Phases 4/5).
- No strong membership consensus (eventual, last-writer-wins per member).
- No QR/stranger adds — you may only add existing 1:1 contacts.

## Architecture

```
Group = { group_id, name, key_epoch, group_key, members[], my_onion }

send(group, text):
  frame = GROUP:<id>:<epoch>:MSG:<enc_groupkey{sender,msg_id,ts,body}>
  for each active member m != me:
     deliver(frame -> m.onion)   # reuse 1:1 dial + store-and-forward + retry

receive(frame):
  dedup by (group_id, msg_id); decrypt with epoch key; store; render
  (no re-fan-out — the sender already reached everyone)
```

No host: the sender reaches everyone directly. Offline members are covered by the
sender's store-and-forward retry. (See Limitations for the completeness trade-off and
the G4 catch-up-sync enhancement.)

## Wire Protocol

New top-level type `GROUP` (already reserved in `protocol.go`). Frame:

```
GROUP:<group_id>:<epoch>:<subtype>:<base64-payload>
```

`group_id` = 16 random bytes hex. `epoch` = integer key generation. Subtypes:

| Subtype | Payload encrypted with | Contents |
|---|---|---|
| `MSG` | group key (epoch) | `{sender_onion, msg_id, ts, body}` |
| `REACT` | group key (epoch) | `{sender_onion, target_msg_id, emoji, ts, on}` (`on`=add/remove) |
| `ADD` | group key (epoch) | `{by_onion, member_onion, ts}` |
| `REMOVE` | group key (epoch) | `{by_onion, member_onion, ts}` |
| `LEAVE` | group key (epoch) | `{sender_onion, ts}` |
| `INVITE` | **1:1 secret** (per recipient) | `{group_id, name, epoch, group_key, members[], ts}` |
| `KEY` | **1:1 secret** (per recipient) | `{group_id, new_epoch, group_key, members[], ts}` |

`INVITE` and `KEY` carry the group key, so they are sent over the encrypted 1:1
channel to each recipient individually (not group-key-encrypted). All others are
group-key-encrypted and fanned out to members.

## Crypto & Key Management

- **Group key:** 32 random bytes. Content frames encrypted via the existing
  `crypto.Encrypt(plaintext, groupKeyHex)` (OpenSSL-compatible AES-256-CBC, PBKDF2).
- **Distribution:** `INVITE`/`KEY` payloads are encrypted with the recipient's existing
  1:1 shared secret (`crypto.Encrypt(payload, peerSecret)`), so only an existing contact
  can be added.
- **Epochs:** every content frame is tagged with the epoch it was encrypted under.
  Members keep a map `epoch -> key` so messages sent around a rotation still decrypt.
  A new member starts at the current epoch only (no older keys → no backfill).
- **Removal (hard re-key):** the remover generates a new key (`epoch+1`), sends a `KEY`
  frame (1:1-encrypted) to every remaining member, and broadcasts `REMOVE`. The removed
  member never receives the new key — future content frames are undecryptable to them.

## Membership & Conflict Resolution

- Member entry: `{onion, added_by, status: active|removed, change_ts}`.
- `ADD`/`REMOVE`/`LEAVE` are applied locally; **last-writer-wins per member by
  `change_ts`**. Re-add after remove is allowed (later `ts` flips active) — consistent
  with "everyone is admin."
- No global consensus: concurrent conflicting edits resolve by `ts` and may briefly
  diverge until frames propagate. Documented limitation.

## Delivery

- Outgoing group frame → one delivery entry per active member (except self) in a
  **group send queue** (`group/<id>/queue.jsonl`, entries `{msg_id, target_onion,
  attempts, next_try}`). The existing retry worker drains it (dial onion → send frame;
  offline → backoff retry).
- Receive: dedup by `(group_id, msg_id)`; decrypt with the epoch key; append to the
  group log; ACK.
- No relaying by receivers (sender fans out to all).

## Reactions

- `REACT` frame references `target_msg_id` + `emoji` + `on` (toggle). UI aggregates
  counts per message and shows who reacted (by sender label). Re-sending with `on=false`
  removes your reaction. Fixed small emoji set in the picker.

## Storage

- `group/<group_id>/meta.json`: `{name, created_at, epoch, keys_by_epoch (encrypted with
  device key), members[], last_read_count}`.
- `group/<group_id>/messages.jsonl`: append-only; each entry has `sender_onion`,
  `msg_id`, `type` (text/react/system), `body`, `ts`, `status`.
- `group/<group_id>/queue.jsonl`: per-member delivery entries.
- Reuse flock + fsync JSONL helpers.

## Go Core Additions (gomobile-exported)

- `CreateGroup(name string, memberOnionsJSON string) string` → returns `group_id`.
  Generates id + epoch-0 key, sets members, sends `INVITE` to each.
- `SendGroup(groupID, text string) error` — fan-out MSG.
- `GroupMessages(groupID string) string` — JSON log (incl. sender + reactions).
- `Groups() string` — JSON list of group summaries (id, name, last msg, unread).
- `AddToGroup(groupID, onion string) error` — INVITE + broadcast ADD.
- `RemoveFromGroup(groupID, onion string) error` — re-key + KEY to remaining + broadcast REMOVE.
- `LeaveGroup(groupID string) error` — broadcast LEAVE, drop local group.
- `ReactGroup(groupID, targetMsgID, emoji string, on bool) error`.
- Internal: group frame parsing in `transport.HandleMessages` (a `GROUP` case),
  group storage layer, group send queue integrated into the retry worker.

## UI (terminal style)

- **Home:** groups listed alongside 1:1, marked `#name`, with unread + last-message preview.
- **Create group:** name field + multi-select from existing contacts.
- **Group chat:** terminal log with a per-line **sender label** (`<nick|onion8>`),
  status markers on your own sends, reactions shown under each message, input bar +
  react action.
- **Members screen:** list members (active), `add` (pick contacts), `remove` (kick, with
  confirm), `leave` (confirm). Shows your own membership.

## Limitations (accepted)

1. **Best-effort delivery (no relay):** the sender alone reaches each member (store-and-
   forward retry). A member offline past the retry window misses that message until G4
   catch-up sync exists. Most visible in large groups.
2. **Large-group send latency:** sending fans out one Tor circuit per member; a 100-member
   send propagates over seconds-to-minutes, not instantly.
3. **No strong membership consensus:** LWW-per-member; brief divergence possible under
   concurrent conflicting edits.
4. **No history backfill; no group media in v1.**
5. **16 KB-page Tor caveat** unchanged (4 KB devices today).

## Phasing (one spec, built in order)

- **G1 — Core:** group data model + storage; group key (epoch 0); `CreateGroup`,
  `INVITE`, `SendGroup`, receive/dedup, `GroupMessages`/`Groups`; group send queue in the
  retry worker; Create-group + Group-chat UI; `LeaveGroup`.
- **G2 — Management:** `AddToGroup` (to an existing group), `RemoveFromGroup` (hard re-key
  + epochs), membership conflict resolution (LWW), Members UI.
- **G3 — Reactions:** `REACT` frame, aggregation, reactions UI.
- **G4 — Catch-up sync (recommended for large groups):** when any two members connect,
  exchange recently-missed group messages (anti-entropy), improving delivery completeness
  beyond the sender's retry window.

## Testing

- Go: unit tests for group storage (member LWW, epoch key map, dedup), key rotation
  (removed member can't decrypt new epoch; remaining can), INVITE/KEY round-trip via the
  1:1 crypto. Reuse existing storage/crypto test patterns.
- Integration: extend the loopback `HandleMessages` test for a `GROUP:MSG` frame.
- Manual: 3-device group on emulators (create → add → send → all receive → kick → re-key →
  removed device can't read new messages → reactions) on the 4 KB AVD harness.
