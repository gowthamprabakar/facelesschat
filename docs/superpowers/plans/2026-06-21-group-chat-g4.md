# Group Chat G4 — Catch-up Sync Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Best-effort gap-fill of missed group messages, reactions, and membership between members, piggybacked on existing group-frame delivery, with no server and no host.

**Architecture:** When the worker dials a member to deliver a group frame, it also writes a `DIGEST` frame advertising what it has. The receiver computes what the dialer is missing and enqueues those frames (re-encrypted at the current epoch) into the normal group send queue for delivery on its next worker tick. The reverse gap fills on the reverse dial — reconciliation is bidirectional over repeated dials. All reuses the existing transport/queue/storage; the only non-trivial logic (the push plan) lives in a pure, unit-tested function.

**Tech Stack:** Go 1.26 core (`core/group`, `core/storage`, `core/mobile`, `core/queue`), gomobile; AES-256-CBC group/1:1 crypto; line-based `GROUP:<id>:<epoch>:<subtype>:<b64>` wire protocol.

## Global Constraints

- **No server, no host.** Reconciliation is peer-to-peer over the existing 1:1 session; no relay.
- **No accounts.** Identity is the `.onion`.
- **Tor only.** All delivery over Tor v3 onion services.
- **Reuse existing transport/crypto/storage/queue** — do not reinvent delivery; pushes ride the existing group send queue + retry worker.
- **No history backfill.** Never push a frame with `ts < peer's join time` (the peer's active-member `change_ts` in the receiver's member list).
- **Window = 50.** A digest advertises at most the newest 50 message ids per group; pushes are bounded to those.
- **One group per dial** — only the group whose frame triggered the dial.
- **Best-effort.** The digest write runs after the primary frame is delivered and never blocks or fails it; any catch-up error is logged and dropped.
- **Crypto by subtype:** `DIGEST` and `KEY` are encrypted with the recipient's 1:1 shared secret; `MSG` and `REACT` with the group key at the (current) epoch.
- **Only active members** are reconciled or re-keyed; a removed member gets no digest response, no pushes, no key.

---

### Task 1: DIGEST subtype + payload (package `group`)

**Files:**
- Modify: `core/group/group.go` (add const + structs after `ReactPayload`/`KeyPayload`, line ~131)
- Test: `core/group/group_test.go` (add one test)

**Interfaces:**
- Consumes: existing `BuildFrame`, `ParseFrame`, `DecryptPayload` (unchanged signatures).
- Produces:
  - `group.SubDigest = "DIGEST"`
  - `group.DigestReact{ Target, Sender, Emoji string; TS int64 }` (json: `target,sender,emoji,ts`)
  - `group.DigestMember{ Onion, Status, AddedBy string; ChangeTS int64 }` (json: `onion,status,added_by,change_ts`)
  - `group.DigestPayload{ GroupID string; Epoch int; MsgIDs []string; Reactions []DigestReact; Members []DigestMember }` (json: `group_id,epoch,msg_ids,reactions,members`)

- [ ] **Step 1: Write the failing test**

Add to `core/group/group_test.go`:

```go
func TestDigestFrameRoundTrip(t *testing.T) {
	secret := "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"
	in := DigestPayload{
		GroupID: "g1", Epoch: 3,
		MsgIDs:  []string{"m1", "m2"},
		Reactions: []DigestReact{{Target: "m1", Sender: "a.onion", Emoji: "👍", TS: 10}},
		Members:   []DigestMember{{Onion: "a.onion", Status: "active", AddedBy: "b.onion", ChangeTS: 5}},
	}
	pt, _ := json.Marshal(in)
	frame, err := BuildFrame(in.GroupID, in.Epoch, SubDigest, pt, secret)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	// frame = "GROUP:g1:3:DIGEST:<b64>"; parse the fields after "GROUP:".
	fields := strings.SplitN(strings.TrimPrefix(frame, "GROUP:"), ":", 4)
	pf, err := ParseFrame(fields)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if pf.Subtype != SubDigest || pf.GroupID != "g1" || pf.Epoch != 3 {
		t.Fatalf("bad parsed frame: %+v", pf)
	}
	plain, err := DecryptPayload(pf.B64, secret)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	var out DigestPayload
	if err := json.Unmarshal(plain, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(out.MsgIDs) != 2 || out.MsgIDs[1] != "m2" || len(out.Reactions) != 1 ||
		out.Reactions[0].Emoji != "👍" || len(out.Members) != 1 || out.Members[0].Status != "active" {
		t.Fatalf("round-trip mismatch: %+v", out)
	}
}
```

