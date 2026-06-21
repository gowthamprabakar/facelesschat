# Group Chat — G2 (Membership Management) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add members to an existing group, remove (kick) members with a silent hard re-key that locks the removed member out of future messages, with last-writer-wins membership convergence and a Members management screen.

**Architecture:** Builds on G1. New wire subtypes `ADD`/`REMOVE`/`KEY`. Membership changes are broadcast (group-key encrypted) and applied last-writer-wins per member. Kick = broadcast REMOVE (old epoch, everyone reads), bump to epoch+1 with a fresh group key, and send the new key (1:1-encrypted) **directly** to each remaining member the remover shares a contact secret with (Option A — organizer/star groups re-key fully; non-fully-connected groups may partition, documented). The kicked member never receives the new key → locked out. All re-keying is automatic/invisible to remaining members.

**Tech Stack:** Go 1.26 core (`group`, `storage`, `mobile`), gomobile `.aar`, Kotlin/Compose terminal UI.

## Global Constraints

- Go module `github.com/terminalphone-chat/core`, go 1.26. Build/test from `core/`.
- gomobile-exported funcs use only `string`/`int`/`bool`/`[]byte`/`error`.
- Wire frame (G1): `GROUP:<group_id>:<epoch>:<subtype>:<base64-payload>`. base64=StdEncoding.
- New subtypes: `ADD`, `REMOVE` (group-key encrypted, current/old epoch); `KEY` (1:1-secret encrypted, carries the new epoch key — like INVITE).
- Removal = hard re-key: epoch+1, fresh 32-byte key, distributed 1:1 to remaining members the remover has a secret with. Removed member gets neither the KEY nor future content.
- Membership: last-writer-wins per member by `ChangeTS` (`>=` so equal-ts re-applies idempotently). Re-add after remove allowed (later ts flips to active).
- Add only existing contacts (you need a 1:1 secret to INVITE them). No history backfill.
- Reuse G1: `group` package (BuildFrame/ParseFrame/DecryptPayload/NewKeyHex/Sub*), `storage` group layer (GroupMeta/GroupMember/SetGroupKey/GroupKey/ReadGroupMeta/WriteGroupMeta), mobile helpers (`queueGroupFrame`, `firstSecret`, `kickGroupDelivery`, `handleGroupFrame`), the retry worker's group drain.
- Android: minSdk 24, monospace terminal palette (bg #000000/green #33FF66/dim #1F8A4C/amber #FFB000/red #FF5555), no nav lib, reuse `Term*`/`Repo`/`Navigator`. Build target `emulator-5556`. gomobile rebind: `ANDROID_NDK_HOME="$ANDROID_HOME/ndk/25.2.9519653" PATH="$PATH:$HOME/go/bin" gomobile bind -target=android/arm64 -androidapi 24 -o ../android/app/libs/tpcore.aar ./mobile/`.
- Branch this work off `feature/group-chat-g1` (G1 is in PR #1, not yet merged).

## Known limitation (Option A, documented)
Re-key reaches only remaining members the remover shares a 1:1 contact secret with. In groups where not everyone is a mutual contact of the remover (e.g., a member added by someone else), unreachable members keep the old key and are partitioned after a kick; they can be re-added to recover. Star/organizer groups (one person added everyone) re-key fully.

## File Structure
- `core/group/group.go` (modify) — `SubAdd`/`SubRemove`/`SubKey` consts; `AddPayload`/`RemovePayload`/`KeyPayload` structs.
- `core/group/group_test.go` (modify) — payload round-trip test.
- `core/storage/group.go` (modify) — `(*GroupMeta).ApplyMember` LWW method.
- `core/storage/group_test.go` (modify) — ApplyMember test.
- `core/mobile/mobile.go` (modify) — `AddToGroup`, `RemoveFromGroup`, `GroupMembers`; ADD/REMOVE/KEY receive cases in `handleGroupFrame`; MSG membership check.
- `core/cmd/tpchat/main.go` — no change (daemon ignores GROUP).
- Android: `ui/Model.kt` (`Member` + `Repo.groupMembers`), `ui/Nav.kt` (`Screen.GroupMembers`), `ui/GroupMembers.kt` (new), `ui/GroupChat.kt` (members action), `MainActivity.kt` (wire).

---

## Task 1: group package — ADD/REMOVE/KEY subtypes + payloads

**Files:**
- Modify: `core/group/group.go`
- Test: `core/group/group_test.go`

**Interfaces:**
- Produces: consts `SubAdd="ADD"`, `SubRemove="REMOVE"`, `SubKey="KEY"`; structs
  - `AddPayload{By, Member string; TS int64}` (json: by,member,ts)
  - `RemovePayload{By, Member string; TS int64}` (json: by,member,ts)
  - `KeyPayload{GroupID string; Epoch int; GroupKey string; Members []string; TS int64}` (json: group_id,epoch,group_key,members,ts)

- [ ] **Step 1: Write the failing test** (append to `core/group/group_test.go`)
```go
func TestG2Payloads(t *testing.T) {
	// ADD/REMOVE travel under the group key; KEY under the 1:1 secret.
	gkey, _ := NewKeyHex()
	addPt, _ := json.Marshal(AddPayload{By: "a.onion", Member: "c.onion", TS: 5})
	f, _ := BuildFrame("g", 1, SubAdd, addPt, gkey)
	pf, err := ParseFrame(splitColon(f[len("GROUP:"):]))
	if err != nil || pf.Subtype != SubAdd {
		t.Fatalf("add parse: %+v err=%v", pf, err)
	}
	pl, _ := DecryptPayload(pf.B64, gkey)
	var ap AddPayload
	if json.Unmarshal(pl, &ap) != nil || ap.Member != "c.onion" || ap.By != "a.onion" {
		t.Fatalf("add payload = %+v", ap)
	}

	secret := "one-to-one"
	kp := KeyPayload{GroupID: "g", Epoch: 2, GroupKey: "newkeyhex", Members: []string{"a.onion", "b.onion"}, TS: 9}
	kpt, _ := json.Marshal(kp)
	kf, _ := BuildFrame("g", 2, SubKey, kpt, secret)
	kpf, _ := ParseFrame(splitColon(kf[len("GROUP:"):]))
	kpl, err := DecryptPayload(kpf.B64, secret)
	if err != nil {
		t.Fatal(err)
	}
	var got KeyPayload
	if json.Unmarshal(kpl, &got) != nil || got.Epoch != 2 || got.GroupKey != "newkeyhex" || len(got.Members) != 2 {
		t.Fatalf("key payload = %+v", got)
	}
}
```

- [ ] **Step 2: Run to verify fail**: `cd core && go test ./group/ -run TestG2Payloads -v` → FAIL (undefined `SubAdd`).

- [ ] **Step 3: Add to `core/group/group.go`**

Extend the subtype const block:
```go
const (
	SubMSG    = "MSG"
	SubInvite = "INVITE"
	SubLeave  = "LEAVE"
	SubAdd    = "ADD"
	SubRemove = "REMOVE"
	SubKey    = "KEY"
)
```
(If the consts are separate `const` lines, add the three new ones in the same style.) Add the structs:
```go
// AddPayload announces a new member (group-key encrypted).
type AddPayload struct {
	By     string `json:"by"`
	Member string `json:"member"`
	TS     int64  `json:"ts"`
}

// RemovePayload announces a removed member (group-key encrypted, old epoch).
type RemovePayload struct {
	By     string `json:"by"`
	Member string `json:"member"`
	TS     int64  `json:"ts"`
}

// KeyPayload distributes a rotated group key to a remaining member
// (1:1-secret encrypted). Members is the post-rekey active set.
type KeyPayload struct {
	GroupID  string   `json:"group_id"`
	Epoch    int      `json:"epoch"`
	GroupKey string   `json:"group_key"`
	Members  []string `json:"members"`
	TS       int64    `json:"ts"`
}
```

- [ ] **Step 4: Run to verify pass**: `cd core && go test ./group/ -v` → PASS

- [ ] **Step 5: Commit**
```bash
git add core/group/group.go core/group/group_test.go
git commit -m "group: ADD/REMOVE/KEY subtypes + payloads"
```

---

## Task 2: storage — GroupMeta.ApplyMember (last-writer-wins)

**Files:**
- Modify: `core/storage/group.go`
- Test: `core/storage/group_test.go`

**Interfaces:**
- Produces: `(m *GroupMeta) ApplyMember(onion, status, addedBy string, ts int64)` — LWW upsert into `m.Members`. If the member exists, update only when `ts >= existing.ChangeTS` (set status, ChangeTS, and addedBy when non-empty). Otherwise append.

- [ ] **Step 1: Write the failing test** (append to `core/storage/group_test.go`)
```go
func TestApplyMemberLWW(t *testing.T) {
	m := &GroupMeta{Members: []GroupMember{{Onion: "a.onion", Status: "active", ChangeTS: 10}}}

	// add a new member
	m.ApplyMember("b.onion", "active", "a.onion", 11)
	if len(m.Members) != 2 {
		t.Fatalf("len = %d", len(m.Members))
	}

	// newer change wins (remove a)
	m.ApplyMember("a.onion", "removed", "b.onion", 20)
	if m.Members[0].Status != "removed" || m.Members[0].ChangeTS != 20 {
		t.Fatalf("a = %+v", m.Members[0])
	}

	// older change is ignored (stale re-add of a at ts=15 < 20)
	m.ApplyMember("a.onion", "active", "x.onion", 15)
	if m.Members[0].Status != "removed" {
		t.Fatalf("stale change applied: %+v", m.Members[0])
	}

	// equal-or-newer re-add flips back
	m.ApplyMember("a.onion", "active", "x.onion", 21)
	if m.Members[0].Status != "active" || m.Members[0].ChangeTS != 21 {
		t.Fatalf("re-add = %+v", m.Members[0])
	}
}
```

- [ ] **Step 2: Run to verify fail**: `cd core && go test ./storage/ -run TestApplyMemberLWW -v` → FAIL (undefined ApplyMember).

- [ ] **Step 3: Add to `core/storage/group.go`**
```go
// ApplyMember upserts a member using last-writer-wins by ts. An existing member
// is updated only when ts >= its current ChangeTS; addedBy is set only when given.
func (m *GroupMeta) ApplyMember(onion, status, addedBy string, ts int64) {
	for i := range m.Members {
		if m.Members[i].Onion == onion {
			if ts >= m.Members[i].ChangeTS {
				m.Members[i].Status = status
				m.Members[i].ChangeTS = ts
				if addedBy != "" {
					m.Members[i].AddedBy = addedBy
				}
			}
			return
		}
	}
	m.Members = append(m.Members, GroupMember{Onion: onion, AddedBy: addedBy, Status: status, ChangeTS: ts})
}
```

- [ ] **Step 4: Run to verify pass**: `cd core && go test ./storage/ -run TestApplyMemberLWW -v` → PASS; then `go test ./storage/` all pass.

- [ ] **Step 5: Commit**
```bash
git add core/storage/group.go core/storage/group_test.go
git commit -m "storage: GroupMeta.ApplyMember last-writer-wins membership"
```

---

## Task 3: mobile — AddToGroup + GroupMembers + ADD receive

**Files:**
- Modify: `core/mobile/mobile.go`

**Interfaces:**
- Consumes: `group.SubAdd/SubInvite`, `group.AddPayload/InvitePayload`, `storage.GroupMeta.ApplyMember`, `store.GroupKey/ReadGroupMeta/WriteGroupMeta/SecretFor`, `svc.OnionAddress`, existing `queueGroupFrame`, `kickGroupDelivery`, `handleGroupFrame`.
- Produces (gomobile-exported):
  - `AddToGroup(groupID, onion string) error`
  - `GroupMembers(groupID string) string` — JSON array `[{onion,status}]`
  - handleGroupFrame `SubAdd` case.

- [ ] **Step 1: Add helpers + functions to `core/mobile/mobile.go`**
```go
// isActiveMember reports whether onion is an active member of meta.
func isActiveMember(meta *storage.GroupMeta, onion string) bool {
	for _, m := range meta.Members {
		if m.Onion == onion && m.Status == "active" {
			return true
		}
	}
	return false
}

// knownMember reports whether onion appears in meta.Members (any status).
func knownMember(meta *storage.GroupMeta, onion string) bool {
	for _, m := range meta.Members {
		if m.Onion == onion {
			return true
		}
	}
	return false
}

// activeOnions returns the onions of all active members.
func activeOnions(meta *storage.GroupMeta) []string {
	out := []string{}
	for _, m := range meta.Members {
		if m.Status == "active" {
			out = append(out, m.Onion)
		}
	}
	return out
}

// AddToGroup adds an existing contact to a group: INVITE them (current key +
// member list, 1:1-encrypted) and broadcast ADD to other members.
func AddToGroup(groupID, onion string) error {
	if store == nil || svc == nil {
		return fmt.Errorf("not started")
	}
	meta, err := store.ReadGroupMeta(groupID)
	if err != nil {
		return fmt.Errorf("unknown group")
	}
	me := svc.OnionAddress()
	if !isActiveMember(meta, me) {
		return fmt.Errorf("you are not a member of this group")
	}
	secret, err := store.SecretFor(onion)
	if err != nil {
		return fmt.Errorf("add the person as a contact first")
	}
	keyHex, err := store.GroupKey(groupID, meta.Epoch)
	if err != nil {
		return err
	}
	now := time.Now().UnixMilli()

	meta.ApplyMember(onion, "active", me, now)
	if err := store.WriteGroupMeta(groupID, meta); err != nil {
		return err
	}

	// INVITE the new member (1:1-encrypted) with the current key + active set.
	inv := group.InvitePayload{GroupID: groupID, Name: meta.Name, Epoch: meta.Epoch,
		GroupKey: keyHex, Members: activeOnions(meta), TS: now}
	if ipt, e := json.Marshal(inv); e == nil {
		if frame, e2 := group.BuildFrame(groupID, meta.Epoch, group.SubInvite, ipt, secret); e2 == nil {
			queueGroupFrame(groupID, "invite-"+onion, onion, frame)
		}
	}
	// Broadcast ADD (group-key encrypted) to the other active members.
	ap := group.AddPayload{By: me, Member: onion, TS: now}
	if apt, e := json.Marshal(ap); e == nil {
		if addFrame, e2 := group.BuildFrame(groupID, meta.Epoch, group.SubAdd, apt, keyHex); e2 == nil {
			for _, m := range meta.Members {
				if m.Status == "active" && m.Onion != me && m.Onion != onion {
					queueGroupFrame(groupID, "add-"+onion+"-"+m.Onion, m.Onion, addFrame)
				}
			}
		}
	}
	go kickGroupDelivery()
	return nil
}

// GroupMembers returns the group's members as JSON [{onion,status}].
func GroupMembers(groupID string) string {
	if store == nil {
		return "[]"
	}
	meta, err := store.ReadGroupMeta(groupID)
	if err != nil {
		return "[]"
	}
	type mem struct {
		Onion  string `json:"onion"`
		Status string `json:"status"`
	}
	out := []mem{}
	for _, m := range meta.Members {
		out = append(out, mem{Onion: m.Onion, Status: m.Status})
	}
	b, _ := json.Marshal(out)
	return string(b)
}
```

- [ ] **Step 2: Add the ADD case to `handleGroupFrame`** (alongside the existing SubInvite/SubMSG/SubLeave cases)
```go
	case group.SubAdd:
		keyHex, err := st.GroupKey(pf.GroupID, pf.Epoch)
		if err != nil {
			return
		}
		plain, err := group.DecryptPayload(pf.B64, keyHex)
		if err != nil {
			return
		}
		var ap group.AddPayload
		if json.Unmarshal(plain, &ap) != nil {
			return
		}
		meta, err := st.ReadGroupMeta(pf.GroupID)
		if err != nil {
			return
		}
		meta.ApplyMember(ap.Member, "active", ap.By, ap.TS)
		st.WriteGroupMeta(pf.GroupID, meta)
```

- [ ] **Step 3: Build + vet**: `cd core && go build ./... && go vet ./...` → clean.

- [ ] **Step 4: Commit**
```bash
git add core/mobile/mobile.go
git commit -m "mobile: AddToGroup + GroupMembers + ADD receive"
```

---

## Task 4: mobile — RemoveFromGroup (re-key) + REMOVE/KEY receive + MSG membership check

**Files:**
- Modify: `core/mobile/mobile.go`

**Interfaces:**
- Consumes: `group.SubRemove/SubKey`, `group.RemovePayload/KeyPayload`, `group.NewKeyHex`, `store.SetGroupKey`, `storage.GroupMeta.ApplyMember`, helpers from Task 3 (`isActiveMember`, `knownMember`, `activeOnions`).
- Produces (gomobile-exported): `RemoveFromGroup(groupID, target string) error`; handleGroupFrame `SubRemove` + `SubKey` cases; membership check added to the existing `SubMSG` case.

- [ ] **Step 1: Add RemoveFromGroup to `core/mobile/mobile.go`**
```go
// RemoveFromGroup kicks a member: broadcast REMOVE (old epoch, everyone reads),
// rotate to a new epoch key, and hand the new key (1:1-encrypted) to each
// remaining member we share a contact secret with. The kicked member never gets
// the new key, so it is locked out of all future messages.
func RemoveFromGroup(groupID, target string) error {
	if store == nil || svc == nil {
		return fmt.Errorf("not started")
	}
	me := svc.OnionAddress()
	if target == me {
		return fmt.Errorf("use leave to remove yourself")
	}
	meta, err := store.ReadGroupMeta(groupID)
	if err != nil {
		return fmt.Errorf("unknown group")
	}
	if !isActiveMember(meta, me) {
		return fmt.Errorf("you are not a member of this group")
	}
	oldEpoch := meta.Epoch
	oldKey, err := store.GroupKey(groupID, oldEpoch)
	if err != nil {
		return err
	}
	now := time.Now().UnixMilli()

	// 1. REMOVE announcement (old epoch) to all active members incl target.
	rp := group.RemovePayload{By: me, Member: target, TS: now}
	if rpt, e := json.Marshal(rp); e == nil {
		if rf, e2 := group.BuildFrame(groupID, oldEpoch, group.SubRemove, rpt, oldKey); e2 == nil {
			for _, m := range meta.Members {
				if m.Status == "active" && m.Onion != me {
					queueGroupFrame(groupID, "rm-"+target+"-"+m.Onion, m.Onion, rf)
				}
			}
		}
	}

	// 2. Apply removal locally + rotate the key.
	meta.ApplyMember(target, "removed", me, now)
	newEpoch := oldEpoch + 1
	newKey, err := group.NewKeyHex()
	if err != nil {
		return err
	}
	if err := store.SetGroupKey(groupID, newEpoch, newKey); err != nil {
		return err
	}
	meta.Epoch = newEpoch
	if err := store.WriteGroupMeta(groupID, meta); err != nil {
		return err
	}

	// 3. Hand the new key (1:1-encrypted) to each remaining member we can reach.
	kp := group.KeyPayload{GroupID: groupID, Epoch: newEpoch, GroupKey: newKey,
		Members: activeOnions(meta), TS: now}
	kpt, _ := json.Marshal(kp)
	for _, m := range meta.Members {
		if m.Status != "active" || m.Onion == me {
			continue
		}
		secret, serr := store.SecretFor(m.Onion)
		if serr != nil {
			log.Printf("group %s: cannot re-key %s (no 1:1 secret) — partitioned until re-added", groupID, m.Onion)
			continue
		}
		if kf, e := group.BuildFrame(groupID, newEpoch, group.SubKey, kpt, secret); e == nil {
			queueGroupFrame(groupID, "key-"+m.Onion+"-"+fmt.Sprint(newEpoch), m.Onion, kf)
		}
	}
	go kickGroupDelivery()
	return nil
}
```

- [ ] **Step 2: Add REMOVE + KEY cases to `handleGroupFrame`**
```go
	case group.SubRemove:
		keyHex, err := st.GroupKey(pf.GroupID, pf.Epoch)
		if err != nil {
			return
		}
		plain, err := group.DecryptPayload(pf.B64, keyHex)
		if err != nil {
			return
		}
		var rp group.RemovePayload
		if json.Unmarshal(plain, &rp) != nil {
			return
		}
		if rp.Member == svc.OnionAddress() {
			os.RemoveAll(st.GroupDir(pf.GroupID)) // I was removed — drop the group
			return
		}
		meta, err := st.ReadGroupMeta(pf.GroupID)
		if err != nil {
			return
		}
		meta.ApplyMember(rp.Member, "removed", rp.By, rp.TS)
		st.WriteGroupMeta(pf.GroupID, meta)

	case group.SubKey:
		// KEY is 1:1-encrypted with our shared secret with the sender.
		secret, err := st.SecretFor(session.Onion)
		if err != nil {
			return
		}
		plain, err := group.DecryptPayload(pf.B64, secret)
		if err != nil {
			return
		}
		var kp group.KeyPayload
		if json.Unmarshal(plain, &kp) != nil {
			return
		}
		meta, err := st.ReadGroupMeta(kp.GroupID)
		if err != nil {
			return
		}
		st.SetGroupKey(kp.GroupID, kp.Epoch, kp.GroupKey)
		if kp.Epoch > meta.Epoch {
			meta.Epoch = kp.Epoch
		}
		// Reconcile membership to the post-rekey set: listed -> active, others -> removed.
		listed := map[string]bool{}
		for _, o := range kp.Members {
			listed[o] = true
			meta.ApplyMember(o, "active", "", kp.TS)
		}
		for i := range meta.Members {
			if !listed[meta.Members[i].Onion] && meta.Members[i].Onion != svc.OnionAddress() {
				meta.ApplyMember(meta.Members[i].Onion, "removed", "", kp.TS)
			}
		}
		st.WriteGroupMeta(kp.GroupID, meta)
```

- [ ] **Step 3: Add a membership check to the existing `SubMSG` case**

In `handleGroupFrame`'s `SubMSG` case, after unmarshalling `MsgPayload` into `m` and before storing, add a guard that drops messages from non-members:
```go
		gmeta, gerr := st.ReadGroupMeta(pf.GroupID)
		if gerr != nil || !knownMember(gmeta, m.Sender) {
			return // ignore messages from non-members
		}
```
(Place this right before the dedup loop / `AppendGroupMessage`.)

- [ ] **Step 4: Build + vet**: `cd core && go build ./... && go vet ./...` → clean; `go test ./...` → all pass.

- [ ] **Step 5: Commit**
```bash
git add core/mobile/mobile.go
git commit -m "mobile: RemoveFromGroup re-key + REMOVE/KEY receive + MSG membership check"
```

---

## Task 5: Rebind the .aar

**Files:** Regenerate `android/app/libs/tpcore.aar` (gitignored).

- [ ] **Step 1: Rebind** (from `core/`)
```bash
ANDROID_NDK_HOME="$ANDROID_HOME/ndk/25.2.9519653" PATH="$PATH:$HOME/go/bin" gomobile bind -target=android/arm64 -androidapi 24 -o ../android/app/libs/tpcore.aar ./mobile/
```
- [ ] **Step 2: Verify exports**
```bash
rm -rf /tmp/aarg2 && mkdir /tmp/aarg2 && (cd /tmp/aarg2 && unzip -oq /Users/prabakarannagarajan/Facelessmen/terminalphone-chat/android/app/libs/tpcore.aar && unzip -oq classes.jar && javap -p $(find . -name 'Mobile.class'|head -1) | grep -iE "addToGroup|removeFromGroup|groupMembers")
```
Expected: all three listed.
- [ ] **Step 3:** No commit (.aar gitignored).

---

## Task 6: UI — Members screen + wiring

**Files:**
- Modify: `app/src/main/java/com/terminalphone/chat/ui/Model.kt`, `ui/Nav.kt`, `ui/GroupChat.kt`, `MainActivity.kt`
- Create: `app/src/main/java/com/terminalphone/chat/ui/GroupMembers.kt`

**Interfaces:**
- Produces: `Member(onion, status)`, `Repo.groupMembers(id): List<Member>`; `Screen.GroupMembers(groupId)`; `GroupMembersScreen(nav, groupId)`; a `members` action in GroupChat.

- [ ] **Step 1: Model.kt** — add:
```kotlin
data class Member(val onion: String, val status: String)

// inside object Repo:
fun groupMembers(id: String): List<Member> {
    val out = ArrayList<Member>()
    runCatching {
        val a = JSONArray(Mobile.groupMembers(id))
        for (i in 0 until a.length()) {
            val o = a.getJSONObject(i)
            out.add(Member(o.optString("onion"), o.optString("status")))
        }
    }
    return out
}
```

- [ ] **Step 2: Nav.kt** — add `data class GroupMembers(val groupId: String) : Screen()`.

- [ ] **Step 3: Create GroupMembers.kt**
```kotlin
package com.terminalphone.chat.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.delay
import mobile.Mobile

@Composable
fun GroupMembersScreen(nav: Navigator, groupId: String) {
    var members by remember { mutableStateOf(listOf<Member>()) }
    var contacts by remember { mutableStateOf(listOf<Contact>()) }
    var err by remember { mutableStateOf("") }
    var confirmKick by remember { mutableStateOf<String?>(null) }

    LaunchedEffect(groupId) {
        while (true) {
            members = Repo.groupMembers(groupId)
            contacts = Repo.contacts()
            delay(2000)
        }
    }
    val activeOnions = members.filter { it.status == "active" }.map { it.onion }.toSet()
    val addable = contacts.filter { it.onion !in activeOnions }

    TermScaffold {
        TermText("< back", modifier = Modifier.clickableBack(nav))
        SectionHeader("members")
        LazyColumn(Modifier.weight(1f)) {
            items(members.filter { it.status == "active" }) { m ->
                Row(Modifier.fillMaxWidth().padding(vertical = 6.dp),
                    horizontalArrangement = Arrangement.SpaceBetween) {
                    TermText(m.onion.take(16) + "…")
                    TermText("kick", color = Term.amber,
                        modifier = Modifier.clickable { confirmKick = m.onion })
                }
            }
            if (addable.isNotEmpty()) {
                item { SectionHeader("add contact") }
                items(addable) { c ->
                    Row(Modifier.fillMaxWidth().padding(vertical = 6.dp),
                        horizontalArrangement = Arrangement.SpaceBetween) {
                        TermText(c.label, color = Term.dim)
                        TermText("add", color = Term.green, modifier = Modifier.clickable {
                            val e = runCatching { Mobile.addToGroup(groupId, c.onion) }.exceptionOrNull()
                            err = e?.message ?: ""
                        })
                    }
                }
            }
        }
        if (err.isNotEmpty()) TermText(err, color = Term.red)
        confirmKick?.let { onion ->
            TermDivider()
            TermText("kick ${onion.take(16)}…? re-keys the group.", color = Term.amber)
            Row {
                TermButton("cancel", { confirmKick = null })
                Spacer(Modifier.width(12.dp))
                TermButton("kick", {
                    val e = runCatching { Mobile.removeFromGroup(groupId, onion) }.exceptionOrNull()
                    err = e?.message ?: ""
                    confirmKick = null
                })
            }
        }
    }
}
```

- [ ] **Step 4: GroupChat.kt** — add a `members` action to the top row. In the header `Row`, add next to `leave`:
```kotlin
            TermText("members", color = Term.dim, modifier = Modifier.clickable { nav.go(Screen.GroupMembers(groupId)) })
```
(Place it before or after `leave`, with a `Spacer(Modifier.width(12.dp))` between.)

- [ ] **Step 5: MainActivity.kt** — add branch:
```kotlin
                is Screen.GroupMembers -> GroupMembersScreen(nav, s.groupId)
```

- [ ] **Step 6: Build + install + verify**
```bash
cd android && JAVA_HOME="$(/usr/libexec/java_home -v 21)" ./gradlew :app:assembleDebug --console=plain
adb -s emulator-5556 install -r app/build/outputs/apk/debug/app-debug.apk
adb -s emulator-5556 shell am start -n com.terminalphone.chat/.MainActivity
```
Open a group → tap `members` → screenshot /tmp/g2-members.png (Read tool): verify active members listed with `kick`, addable contacts with `add`, and the kick-confirm prompt appears on tap. Confirm no crash.

- [ ] **Step 7: Commit**
```bash
git add app/src/main/java/com/terminalphone/chat/ui/Model.kt app/src/main/java/com/terminalphone/chat/ui/Nav.kt app/src/main/java/com/terminalphone/chat/ui/GroupMembers.kt app/src/main/java/com/terminalphone/chat/ui/GroupChat.kt app/src/main/java/com/terminalphone/chat/MainActivity.kt
git commit -m "ui: group members screen (add/kick) + chat members action"
```

---

## Task 7: Two-device add/kick/re-key end-to-end

**Files:** none (verification only)

- [ ] **Step 1:** Install the APK on both 4 KB emulators (`emulator-5556`=A, `emulator-5558`=B), both Ready. A and B are 1:1 contacts.

- [ ] **Step 2: Add.** On A, create a group (solo, or with B). If created solo, open Members → `add` B. Verify B receives INVITE (B's `group/<id>` appears; `#name` on B's Home). Send A→group and confirm B receives — confirms B is keyed in.

- [ ] **Step 3: Kick + re-key.** On A, open Members → `kick` B → confirm. Verify: A's `group/<id>/meta.json` shows B `status:"removed"` and `epoch` incremented by 1; A's `keys_by_epoch` has the new epoch. On B, verify B's group is dropped (REMOVE received → `group/<id>` removed on B) — `adb -s emulator-5558 shell run-as com.terminalphone.chat sh -c 'ls /data/user/0/com.terminalphone.chat/group'` no longer lists the id (or meta shows removed).

- [ ] **Step 4: Lockout.** On A, send a group message. Verify B does NOT receive it (B is not in A's active members → not a send target; and B lacks the new epoch key). Check B's group messages.jsonl (gone or no new entry).

- [ ] **Step 5: Re-add recovers.** On A, Members → `add` B again. Verify B rejoins (new INVITE with the current/new epoch key) and receives a subsequent A→group message. Screenshot A's Members screen and B's Home.

- [ ] **Step 6: Commit the verification note**
```bash
git commit --allow-empty -m "verify: group add/kick/re-key/re-add two-device (G2)"
```

---

## Self-Review Notes
- **Spec coverage (G2 slice):** ADD/REMOVE/KEY wire subtypes→T1; LWW membership→T2; AddToGroup + ADD receive + GroupMembers→T3; RemoveFromGroup hard re-key + REMOVE/KEY receive + self-removed drop + MSG membership check→T4; rebind→T5; Members UI (add/kick)→T6; e2e→T7. (Catch-up sync=G4, reactions=G3 — not here.)
- **Type consistency:** `Sub*` consts and `AddPayload/RemovePayload/KeyPayload` (T1) used in T3/T4; `ApplyMember(onion,status,addedBy,ts)` (T2) used in T3/T4 receive + send; `GroupMembers()` JSON `{onion,status}` matches Kotlin `Member` (T6).
- **Option A limitation surfaced:** RemoveFromGroup logs and skips remaining members without a 1:1 secret (partitioned until re-added) — documented in Global Constraints.
- **Placeholder scan:** none; the GroupChat "members action" and MainActivity branch are concrete one-liners added to existing files.
