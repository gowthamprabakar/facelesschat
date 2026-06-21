# TerminalPhone Chat — Group Chat G4: Catch-up Sync (Anti-Entropy)

**Date:** 2026-06-21
**Status:** Approved
**Author:** User + Claude
**Scope:** Best-effort gap-fill of missed group messages, reactions, and membership
between members, with no server and no host. Builds on G1–G3 (group core,
membership/re-key, reactions) and the existing 1:1 Tor transport.

## Overview

The sender alone fans out group frames (G1). A member offline past the sender's
store-and-forward retry window misses those frames permanently. G4 adds
**piggyback anti-entropy**: whenever a member already dials another member to
deliver a group frame, the two reconcile recent group state over the same 1:1
session. Gaps fill whenever anyone in the group sends. Fully under-the-hood —
no UI, no scheduler, no new connections.

## Hard Rules (inherited)

1. **No server. No host.** No member is privileged; no relay node. Reconciliation
   is peer-to-peer over the existing 1:1 session.
2. **No accounts.** Identity is the `.onion`.
3. **Tor only.** All delivery over Tor v3 onion services.
4. **Reuse the existing transport/crypto/storage/queue** — do not reinvent delivery.
5. **No history backfill.** A member must never receive messages sent before they
   joined, even via gap-fill from a third party.

## Goals

- A member who missed recent group frames (text + reactions) catches them up the
  next time any member dials them for a normal group send.
- Membership state (`active`/`removed` per member) converges via last-writer-wins.
- A member who missed a re-key (epoch bump) but is still active receives the
  current key, so they can decrypt new messages again.
- A removed member is never resynced and never re-keyed (stays locked out).

## Non-Goals (v1)

- No reconciliation beyond the last ~50 messages per group (older gaps stay missed).
- No reconciliation of groups other than the one that triggered the dial.
- No standalone/periodic sync — strictly piggybacked on an existing group send.
- No new UI.

## Architecture

```
Trigger: the retry worker dials member M to deliver a queued group frame for
group G. After that frame is delivered on the open session, run catch-up(G, M).

catch-up over the open 1:1 session (symmetric anti-entropy):
  A -> M : GROUP:<id>:<epoch>:DIGEST:<1:1-secret-enc{digest of G}>
  M, on DIGEST:
    1. LWW-merge A's member list into M's (ApplyMember per entry)
    2. push to A every MSG/REACT M has that A's digest omits,
       filtered to frame_ts >= A's join time (no-backfill)
    3. reply with M's own DIGEST
    4. if A.epoch < M.epoch AND A is active in M's merged list:
         send A a fresh KEY (1:1-enc) for M's current epoch
  A, on M's DIGEST: same four steps toward M.

Best-effort: catch-up runs after primary delivery and never blocks or fails it.
Any error is logged and dropped.
```

No host: each side reconciles directly with the peer it already connected to.
Idempotent: pushes re-enter `handleGroupFrame` and are deduped (messages by
`(group_id,msg_id)`, reactions by reaction LWW, membership by member LWW).

## Wire Protocol

One new `GROUP` subtype, `DIGEST`. Frame:

```
GROUP:<group_id>:<epoch>:DIGEST:<base64 payload>
```

`DIGEST` payload is encrypted with the recipient's **1:1 shared secret** (like
`INVITE`/`KEY`), so it works even when one side is behind on epoch. `epoch` in
the frame header is the sender's current epoch (the receiver compares it to its
own to decide whether to resend a `KEY`).

DigestPayload (plaintext before 1:1 encryption):

```
{
  group_id:  string,
  epoch:     int,                       // sender's current epoch
  msg_ids:   [string],                  // newest <=50 group msg_ids the sender has
  reactions: [{target, sender, emoji, ts}],  // for those messages only
  members:   [{onion, status, added_by, change_ts}]   // sender's full member list
}
```

Pushed catch-up frames are **ordinary group frames** — `MSG` and `REACT`,
group-key-encrypted at their original epoch — replayed verbatim/reconstructed so
the receiver decrypts with the matching epoch key it already holds. The re-key
top-up reuses the existing `KEY` subtype (1:1-encrypted).

| Subtype | Encrypted with | Contents | New in G4 |
|---|---|---|---|
| `DIGEST` | 1:1 secret | have-list + reaction keys + member list | yes |
| `MSG` | group key (epoch) | replayed missed message | reused |
| `REACT` | group key (epoch) | replayed missed reaction | reused |
| `KEY` | 1:1 secret | current epoch key (top-up if peer behind) | reused |

## No-Backfill Enforcement

When A pushes to M, A includes only frames with `frame_ts >= M.change_ts`, where
`M.change_ts` is M's active-member add time in A's own member list. A message
sent before M joined is therefore never pushed to M. The digest's `msg_ids` from
M tell A exactly which in-window messages M already has; A pushes the windowed
remainder that also passes the join-time filter.