Ensure the test file imports `encoding/json` and `strings` (add if missing).

- [ ] **Step 2: Run test to verify it fails**

Run: `cd core && go test ./group/ -run TestDigestFrameRoundTrip -v`
Expected: FAIL — `undefined: SubDigest` / `undefined: DigestPayload`.

- [ ] **Step 3: Write minimal implementation**

In `core/group/group.go`, add `SubDigest` to the const block:

```go
const (
	SubMSG    = "MSG"
	SubInvite = "INVITE"
	SubLeave  = "LEAVE"
	SubAdd    = "ADD"
	SubRemove = "REMOVE"
	SubKey    = "KEY"
	SubReact  = "REACT"
	SubDigest = "DIGEST"
)
```

After `KeyPayload` (end of file), add:

```go
// DigestReact is one reaction key advertised in a DigestPayload.
type DigestReact struct {
	Target string `json:"target"`
	Sender string `json:"sender"`
	Emoji  string `json:"emoji"`
	TS     int64  `json:"ts"`
}

// DigestMember is one member-list entry advertised in a DigestPayload.
type DigestMember struct {
	Onion    string `json:"onion"`
	Status   string `json:"status"`
	AddedBy  string `json:"added_by"`
	ChangeTS int64  `json:"change_ts"`
}

// DigestPayload is the plaintext of a SubDigest frame (1:1-secret encrypted).
// It advertises what the sender has so the receiver can enqueue what is missing.
type DigestPayload struct {
	GroupID   string         `json:"group_id"`
	Epoch     int            `json:"epoch"`
	MsgIDs    []string       `json:"msg_ids"`
	Reactions []DigestReact  `json:"reactions"`
	Members   []DigestMember `json:"members"`
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `cd core && go test ./group/ -run TestDigestFrameRoundTrip -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add core/group/group.go core/group/group_test.go
git commit -m "group: DIGEST subtype + payload (catch-up sync)"
```

---

### Task 2: Pure push-plan logic + tests (package `mobile`)

This is the only non-trivial logic in G4 — kept pure (no globals, no `svc`) so it is fully unit-testable. The wiring (Task 4) calls it.

**Files:**
- Create: `core/mobile/digest.go`
- Create: `core/mobile/digest_test.go`

**Interfaces:**
- Consumes: `group.DigestPayload`, `group.DigestReact` (Task 1).
- Produces:
  - `type msgRef struct { ID string; TS int64 }`
  - `type pushPlan struct { MsgIDs []string; Reactions []group.DigestReact; SendKey bool }`
  - `func digestPushPlan(myMsgs []msgRef, myReacts []group.DigestReact, peer group.DigestPayload, peerJoinTS int64, myEpoch int, peerActive bool) pushPlan`

Semantics (receiver M processing dialer A's digest `peer`):
- Push every one of M's messages whose id is **not** in `peer.MsgIDs` **and** whose `TS >= peerJoinTS` (no-backfill).
- Push every one of M's reactions for which `peer` has no entry with the same `(target,sender,emoji)` at `ts >= that reaction's ts`, and whose `TS >= peerJoinTS`.
- `SendKey = peerActive && peer.Epoch < myEpoch`.

- [ ] **Step 1: Write the failing test**

Create `core/mobile/digest_test.go`:

