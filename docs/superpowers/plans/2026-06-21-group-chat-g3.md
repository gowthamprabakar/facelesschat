# Group Chat — G3 (Reactions) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Emoji reactions on group messages — react/unreact (toggle), broadcast to the group, aggregated per message and shown under each line in the terminal group chat.

**Architecture:** Builds on G1/G2. A new `REACT` group subtype carries `{sender, target_msg_id, emoji, on, ts}`, group-key encrypted, fanned out like a normal group message (no re-fan-out by receivers). Reactions are stored in a separate per-group `reactions.jsonl` (not the message log). Aggregation is last-writer-wins per `(sender, target, emoji)` by ts: `on=true` counts. The UI shows `emoji ×N` under each message, highlighted when the local user reacted.

**Tech Stack:** Go 1.26 core (`group`, `storage`, `mobile`), gomobile `.aar`, Kotlin/Compose terminal UI.

## Global Constraints

- Go module `github.com/terminalphone-chat/core`, go 1.26. Build/test from `core/`.
- gomobile-exported funcs use only `string`/`int`/`bool`/`[]byte`/`error`.
- Wire frame (G1): `GROUP:<group_id>:<epoch>:<subtype>:<base64-payload>`. base64=StdEncoding.
- New subtype `REACT` — group-key encrypted at the current epoch.
- Reactions stored in `group/<id>/reactions.jsonl` (separate from `messages.jsonl`); aggregation is LWW per `(sender,target,emoji)` by ts, `on=true` counts.
- Fixed emoji set in the picker: 👍 ❤ 😂 😮 😢 🔥 (UI only).
- Reuse G1/G2: `group` package (BuildFrame/ParseFrame/DecryptPayload/Sub*), `storage` group layer + flock'd `appendJSONL`, mobile helpers (`queueGroupFrame`, `kickGroupDelivery`, `isActiveMember`, `handleGroupFrame`), the retry worker group drain.
- Android: minSdk 24, monospace terminal palette (bg #000000/green #33FF66/dim #1F8A4C/amber #FFB000/red #FF5555), no nav lib, reuse `Term*`/`Repo`/`Navigator`. Build target `emulator-5556`. gomobile rebind: `ANDROID_NDK_HOME="$ANDROID_HOME/ndk/25.2.9519653" PATH="$PATH:$HOME/go/bin" gomobile bind -target=android/arm64 -androidapi 24 -o ../android/app/libs/tpcore.aar ./mobile/`.
- Branch this work off `main` (G1+G2 are merged to main).

## File Structure
- `core/group/group.go` (modify) — `SubReact` const + `ReactPayload` struct.
- `core/group/group_test.go` (modify) — REACT round-trip test.
- `core/storage/group.go` (modify) — `ReactionEntry` + `AppendReaction` + `ReadReactions`.
- `core/storage/group_test.go` (modify) — reaction store test.
- `core/mobile/mobile.go` (modify) — `ReactGroup`, `GroupReactions` (aggregation), REACT receive case.
- Android: `ui/Model.kt` (`Reaction` + `Repo.groupReactions`), `ui/GroupChat.kt` (reaction display + picker).

---

## Task 1: group package — REACT subtype + payload

**Files:**
- Modify: `core/group/group.go`
- Test: `core/group/group_test.go`

**Interfaces:**
- Produces: const `SubReact="REACT"`; struct `ReactPayload{Sender, TargetMsgID, Emoji string; On bool; TS int64}` (json: sender,target_msg_id,emoji,on,ts).

- [ ] **Step 1: Write the failing test** (append to `core/group/group_test.go`)
```go
func TestReactPayloadRoundTrip(t *testing.T) {
	gkey, _ := NewKeyHex()
	rp := ReactPayload{Sender: "a.onion", TargetMsgID: "m1", Emoji: "👍", On: true, TS: 7}
	pt, _ := json.Marshal(rp)
	f, err := BuildFrame("g", 0, SubReact, pt, gkey)
	if err != nil {
		t.Fatal(err)
	}
	pf, err := ParseFrame(splitColon(f[len("GROUP:"):]))
	if err != nil || pf.Subtype != SubReact {
		t.Fatalf("parse: %+v err=%v", pf, err)
	}
	plain, err := DecryptPayload(pf.B64, gkey)
	if err != nil {
		t.Fatal(err)
	}
	var got ReactPayload
	if json.Unmarshal(plain, &got) != nil || got.Emoji != "👍" || !got.On || got.TargetMsgID != "m1" {
		t.Fatalf("react = %+v", got)
	}
}
```

- [ ] **Step 2: Run to verify fail**: `cd core && go test ./group/ -run TestReactPayloadRoundTrip -v` → FAIL (undefined `SubReact`).

- [ ] **Step 3: Add to `core/group/group.go`**

Add `SubReact = "REACT"` to the subtype const block (alongside SubMSG/SubInvite/SubLeave/SubAdd/SubRemove/SubKey). Add:
```go
// ReactPayload is the plaintext of a SubReact frame (group-key encrypted).
// On=true adds the reaction; On=false removes it. Latest by TS per
// (sender,target,emoji) wins.
type ReactPayload struct {
	Sender      string `json:"sender"`
	TargetMsgID string `json:"target_msg_id"`
	Emoji       string `json:"emoji"`
	On          bool   `json:"on"`
	TS          int64  `json:"ts"`
}
```

- [ ] **Step 4: Run to verify pass**: `cd core && go test ./group/ -v` → PASS

- [ ] **Step 5: Commit**
```bash
git add core/group/group.go core/group/group_test.go
git commit -m "group: REACT subtype + payload"
```

---

## Task 2: storage — reaction log

**Files:**
- Modify: `core/storage/group.go`
- Test: `core/storage/group_test.go`

**Interfaces:**
- Produces: `type ReactionEntry struct { Target, Sender, Emoji string; On bool; TS int64 }` (json: target,sender,emoji,on,ts); `(s *Store) AppendReaction(groupID string, r *ReactionEntry) error`; `(s *Store) ReadReactions(groupID string) ([]*ReactionEntry, error)`.

- [ ] **Step 1: Write the failing test** (append to `core/storage/group_test.go`)
```go
func TestReactionStore(t *testing.T) {
	s, _ := NewStore(t.TempDir())
	gid := "g1g1g1g1g1g1g1g1g1g1g1g1g1g1g100"
	s.CreateGroupMeta(&GroupMeta{ID: gid, Name: "x", CreatedAt: 1, KeysByEpoch: map[string]string{}})

	s.AppendReaction(gid, &ReactionEntry{Target: "m1", Sender: "a.onion", Emoji: "👍", On: true, TS: 10})
	s.AppendReaction(gid, &ReactionEntry{Target: "m1", Sender: "b.onion", Emoji: "👍", On: true, TS: 11})
	rs, err := s.ReadReactions(gid)
	if err != nil || len(rs) != 2 {
		t.Fatalf("reactions = %d err=%v", len(rs), err)
	}
	if rs[0].Emoji != "👍" || rs[0].Sender != "a.onion" {
		t.Fatalf("first = %+v", rs[0])
	}
}
```

- [ ] **Step 2: Run to verify fail**: `cd core && go test ./storage/ -run TestReactionStore -v` → FAIL (undefined ReactionEntry).

- [ ] **Step 3: Add to `core/storage/group.go`**
```go
// ReactionEntry is one react/unreact event (append-only). Net state per
// (Target,Sender,Emoji) is the latest by TS; On=true means it counts.
type ReactionEntry struct {
	Target string `json:"target"`
	Sender string `json:"sender"`
	Emoji  string `json:"emoji"`
	On     bool   `json:"on"`
	TS     int64  `json:"ts"`
}

// AppendReaction appends a reaction event (flock-protected).
func (s *Store) AppendReaction(groupID string, r *ReactionEntry) error {
	dir := s.GroupDir(groupID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	p := filepath.Join(dir, "reactions.jsonl")
	return appendJSONL(p, p+".lock", r)
}

// ReadReactions returns all reaction events for a group (append order).
func (s *Store) ReadReactions(groupID string) ([]*ReactionEntry, error) {
	data, err := os.ReadFile(filepath.Join(s.GroupDir(groupID), "reactions.jsonl"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []*ReactionEntry
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		r := &ReactionEntry{}
		if json.Unmarshal([]byte(line), r) == nil {
			out = append(out, r)
		}
	}
	return out, nil
}
```
(`appendJSONL`, `os`, `filepath`, `strings`, `json` are already used in this file.)

- [ ] **Step 4: Run to verify pass**: `cd core && go test ./storage/ -run TestReactionStore -v` → PASS; `go test ./storage/` all pass.

- [ ] **Step 5: Commit**
```bash
git add core/storage/group.go core/storage/group_test.go
git commit -m "storage: group reaction log (append/read)"
```

---

## Task 3: mobile — ReactGroup + GroupReactions + REACT receive

**Files:**
- Modify: `core/mobile/mobile.go`

**Interfaces:**
- Consumes: `group.SubReact/ReactPayload`, `store.AppendReaction/ReadReactions/ReadGroupMeta/GroupKey`, `isActiveMember`, `queueGroupFrame`, `kickGroupDelivery`, `svc.OnionAddress`.
- Produces (gomobile-exported):
  - `ReactGroup(groupID, targetMsgID, emoji string, on bool) error`
  - `GroupReactions(groupID string) string` — JSON array `[{target,emoji,count,mine}]` (aggregated)
  - handleGroupFrame `SubReact` case.

- [ ] **Step 1: Add to `core/mobile/mobile.go`**
```go
// ReactGroup adds (on=true) or removes (on=false) an emoji reaction on a group
// message and broadcasts it to active members.
func ReactGroup(groupID, targetMsgID, emoji string, on bool) error {
	if store == nil || svc == nil {
		return fmt.Errorf("not started")
	}
	meta, err := store.ReadGroupMeta(groupID)
	if err != nil {
		return fmt.Errorf("unknown group")
	}
	keyHex, err := store.GroupKey(groupID, meta.Epoch)
	if err != nil {
		return err
	}
	me := svc.OnionAddress()
	now := time.Now().UnixMilli()

	store.AppendReaction(groupID, &storage.ReactionEntry{
		Target: targetMsgID, Sender: me, Emoji: emoji, On: on, TS: now})

	rp := group.ReactPayload{Sender: me, TargetMsgID: targetMsgID, Emoji: emoji, On: on, TS: now}
	pt, _ := json.Marshal(rp)
	frame, err := group.BuildFrame(groupID, meta.Epoch, group.SubReact, pt, keyHex)
	if err != nil {
		return err
	}
	for _, m := range meta.Members {
		if m.Status == "active" && m.Onion != me {
			queueGroupFrame(groupID, fmt.Sprintf("react-%s-%s-%d-%s", targetMsgID, emoji, now, m.Onion), m.Onion, frame)
		}
	}
	go kickGroupDelivery()
	return nil
}

// GroupReactions returns aggregated reactions as JSON [{target,emoji,count,mine}].
// Aggregation is last-writer-wins per (sender,target,emoji); only on=true counts.
func GroupReactions(groupID string) string {
	if store == nil {
		return "[]"
	}
	events, _ := store.ReadReactions(groupID)
	me := ""
	if svc != nil {
		me = svc.OnionAddress()
	}
	// latest event per (target|emoji|sender)
	type k struct{ target, emoji, sender string }
	latest := map[k]*storage.ReactionEntry{}
	for _, e := range events {
		key := k{e.Target, e.Emoji, e.Sender}
		if cur, ok := latest[key]; !ok || e.TS >= cur.TS {
			latest[key] = e
		}
	}
	// aggregate counts per (target,emoji)
	type ag struct {
		Target string `json:"target"`
		Emoji  string `json:"emoji"`
		Count  int    `json:"count"`
		Mine   bool   `json:"mine"`
	}
	byTE := map[string]*ag{}
	order := []string{}
	for key, e := range latest {
		if !e.On {
			continue
		}
		id := key.target + "\x00" + key.emoji
		a, ok := byTE[id]
		if !ok {
			a = &ag{Target: key.target, Emoji: key.emoji}
			byTE[id] = a
			order = append(order, id)
		}
		a.Count++
		if key.sender == me {
			a.Mine = true
		}
	}
	out := make([]*ag, 0, len(order))
	for _, id := range order {
		out = append(out, byTE[id])
	}
	b, _ := json.Marshal(out)
	return string(b)
}
```

- [ ] **Step 2: Add the REACT case to `handleGroupFrame`** (alongside the other group cases)
```go
	case group.SubReact:
		keyHex, err := st.GroupKey(pf.GroupID, pf.Epoch)
		if err != nil {
			return
		}
		plain, err := group.DecryptPayload(pf.B64, keyHex)
		if err != nil {
			return
		}
		var rp group.ReactPayload
		if json.Unmarshal(plain, &rp) != nil {
			return
		}
		meta, err := st.ReadGroupMeta(pf.GroupID)
		if err != nil || !isActiveMember(meta, rp.Sender) {
			return // ignore reactions from non-members
		}
		st.AppendReaction(pf.GroupID, &storage.ReactionEntry{
			Target: rp.TargetMsgID, Sender: rp.Sender, Emoji: rp.Emoji, On: rp.On, TS: rp.TS})
```

- [ ] **Step 3: Build + vet**: `cd core && go build ./... && go vet ./...` → clean.

- [ ] **Step 4: Commit**
```bash
git add core/mobile/mobile.go
git commit -m "mobile: ReactGroup + GroupReactions aggregation + REACT receive"
```

---

## Task 4: Rebind the .aar

**Files:** Regenerate `android/app/libs/tpcore.aar` (gitignored).

- [ ] **Step 1: Rebind** (from `core/`)
```bash
ANDROID_NDK_HOME="$ANDROID_HOME/ndk/25.2.9519653" PATH="$PATH:$HOME/go/bin" gomobile bind -target=android/arm64 -androidapi 24 -o ../android/app/libs/tpcore.aar ./mobile/
```
- [ ] **Step 2: Verify exports**
```bash
rm -rf /tmp/aarg3 && mkdir /tmp/aarg3 && (cd /tmp/aarg3 && unzip -oq /Users/prabakarannagarajan/Facelessmen/terminalphone-chat/android/app/libs/tpcore.aar && unzip -oq classes.jar && javap -p $(find . -name 'Mobile.class'|head -1) | grep -iE "reactGroup|groupReactions")
```
Expected: both listed.
- [ ] **Step 3:** No commit (.aar gitignored).

---

## Task 5: UI — reactions in group chat

**Files:**
- Modify: `app/src/main/java/com/terminalphone/chat/ui/Model.kt`, `ui/GroupChat.kt`

**Interfaces:**
- Produces: `Reaction(target, emoji string, count int, mine bool)`; `Repo.groupReactions(id): List<Reaction>`; reaction rows under each message + an emoji picker in GroupChat.

- [ ] **Step 1: Model.kt** — add:
```kotlin
data class Reaction(val target: String, val emoji: String, val count: Int, val mine: Boolean)

// inside object Repo:
fun groupReactions(id: String): List<Reaction> {
    val out = ArrayList<Reaction>()
    runCatching {
        val a = JSONArray(Mobile.groupReactions(id))
        for (i in 0 until a.length()) {
            val o = a.getJSONObject(i)
            out.add(Reaction(o.optString("target"), o.optString("emoji"), o.optInt("count"), o.optBoolean("mine")))
        }
    }
    return out
}
```

- [ ] **Step 2: GroupChat.kt** — poll reactions, render them under each message, and add a picker.

In `GroupChatScreen`, add reaction state + poll (alongside the messages poll):
```kotlin
    var reactions by remember { mutableStateOf(listOf<Reaction>()) }
    var pickFor by remember { mutableStateOf<String?>(null) } // target msg id being reacted to
```
In the existing poll `LaunchedEffect(groupId)` loop body, add: `reactions = Repo.groupReactions(groupId)`.

In the message render loop, after each message's text line, render its reactions and make the line long-pressable to open the picker. Replace the per-message rendering with:
```kotlin
            for (m in msgs) {
                val line = if (m.dir == "out") "[${hm(m.ts)}] me → ${m.body}"
                           else "[${hm(m.ts)}] ${who(m.sender)} ← ${m.body}"
                TermText(line, color = if (m.dir == "out") Term.green else Term.green,
                    modifier = Modifier.combinedClickableReact { pickFor = m.id })
                val mine = reactions.filter { it.target == m.id }
                if (mine.isNotEmpty()) {
                    Row {
                        mine.forEach { r ->
                            TermText("  ${r.emoji}${r.count} ",
                                color = if (r.mine) Term.amber else Term.dim,
                                modifier = Modifier.clickable {
                                    runCatching { Mobile.reactGroup(groupId, r.target, r.emoji, !r.mine) }
                                })
                        }
                    }
                }
            }
```
Add the emoji-picker UI at the bottom of the `TermScaffold` (before the input row or as an overlay). Append after the messages `Column`:
```kotlin
        pickFor?.let { target ->
            TermDivider()
            Row {
                listOf("👍", "❤", "😂", "😮", "😢", "🔥").forEach { e ->
                    TermText("$e ", modifier = Modifier.clickable {
                        runCatching { Mobile.reactGroup(groupId, target, e, true) }
                        pickFor = null
                    }.padding(4.dp))
                }
                TermText("x", color = Term.dim, modifier = Modifier.clickable { pickFor = null }.padding(4.dp))
            }
        }
```
Add a `combinedClickableReact` helper to `Theme.kt` (long-press opens the picker; uses Compose foundation `combinedClickable`):
```kotlin
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.ExperimentalFoundationApi

@OptIn(ExperimentalFoundationApi::class)
fun Modifier.combinedClickableReact(onLong: () -> Unit): Modifier =
    this.combinedClickable(onClick = {}, onLongClick = onLong)
```

- [ ] **Step 3: Build + install + verify**
```bash
cd android && JAVA_HOME="$(/usr/libexec/java_home -v 21)" ./gradlew :app:assembleDebug --console=plain
adb -s emulator-5556 install -r app/build/outputs/apk/debug/app-debug.apk
adb -s emulator-5556 shell am start -n com.terminalphone.chat/.MainActivity
```
Open a group chat with at least one message → long-press a message → screenshot /tmp/g3-picker.png (verify the emoji row). Tap an emoji → screenshot /tmp/g3-reacted.png (verify `👍1` appears under the message in amber, since it's mine). Confirm no crash.

- [ ] **Step 4: Commit**
```bash
git add app/src/main/java/com/terminalphone/chat/ui/Model.kt app/src/main/java/com/terminalphone/chat/ui/GroupChat.kt app/src/main/java/com/terminalphone/chat/ui/Theme.kt
git commit -m "ui: group message reactions (display + emoji picker)"
```

---

## Task 6: Two-device reactions end-to-end

**Files:** none (verification only)

- [ ] **Step 1:** Install the APK on both 4 KB emulators (`emulator-5556`=A, `emulator-5558`=B), both Ready, both in the same group (create/add B if needed) with at least one message both can see.

- [ ] **Step 2: React.** On A, long-press a message → pick 👍. Verify A's `group/<id>/reactions.jsonl` has `{target,sender:A,emoji:👍,on:true}`, and the UI shows `👍1` amber.

- [ ] **Step 3: Cross-device.** Verify B receives the reaction (within ~90s): B's `group/<id>/reactions.jsonl` has A's reaction; B's group chat shows `👍1` (dim, not mine). Screenshot B.

- [ ] **Step 4: Both react + toggle.** On B, tap the same `👍` (B adds) → A and B both show `👍2`. On A, tap its own `👍` (toggle off) → count drops to `👍1` on both sides (poll within ~90s). Verify via each side's `GroupReactions`/UI.

- [ ] **Step 5: Commit the verification note**
```bash
git commit --allow-empty -m "verify: group reactions two-device add/cross/toggle (G3)"
```

---

## Self-Review Notes
- **Spec coverage (G3):** REACT subtype+payload→T1; reaction store→T2; ReactGroup + aggregation + REACT receive→T3; rebind→T4; reactions UI (display + picker + toggle)→T5; e2e→T6.
- **Type consistency:** `SubReact`/`ReactPayload{sender,target_msg_id,emoji,on,ts}` (T1) used in T3; `ReactionEntry{target,sender,emoji,on,ts}` (T2) used in T3; `GroupReactions` JSON `{target,emoji,count,mine}` (T3) matches Kotlin `Reaction` (T5).
- **Aggregation correctness:** LWW per (sender,target,emoji) by ts; only `on=true` counts; `mine` set when the latest on-event's sender is me. Toggle = append an `on=false` event with a newer ts.
- **Membership:** REACT receive drops reactions from non-active members (consistent with G2 MSG guard).
- **Placeholder scan:** none; the GroupChat render replacement and picker are concrete; `combinedClickableReact` helper defined.