Accepted edge case: a remove-then-readd loses the messages from the in-between
interval (the latest `change_ts` is the readd time). Documented limitation.

## Epoch / Re-key Reconciliation

If M missed a `REMOVE` that bumped the epoch, M lacks the new key and cannot
decrypt new messages. On receiving M's DIGEST, A compares `M.epoch` (from M's
digest) to A's current epoch:

- `M.epoch < A.epoch` **and** M is `active` in A's post-merge member list →
  A sends M a fresh `KEY` (1:1-encrypted) for A's current epoch. M installs it
  via the existing `SetGroupKey`-last-write path.
- M `removed` in A's list → A sends nothing. M stays cryptographically locked out.

Symmetric: whichever side is ahead supplies the key. Only active members are
ever re-keyed.

## Membership Convergence

Each digest carries the sender's full member list (`onion, status, added_by,
change_ts`). The receiver merges each entry with the existing `ApplyMember`
last-writer-wins-by-`change_ts` logic. No new `ADD`/`REMOVE` frames are
generated by catch-up — only state is merged. Concurrent conflicting edits
resolve by `change_ts`, consistent with G2.

## Bounds (cost ceiling per exchange)

- Digest: newest **≤50** `msg_ids` per group + their reactions + the member list.
- Pushes: **≤50** messages, their reactions, **≤1** `KEY`, one member-list merge.
- **One group per dial** — only the group whose frame triggered the dial.
- Marked with a `ponytail:` comment naming the 50-cap and single-group scope as
  the known ceilings; upgrade path = raise the cap / loop over shared groups.

## Failure Isolation

Catch-up runs after the primary frame is delivered and ACK'd. It never blocks,
delays, or fails the primary delivery. Any catch-up error (encode, send, decode,
storage) is logged and dropped; the next dial retries naturally.

## Storage

No new files. Reuses:
- `ReadGroupMessages`, `ReadReactions`, `ReadGroupMeta` / member list,
- `ApplyMember` (member LWW), `SetGroupKey`/`GroupKey` (epoch key map),
- `handleGroupFrame` dedup, `AppendGroupMessage`, `AppendReaction`.

New read helper only: a windowed digest builder ("newest ≤50 `msg_ids` + their
reaction keys + member list"), placed in `core/storage/group.go` or
`core/mobile/mobile.go` as fits.

## Code Surface (gomobile-internal; no new exported API)

- `core/group/group.go` — `SubDigest = "DIGEST"`; `DigestPayload` struct;
  build/parse via the existing `BuildFrame`/`ParseFrame` with the 1:1-secret
  encryption variant used by `INVITE`/`KEY`.
- `core/mobile/mobile.go` — `buildDigest(groupID) DigestPayload`; a `SubDigest`
  case in `handleGroupFrame` that: (1) LWW-merges members, (2) pushes missing
  `MSG`/`REACT` filtered by peer join-time, (3) replies with own digest,
  (4) resends `KEY` if peer is behind epoch and active.
- `core/queue/worker.go` — after a group frame delivers on the open session,
  invoke the catch-up exchange for that `(group, member)` (best-effort).
- No UI changes.

## Testing

**Go unit:**
- Digest builder windowing: returns newest ≤50 ids; reaction keys scoped to those msgs.
- No-backfill filter: a frame with `ts < peer.change_ts` is excluded from pushes.
- Epoch-resend gate: peer active + behind → `KEY` sent; peer removed → no `KEY`.
- Member LWW via digest: a newer `change_ts` flips status; older is ignored.

**Go integration:** extend the loopback `HandleMessages` test — a peer sends a
`DIGEST`; verify the handler pushes back exactly the frames the peer omitted and
replies with its own digest.

**Manual (3-device 4 KB AVD):** A & B online, C offline. A sends 3 messages and a
reaction (C misses them). C comes online; B sends a group message (dials C) →
C catches up the 3 missed messages + the reaction. Then kick a member while C is
offline (epoch bump): an active member that was offline gets re-keyed on next
dial and reads new messages; the removed member gets no `KEY` and cannot.

## Limitations (accepted)

1. **Window-bounded:** only the last ~50 messages reconcile; older gaps persist.
2. **Single-group per dial:** other shared groups wait for their own sends.
3. **Piggyback-only:** a totally silent group never reconciles (no sends → no dials).
4. **Remove-then-readd** loses the in-between interval for the readded member.
5. **16 KB-page Tor caveat** unchanged (4 KB devices today).

## Relationship to Prior Phases

- **G1** core fan-out + store-and-forward retry (the delivery G4 supplements).
- **G2** membership + hard re-key/epochs (the `KEY` top-up and member LWW reused).
- **G3** reactions (reaction LWW reused for reconciliation).
- **G4** this spec — best-effort completeness beyond the sender's retry window.