```go
package mobile

import (
	"testing"

	"github.com/terminalphone-chat/core/group"
)

func ids(p pushPlan) map[string]bool {
	m := map[string]bool{}
	for _, id := range p.MsgIDs {
		m[id] = true
	}
	return m
}

func TestDigestPushPlan_MissingMessages(t *testing.T) {
	my := []msgRef{{ID: "m1", TS: 100}, {ID: "m2", TS: 200}, {ID: "m3", TS: 300}}
	peer := group.DigestPayload{MsgIDs: []string{"m2"}, Epoch: 1}
	p := digestPushPlan(my, nil, peer, 0, 1, true)
	got := ids(p)
	if !got["m1"] || !got["m3"] || got["m2"] || len(p.MsgIDs) != 2 {
		t.Fatalf("want m1,m3 pushed; got %+v", p.MsgIDs)
	}
}

func TestDigestPushPlan_NoBackfill(t *testing.T) {
	// peer joined at TS 250; m1 (100) and m2 (200) predate the join and must NOT be pushed.
	my := []msgRef{{ID: "m1", TS: 100}, {ID: "m2", TS: 200}, {ID: "m3", TS: 300}}
	peer := group.DigestPayload{MsgIDs: nil, Epoch: 1}
	p := digestPushPlan(my, nil, peer, 250, 1, true)
	got := ids(p)
	if got["m1"] || got["m2"] || !got["m3"] || len(p.MsgIDs) != 1 {
		t.Fatalf("want only m3 pushed (>= join 250); got %+v", p.MsgIDs)
	}
}

func TestDigestPushPlan_EpochGate(t *testing.T) {
	peer := group.DigestPayload{Epoch: 2}
	// peer behind (2 < 3) and active -> send key.
	if !digestPushPlan(nil, nil, peer, 0, 3, true).SendKey {
		t.Fatalf("active+behind peer should get a key")
	}
	// peer behind but removed -> no key.
	if digestPushPlan(nil, nil, peer, 0, 3, false).SendKey {
		t.Fatalf("removed peer must NOT get a key")
	}
	// peer current -> no key.
	if digestPushPlan(nil, nil, group.DigestPayload{Epoch: 3}, 0, 3, true).SendKey {
		t.Fatalf("up-to-date peer should not get a key")
	}
}

func TestDigestPushPlan_MissingReactions(t *testing.T) {
	myReacts := []group.DigestReact{
		{Target: "m1", Sender: "a.onion", Emoji: "👍", TS: 50}, // peer already has this exact one
		{Target: "m1", Sender: "b.onion", Emoji: "❤", TS: 60},  // peer lacks -> push
	}
	peer := group.DigestPayload{
		Reactions: []group.DigestReact{{Target: "m1", Sender: "a.onion", Emoji: "👍", TS: 50}},
		Epoch:     1,
	}
	p := digestPushPlan(nil, myReacts, peer, 0, 1, true)
	if len(p.Reactions) != 1 || p.Reactions[0].Sender != "b.onion" {
		t.Fatalf("want only b.onion ❤ pushed; got %+v", p.Reactions)
	}
}

func TestDigestPushPlan_StaleReactionNotPushed(t *testing.T) {
	// peer has a NEWER toggle (ts 70) than mine (ts 50) for the same key -> do not push mine.
	myReacts := []group.DigestReact{{Target: "m1", Sender: "a.onion", Emoji: "👍", TS: 50}}
	peer := group.DigestPayload{
		Reactions: []group.DigestReact{{Target: "m1", Sender: "a.onion", Emoji: "👍", TS: 70}},
		Epoch:     1,
	}
	if len(digestPushPlan(nil, myReacts, peer, 0, 1, true).Reactions) != 0 {
		t.Fatalf("stale reaction must not be pushed")
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd core && go test ./mobile/ -run TestDigestPushPlan -v`
Expected: FAIL — `undefined: digestPushPlan` / `undefined: pushPlan` / `undefined: msgRef`.

- [ ] **Step 3: Write minimal implementation**

Create `core/mobile/digest.go`:

```go
package mobile

import "github.com/terminalphone-chat/core/group"

// msgRef is a message id with its timestamp (for the no-backfill filter).
type msgRef struct {
	ID string
	TS int64
}

// pushPlan is what the receiver should enqueue back to the dialer after
// processing the dialer's digest.
type pushPlan struct {
	MsgIDs    []string
	Reactions []group.DigestReact
	SendKey   bool
}

// reactKey identifies a reaction independent of its on/off toggle and ts.
type reactKey struct{ target, sender, emoji string }

// digestPushPlan computes what the receiver (epoch myEpoch) should send back to
// the dialer, given the dialer's advertised digest. peerJoinTS is the dialer's
// active-member change_ts in the receiver's member list (no-backfill floor);
// peerActive is whether the dialer is active in the receiver's member list.
func digestPushPlan(myMsgs []msgRef, myReacts []group.DigestReact, peer group.DigestPayload, peerJoinTS int64, myEpoch int, peerActive bool) pushPlan {
	plan := pushPlan{SendKey: peerActive && peer.Epoch < myEpoch}

	have := make(map[string]bool, len(peer.MsgIDs))
	for _, id := range peer.MsgIDs {
		have[id] = true
	}
	for _, m := range myMsgs {
		if !have[m.ID] && m.TS >= peerJoinTS {
			plan.MsgIDs = append(plan.MsgIDs, m.ID)
		}
	}

	// Latest ts the peer holds per reaction key.
	peerReact := make(map[reactKey]int64, len(peer.Reactions))
	for _, r := range peer.Reactions {
		k := reactKey{r.Target, r.Sender, r.Emoji}
		if ts, ok := peerReact[k]; !ok || r.TS > ts {
			peerReact[k] = r.TS
		}
	}
	for _, r := range myReacts {
		if r.TS < peerJoinTS {
			continue
		}
		k := reactKey{r.Target, r.Sender, r.Emoji}
		if ts, ok := peerReact[k]; !ok || r.TS > ts {
			plan.Reactions = append(plan.Reactions, r)
		}
	}
	return plan
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `cd core && go test ./mobile/ -run TestDigestPushPlan -v`
Expected: PASS (all 5 sub-tests).

- [ ] **Step 5: Commit**

```bash
git add core/mobile/digest.go core/mobile/digest_test.go
git commit -m "mobile: pure digest push-plan (missing msgs/reactions + epoch gate)"
```

---

### Task 3: Digest builder (`buildDigestFrame`)

Assembles the receiver-facing digest of one group and wraps it as a 1:1-encrypted `DIGEST` frame for a target member. Used by the worker hook (Task 5) and the immediate kick path (Task 5).

**Files:**
- Modify: `core/mobile/digest.go` (add builder + window const)

**Interfaces:**
- Consumes: globals `store *storage.Store` (already declared in `mobile.go`); `storage.Store.ReadGroupMeta`, `ReadGroupMessages`, `ReadReactions`, `SecretFor`; `group.BuildFrame`.
- Produces:
  - `const digestWindow = 50`
  - `func buildDigestFrame(groupID, targetOnion string) (string, error)` — returns the full `GROUP:...:DIGEST:<b64>` frame string, encrypted with the 1:1 secret for `targetOnion`. Errors if the group is unknown or no secret exists for the target.

- [ ] **Step 1: Add the builder (no new unit test — covered by Task 6 e2e and reviewed; the windowing is trivial slicing)**

Append to `core/mobile/digest.go` — merge `encoding/json` into the file's existing
import block (the `group` import is already there from Task 2; `digest.go` does
**not** import `storage`, since it only calls methods on the `store` global whose
type is declared in `mobile.go`):

```go
// add "encoding/json" to the existing import block; keep "github.com/terminalphone-chat/core/group"

// ponytail: digestWindow=50 is the per-group reconciliation ceiling; raise it or
// loop over shared groups if completeness needs to grow.
const digestWindow = 50

// buildDigestFrame builds a DIGEST frame for targetOnion advertising the newest
// digestWindow messages of groupID, their reactions, and the member list. The
// frame is encrypted with the 1:1 secret shared with targetOnion.
func buildDigestFrame(groupID, targetOnion string) (string, error) {
	meta, err := store.ReadGroupMeta(groupID)
	if err != nil {
		return "", err
	}
	secret, err := store.SecretFor(targetOnion)
	if err != nil {
		return "", err
	}

	msgs, _ := store.ReadGroupMessages(groupID)
	start := 0
	if len(msgs) > digestWindow {
		start = len(msgs) - digestWindow
	}
	window := msgs[start:]
	ids := make([]string, 0, len(window))
	inWindow := make(map[string]bool, len(window))
	for _, m := range window {
		ids = append(ids, m.ID)
		inWindow[m.ID] = true
	}

	reacts, _ := store.ReadReactions(groupID)
	dr := make([]group.DigestReact, 0, len(reacts))
	for _, r := range reacts {
		if inWindow[r.Target] {
			dr = append(dr, group.DigestReact{Target: r.Target, Sender: r.Sender, Emoji: r.Emoji, TS: r.TS})
		}
	}

	dm := make([]group.DigestMember, 0, len(meta.Members))
	for _, m := range meta.Members {
		dm = append(dm, group.DigestMember{Onion: m.Onion, Status: m.Status, AddedBy: m.AddedBy, ChangeTS: m.ChangeTS})
	}

	payload := group.DigestPayload{GroupID: groupID, Epoch: meta.Epoch, MsgIDs: ids, Reactions: dr, Members: dm}
	pt, _ := json.Marshal(payload)
	return group.BuildFrame(groupID, meta.Epoch, group.SubDigest, pt, secret)
}
```

- [ ] **Step 2: Build**

Run: `cd core && go build ./...`
Expected: success.

- [ ] **Step 3: Run the package tests (ensure no regression)**

Run: `cd core && go test ./mobile/ ./group/ ./storage/`
Expected: PASS.

- [ ] **Step 4: Commit**

```bash
git add core/mobile/digest.go
git commit -m "mobile: buildDigestFrame (windowed group digest, 1:1-encrypted)"
```

---

### Task 4: Receive handler — `SubDigest` case in `handleGroupFrame`

Merges the dialer's member list (LWW), computes the push plan, and enqueues the missing frames (KEY first, then messages, then reactions) re-encrypted at the current epoch.

**Files:**
- Modify: `core/mobile/mobile.go` (add a `case group.SubDigest:` in `handleGroupFrame`, after the `SubReact` case, before the closing `}` at line ~1007)

**Interfaces:**
- Consumes: `digestPushPlan`, `msgRef` (Task 2); `buildDigestFrame` not needed here; globals `svc`, `store`; `isActiveMember(meta, onion) bool` (existing); `queueGroupFrame(groupID, msgID, target, frame)` (existing); `kickGroupDelivery()` (existing); `group.BuildFrame`; `storage.GroupMeta.ApplyMember`; `store.GroupKey`, `store.WriteGroupMeta`, `store.ReadGroupMessages`, `store.ReadReactions`, `store.SecretFor`.
- Produces: no new exported symbols.

- [ ] **Step 1: Add the receive case (verified by Task 6 e2e + review; no unit test — needs `svc` global)**

In `core/mobile/mobile.go`, add after the `SubReact` case (after line 1006, before the closing brace of the `switch`):

```go
	case group.SubDigest:
		// DIGEST is 1:1-encrypted with our shared secret with the dialer.
		// We reply by ENQUEUING what the dialer lacks (delivered by the worker),
		// never by writing back on this session. Best-effort.
		dialer := session.Onion
		secret, err := st.SecretFor(dialer)
		if err != nil {
			return
		}
		plain, err := group.DecryptPayload(pf.B64, secret)
		if err != nil {
			return
		}
		var dp group.DigestPayload
		if json.Unmarshal(plain, &dp) != nil {
			return
		}
		meta, err := st.ReadGroupMeta(dp.GroupID)
		if err != nil {
			return
		}
		// LWW-merge the dialer's member list into ours.
		for _, dm := range dp.Members {
			meta.ApplyMember(dm.Onion, dm.Status, dm.AddedBy, dm.ChangeTS)
		}
		if err := st.WriteGroupMeta(dp.GroupID, meta); err != nil {
			return
		}
		// No-backfill floor + active gate for the dialer, from the merged list.
		var joinTS int64
		peerActive := false
		for _, m := range meta.Members {
			if m.Onion == dialer {
				joinTS = m.ChangeTS
				peerActive = m.Status == "active"
				break
			}
		}
		if !peerActive {
			return // never reconcile or re-key a non-active member
		}
		// Build our side of the comparison.
		msgs, _ := st.ReadGroupMessages(dp.GroupID)
		myMsgs := make([]msgRef, 0, len(msgs))
		bodyByID := make(map[string]*storage.GroupMessage, len(msgs))
		for _, m := range msgs {
			myMsgs = append(myMsgs, msgRef{ID: m.ID, TS: m.TS})
			bodyByID[m.ID] = m
		}
		reacts, _ := st.ReadReactions(dp.GroupID)
		myReacts := make([]group.DigestReact, 0, len(reacts))
		for _, r := range reacts {
			myReacts = append(myReacts, group.DigestReact{Target: r.Target, Sender: r.Sender, Emoji: r.Emoji, TS: r.TS})
		}
		plan := digestPushPlan(myMsgs, myReacts, dp, joinTS, meta.Epoch, peerActive)

		keyHex, kerr := st.GroupKey(dp.GroupID, meta.Epoch)
		if kerr != nil {
			return // we have no current key; cannot re-encrypt pushes
		}
		// 1) KEY first, so it arrives before content the dialer cannot yet decrypt.
		if plan.SendKey {
			active := make([]string, 0, len(meta.Members))
			for _, m := range meta.Members {
				if m.Status == "active" {
					active = append(active, m.Onion)
				}
			}
			kp := group.KeyPayload{GroupID: dp.GroupID, Epoch: meta.Epoch, GroupKey: keyHex, Members: active, TS: time.Now().UnixMilli()}
			if pt, e := json.Marshal(kp); e == nil {
				if frame, e2 := group.BuildFrame(dp.GroupID, meta.Epoch, group.SubKey, pt, secret); e2 == nil {
					queueGroupFrame(dp.GroupID, fmt.Sprintf("g4key-%d-%s", meta.Epoch, dialer), dialer, frame)
				}
			}
		}
		// 2) Missing messages, re-encrypted at the current epoch.
		for _, id := range plan.MsgIDs {
			gm := bodyByID[id]
			if gm == nil {
				continue
			}
			mp := group.MsgPayload{Sender: gm.Sender, MsgID: gm.ID, Body: gm.Body, TS: gm.TS}
			if pt, e := json.Marshal(mp); e == nil {
				if frame, e2 := group.BuildFrame(dp.GroupID, meta.Epoch, group.SubMSG, pt, keyHex); e2 == nil {
					queueGroupFrame(dp.GroupID, gm.ID, dialer, frame)
				}
			}
		}
		// 3) Missing reactions, re-encrypted at the current epoch.
		for _, r := range plan.Reactions {
			rp := group.ReactPayload{Sender: r.Sender, TargetMsgID: r.Target, Emoji: r.Emoji, On: true, TS: r.TS}
			if pt, e := json.Marshal(rp); e == nil {
				if frame, e2 := group.BuildFrame(dp.GroupID, meta.Epoch, group.SubReact, pt, keyHex); e2 == nil {
					queueGroupFrame(dp.GroupID, fmt.Sprintf("g4react-%s-%s-%d-%s", r.Target, r.Emoji, r.TS, dialer), dialer, frame)
				}
			}
		}
		go kickGroupDelivery()
```

Note: reactions are re-sent with `On: true` because only `on=true` reactions count in aggregation and the digest only advertises existing reactions; a removed reaction simply isn't present to push. The dialer's own newer toggle (if any) wins by ts at the dialer (the `StaleReactionNotPushed` case ensures we don't clobber it).

- [ ] **Step 2: Build**

Run: `cd core && go build ./...`
Expected: success. (`time` and `fmt` are already imported in `mobile.go`.)

- [ ] **Step 3: Run tests**

Run: `cd core && go test ./mobile/ ./group/ ./storage/`
Expected: PASS (no new unit tests here; existing ones must still pass).

- [ ] **Step 4: Commit**

```bash
git add core/mobile/mobile.go
git commit -m "mobile: handle DIGEST — merge members, enqueue missing msgs/reactions + KEY"
```

---

### Task 5: Piggyback wiring (worker hook + kick path + Init)

Sends a `DIGEST` after every successful group-frame delivery, in both the retry worker and the immediate kick path.

**Files:**
- Modify: `core/queue/worker.go` (package var + send after the group-frame write, ~line 281)
- Modify: `core/mobile/mobile.go` (set the hook in `Init`; send digest in `kickGroupDelivery`, ~line 615)

**Interfaces:**
- Consumes: `buildDigestFrame` (Task 3); `frameBody` (existing, in `queue`); `protocol.NewMessage`, `protocol.TypeGroup`.
- Produces: `queue.BuildDigestFrame func(groupID, targetOnion string) (string, error)` (package var, nil-safe).

- [ ] **Step 1: Add the worker hook + send**

In `core/queue/worker.go`, add a package-level var near the top (after imports):

```go
// BuildDigestFrame, if set, returns a DIGEST frame for (groupID, targetOnion).
// Set by package mobile at Init. Sent best-effort after each group-frame
// delivery to piggyback catch-up sync (G4).
var BuildDigestFrame func(groupID, targetOnion string) (string, error)
```

In `tick()`, change the successful-send block (currently):

```go
			sendErr := session.WriteMessage(protocol.NewMessage(protocol.TypeGroup, frameBody(e.Frame)))
			session.Close()
			if sendErr != nil {
				w.rescheduleGroupSend(gid, e)
				continue
			}
			w.store.RemoveGroupSend(gid, e.MsgID, e.Target)
```

to send the digest on the same session before closing:

```go
			sendErr := session.WriteMessage(protocol.NewMessage(protocol.TypeGroup, frameBody(e.Frame)))
			if sendErr == nil && BuildDigestFrame != nil {
				if df, derr := BuildDigestFrame(gid, e.Target); derr == nil {
					session.WriteMessage(protocol.NewMessage(protocol.TypeGroup, frameBody(df))) // best-effort
				}
			}
			session.Close()
			if sendErr != nil {
				w.rescheduleGroupSend(gid, e)
				continue
			}
			w.store.RemoveGroupSend(gid, e.MsgID, e.Target)
```

- [ ] **Step 2: Add the kick-path send + set the hook in Init**

In `core/mobile/mobile.go`, in `kickGroupDelivery`, change the successful-send block (currently):

```go
			if session.WriteMessage(protocol.NewMessage(protocol.TypeGroup, payload)) == nil {
				store.RemoveGroupSend(gid, e.MsgID, e.Target)
			}
			session.Close()
```

to:

```go
			if session.WriteMessage(protocol.NewMessage(protocol.TypeGroup, payload)) == nil {
				if df, derr := buildDigestFrame(gid, e.Target); derr == nil {
					const prefix = "GROUP:"
					db := df
					if len(db) > len(prefix) && db[:len(prefix)] == prefix {
						db = db[len(prefix):]
					}
					session.WriteMessage(protocol.NewMessage(protocol.TypeGroup, db)) // best-effort
				}
				store.RemoveGroupSend(gid, e.MsgID, e.Target)
			}
			session.Close()
```

In `Init` (where `transport.OnGroup = handleGroupFrame` is set — search for `OnGroup`), add right after it:

```go
	queue.BuildDigestFrame = buildDigestFrame
```

Ensure `core/mobile/mobile.go` imports `github.com/terminalphone-chat/core/queue` (it constructs the worker, so it already does — verify).

- [ ] **Step 3: Build**

Run: `cd core && go build ./...`
Expected: success.

- [ ] **Step 4: Run the full Go suite**

Run: `cd core && go test ./...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add core/queue/worker.go core/mobile/mobile.go
git commit -m "queue+mobile: piggyback DIGEST after each group-frame delivery"
```

---

### Task 6: Rebind the aar + 3-device manual e2e

No UI changes (catch-up is under-the-hood), so only the Go-backed `.aar` needs rebinding for the manual test.

**Files:**
- No source changes (verification only). Rebind produces `android/app/libs/tpcore.aar` + `tpcore-sources.jar`.

- [ ] **Step 1: Rebind the gomobile aar**

Run the project's existing aar build (the same command used in G1–G3; check `core/` or repo scripts for the `gomobile bind` invocation, e.g. a `Makefile`/`build-aar.sh`). Expected: `android/app/libs/tpcore.aar` updated, no errors.

- [ ] **Step 2: Build the debug APK**

Run: `cd android && ./gradlew assembleDebug`
Expected: BUILD SUCCESSFUL; `android/app/build/outputs/apk/debug/app-debug.apk` produced.

- [ ] **Step 3: 3-device catch-up e2e (messages + reactions)**

On three 4 KB emulators (A, B, C), all three in one group, all mutual 1:1 contacts:
1. Take C offline (`adb -s <C> shell svc data disable` / kill the app process).
2. On A, send 3 group messages and one reaction. C misses them (B receives).
3. Bring C online (relaunch).
4. On B, send one new group message (this dials C and piggybacks B's DIGEST).
5. **Verify:** within the worker window, C's `group/<id>/messages.jsonl` contains the 3 previously-missed messages **and** the new one; C's `reactions.jsonl` contains the reaction. C's group chat renders them.

Evidence: `adb -s <C> shell run-as com.terminalphone.chat cat /data/user/0/com.terminalphone.chat/group/<id>/messages.jsonl` (and `reactions.jsonl`).

- [ ] **Step 4: 3-device re-key catch-up e2e (epoch top-up)**

1. With all three active, take C offline.
2. On A, remove B from the group (hard re-key → epoch+1; A and the remaining active members get the new key). Then send a group message at the new epoch.
3. Bring C online; on A, send another group message (dials C, piggybacks DIGEST; A sees C is behind epoch and active → enqueues a KEY then the missed message).
4. **Verify:** C's `meta.json` epoch advances to the new epoch, C holds the new key, and C decrypts/renders the new-epoch message. Confirm a **removed** member (B) that comes back online is **not** re-keyed (B's epoch stays behind; B cannot read new-epoch messages).

- [ ] **Step 5: Record results + commit the rebound aar**

```bash
git add android/app/libs/tpcore.aar android/app/libs/tpcore-sources.jar
git commit -m "build: rebind aar with G4 catch-up sync"
```

Write the e2e evidence (message/reaction/epoch observations) into the task report.

---

## Self-Review

**1. Spec coverage:**
- Piggyback trigger → Task 5 (worker + kick). ✓
- DIGEST subtype/payload (1:1-encrypted) → Task 1. ✓
- Window=50 → Task 3 (`digestWindow`). ✓
- Symmetric/bidirectional reconciliation → Tasks 4+5 (each side advertises on its dials; receiver enqueues). ✓
- No-backfill (`ts >= join`) → Task 2 (`peerJoinTS` filter) + Task 4 (joinTS from merged member list). ✓
- Epoch/re-key top-up for active-only → Task 2 (`SendKey` gate) + Task 4 (KEY enqueued first, removed members gated out). ✓
- Membership LWW merge → Task 4 (`ApplyMember`). ✓
- Reactions reconcile → Task 2 (reaction diff) + Task 4 (re-send REACT). ✓
- Idempotent/dedup → reuses existing `handleGroupFrame` dedup (msg id), reaction LWW, member LWW. ✓
- Best-effort, never fail primary → Task 5 (digest sent after primary, errors ignored). ✓
- One group per dial → Tasks 4/5 operate only on the triggering group. ✓
- 100-member cap (inherited) → unchanged; no task weakens it. ✓

**2. Placeholder scan:** No TBD/TODO. The only conditional instruction is the `storage` import note in Task 3, resolved by the build step. ✓

**3. Type consistency:** `DigestPayload`/`DigestReact`/`DigestMember` (Task 1) used identically in Tasks 2–4. `pushPlan`/`msgRef`/`digestPushPlan` (Task 2) used as defined in Task 4. `buildDigestFrame` signature (Task 3) matches the `queue.BuildDigestFrame` var type and the kick-path call (Task 5). `queueGroupFrame(groupID, msgID, target, frame)` argument order matches existing usage. ✓

---

## Execution Handoff

**Plan complete and saved to `docs/superpowers/plans/2026-06-21-group-chat-g4.md`. Two execution options:**

**1. Subagent-Driven (recommended)** — fresh subagent per task, review between tasks, fast iteration.

**2. Inline Execution** — execute tasks in this session using executing-plans, batch execution with checkpoints.

**Which approach?**
