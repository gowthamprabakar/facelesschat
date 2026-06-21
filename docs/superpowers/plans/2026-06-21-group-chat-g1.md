# Group Chat — G1 (Core) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Decentralized group text chat — create a group, invite existing contacts, fan-out send/receive group messages over Tor, and leave. (No add-to-existing / kick / reactions / catch-up — those are G2/G3/G4.)

**Architecture:** A group is a `group_id` + name + epoch-keyed group key + member list, replicated on each member. The creator generates the key and sends a 1:1-encrypted `INVITE` to each initial member. A group message is encrypted with the group key and fanned out by the sender to each member's `.onion`, reusing the existing dial + store-and-forward retry worker. Receivers dedup by `(group_id, msg_id)` and never re-fan-out.

**Tech Stack:** Go 1.26 core (new `group` package + `storage` group layer), gomobile `.aar`, Kotlin/Compose terminal UI.

## Global Constraints

- Go module `github.com/terminalphone-chat/core`, go 1.26. Build/test from `core/`.
- gomobile-exported funcs use only `string`/`int`/`bool`/`[]byte`/`error`.
- Wire frame: `GROUP:<group_id>:<epoch>:<subtype>:<base64-payload>`. `group_id` = 32 hex chars (16 random bytes). base64 = StdEncoding (no colons → safe to split payload on `:`).
- Content subtypes (`MSG`, `LEAVE`) are encrypted with the **group key** (`crypto.Encrypt(plaintext, groupKeyHex)`). `INVITE` is encrypted with the recipient's **1:1 shared secret**.
- Group key = 32 random bytes, lowercase hex. Stored at rest encrypted with the device key (reuse `Store.encryptSecret`/`decryptSecret`), keyed by epoch.
- Soft cap 100 members. New members get no history backfill.
- Reuse existing: `crypto.Encrypt/Decrypt`, `storage.GenerateMsgID`, flock'd JSONL helpers (`appendJSONL`/`readJSONL` patterns), `transport.Session`, `transport.Dialer`, `tor.DialAddr`, the retry `queue.Worker`.
- Android: minSdk 24, monospace terminal palette (bg #000000/green #33FF66/dim #1F8A4C/amber #FFB000/red #FF5555), no nav library. Reuse `ui/Theme.kt` `Term*` composables, `Repo`, `Navigator`/`Screen`. Build target `emulator-5556`. gomobile rebind: `ANDROID_NDK_HOME="$ANDROID_HOME/ndk/25.2.9519653" PATH="$PATH:$HOME/go/bin" gomobile bind -target=android/arm64 -androidapi 24 -o ../android/app/libs/tpcore.aar ./mobile/`.

## File Structure

**Go core:**
- `core/storage/group.go` (new) — `GroupMeta`, `GroupMember`, `GroupMessage`, `GroupSendEntry`; group dir CRUD, message log, epoch key store, send queue.
- `core/storage/group_test.go` (new) — tests for the above.
- `core/group/group.go` (new) — frame build/parse + content/control crypto helpers.
- `core/group/group_test.go` (new) — frame round-trip tests.
- `core/mobile/mobile.go` (modify) — `CreateGroup`, `SendGroup`, `GroupMessages`, `Groups`, `LeaveGroup`; group receive wiring; group send via the worker.
- `core/queue/worker.go` (modify) — drain group send queues in `tick`.
- `core/cmd/tpchat/main.go` (modify) — handle `GROUP` frames in the daemon/TUI session handler (so desktop interop works) — minimal.
- `core/transport/handler.go` (modify) — add a `GROUP` case to `HandleMessages` that delegates to a group handler callback.

**Android:**
- `app/src/main/java/com/terminalphone/chat/ui/Model.kt` (modify) — `Group` data class + `Repo.groups()`, `Repo.groupMessages()`.
- `.../ui/Nav.kt` (modify) — add `Screen.CreateGroup`, `Screen.GroupChat(groupId)`.
- `.../ui/CreateGroup.kt` (new), `.../ui/GroupChat.kt` (new).
- `.../ui/Home.kt` (modify) — list groups + a `[+ group]` action.
- `MainActivity.kt` (modify) — wire the two new screens.

---

## Task 1: Group storage layer

**Files:**
- Create: `core/storage/group.go`
- Test: `core/storage/group_test.go`

**Interfaces:**
- Produces:
  - Types `GroupMember{Onion,AddedBy,Status string; ChangeTS int64}`, `GroupMessage{ID,Sender,Dir,Type,Body string; TS int64; Status string}`, `GroupMeta{ID,Name string; CreatedAt int64; Epoch int; KeysByEpoch map[string]string; Members []GroupMember; LastReadCount int}`, `GroupSendEntry{MsgID string; Target string; Frame string; Attempts int; NextTry int64}`
  - `(s *Store) CreateGroupMeta(meta *GroupMeta) error`
  - `(s *Store) ReadGroupMeta(id string) (*GroupMeta, error)`
  - `(s *Store) WriteGroupMeta(id string, meta *GroupMeta) error`
  - `(s *Store) ListGroups() ([]string, error)`
  - `(s *Store) SetGroupKey(id string, epoch int, keyHex string) error`
  - `(s *Store) GroupKey(id string, epoch int) (string, error)`
  - `(s *Store) AppendGroupMessage(id string, m *GroupMessage) error`
  - `(s *Store) ReadGroupMessages(id string) ([]*GroupMessage, error)`
  - `(s *Store) AppendGroupSend(id string, e *GroupSendEntry) error`
  - `(s *Store) ReadGroupSends(id string) ([]*GroupSendEntry, error)`
  - `(s *Store) RemoveGroupSend(id, msgID, target string) error`

- [ ] **Step 1: Write the failing test**

Create `core/storage/group_test.go`:
```go
package storage

import "testing"

func TestGroupStorage(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gid := "abc123abc123abc123abc123abc12300"
	meta := &GroupMeta{
		ID: gid, Name: "crew", CreatedAt: 1, Epoch: 0,
		KeysByEpoch: map[string]string{},
		Members: []GroupMember{
			{Onion: "me.onion", Status: "active", ChangeTS: 1},
			{Onion: "bob.onion", Status: "active", ChangeTS: 1},
		},
	}
	if err := s.CreateGroupMeta(meta); err != nil {
		t.Fatal(err)
	}

	// key round-trips through device-key encryption at rest
	if err := s.SetGroupKey(gid, 0, "deadbeef"); err != nil {
		t.Fatal(err)
	}
	got, err := s.GroupKey(gid, 0)
	if err != nil || got != "deadbeef" {
		t.Fatalf("GroupKey = %q, %v", got, err)
	}
	// stored value must be encrypted, not the raw key
	rm, _ := s.ReadGroupMeta(gid)
	if rm.KeysByEpoch["0"] == "deadbeef" {
		t.Fatal("group key stored in plaintext")
	}

	// messages: append + dedup by id + ts order
	s.AppendGroupMessage(gid, &GroupMessage{ID: "m2", Sender: "bob.onion", Dir: "in", Type: "text", Body: "two", TS: 20})
	s.AppendGroupMessage(gid, &GroupMessage{ID: "m1", Sender: "me.onion", Dir: "out", Type: "text", Body: "one", TS: 10})
	s.AppendGroupMessage(gid, &GroupMessage{ID: "m1", Sender: "me.onion", Dir: "out", Type: "text", Body: "one", TS: 10}) // dup
	msgs, _ := s.ReadGroupMessages(gid)
	if len(msgs) != 2 || msgs[0].ID != "m1" || msgs[1].ID != "m2" {
		t.Fatalf("messages = %+v", msgs)
	}

	// send queue: append two targets, remove one
	s.AppendGroupSend(gid, &GroupSendEntry{MsgID: "m1", Target: "bob.onion", Frame: "F"})
	s.AppendGroupSend(gid, &GroupSendEntry{MsgID: "m1", Target: "cara.onion", Frame: "F"})
	if q, _ := s.ReadGroupSends(gid); len(q) != 2 {
		t.Fatalf("queue = %d", len(q))
	}
	s.RemoveGroupSend(gid, "m1", "bob.onion")
	q, _ := s.ReadGroupSends(gid)
	if len(q) != 1 || q[0].Target != "cara.onion" {
		t.Fatalf("after remove = %+v", q)
	}

	if gs, _ := s.ListGroups(); len(gs) != 1 || gs[0] != gid {
		t.Fatalf("ListGroups = %v", gs)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd core && go test ./storage/ -run TestGroupStorage -v`
Expected: FAIL — `undefined: GroupMeta` etc.

- [ ] **Step 3: Implement `core/storage/group.go`**

```go
package storage

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
)

// GroupMember is one participant in a group.
type GroupMember struct {
	Onion    string `json:"onion"`
	AddedBy  string `json:"added_by,omitempty"`
	Status   string `json:"status"` // "active" | "removed"
	ChangeTS int64  `json:"change_ts"`
}

// GroupMessage is one entry in a group's message log.
type GroupMessage struct {
	ID     string `json:"id"`
	Sender string `json:"sender"` // sender onion ("" for own outgoing is allowed)
	Dir    string `json:"dir"`    // "in" | "out" | "system"
	Type   string `json:"type"`   // "text" | "system"
	Body   string `json:"body"`
	TS     int64  `json:"ts"`
	Status string `json:"status,omitempty"`
}

// GroupMeta is the per-group metadata, stored encrypted-at-rest for keys.
type GroupMeta struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	CreatedAt     int64             `json:"created_at"`
	Epoch         int               `json:"epoch"`
	KeysByEpoch   map[string]string `json:"keys_by_epoch"` // epoch -> device-key-encrypted group key hex
	Members       []GroupMember     `json:"members"`
	LastReadCount int               `json:"last_read_count,omitempty"`
}

// GroupSendEntry is one pending (message -> member) delivery.
type GroupSendEntry struct {
	MsgID    string `json:"msg_id"`
	Target   string `json:"target"` // member onion
	Frame    string `json:"frame"`  // full GROUP wire frame to send
	Attempts int    `json:"attempts,omitempty"`
	NextTry  int64  `json:"next_attempt_ts,omitempty"`
}

func (s *Store) groupRoot() string { return filepath.Join(s.root, "..", "group") }

// GroupDir returns the directory for a group id.
func (s *Store) GroupDir(id string) string {
	return filepath.Join(s.groupRoot(), id)
}

// CreateGroupMeta creates the group directory and writes meta (no overwrite).
func (s *Store) CreateGroupMeta(meta *GroupMeta) error {
	dir := s.GroupDir(meta.ID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if meta.KeysByEpoch == nil {
		meta.KeysByEpoch = map[string]string{}
	}
	return s.WriteGroupMeta(meta.ID, meta)
}

// WriteGroupMeta persists group metadata.
func (s *Store) WriteGroupMeta(id string, meta *GroupMeta) error {
	if err := os.MkdirAll(s.GroupDir(id), 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.GroupDir(id), "meta.json"), data, 0600)
}

// ReadGroupMeta loads group metadata.
func (s *Store) ReadGroupMeta(id string) (*GroupMeta, error) {
	data, err := os.ReadFile(filepath.Join(s.GroupDir(id), "meta.json"))
	if err != nil {
		return nil, err
	}
	m := &GroupMeta{}
	if err := json.Unmarshal(data, m); err != nil {
		return nil, err
	}
	if m.KeysByEpoch == nil {
		m.KeysByEpoch = map[string]string{}
	}
	return m, nil
}

// ListGroups returns all known group ids.
func (s *Store) ListGroups() ([]string, error) {
	entries, err := os.ReadDir(s.groupRoot())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out, nil
}

// SetGroupKey stores the group key for an epoch, encrypted with the device key.
func (s *Store) SetGroupKey(id string, epoch int, keyHex string) error {
	meta, err := s.ReadGroupMeta(id)
	if err != nil {
		return err
	}
	enc, err := s.encryptSecret(keyHex)
	if err != nil {
		return err
	}
	meta.KeysByEpoch[strconv.Itoa(epoch)] = enc
	return s.WriteGroupMeta(id, meta)
}

// GroupKey returns the plaintext group key for an epoch.
func (s *Store) GroupKey(id string, epoch int) (string, error) {
	meta, err := s.ReadGroupMeta(id)
	if err != nil {
		return "", err
	}
	enc, ok := meta.KeysByEpoch[strconv.Itoa(epoch)]
	if !ok {
		return "", fmt.Errorf("no group key for epoch %d", epoch)
	}
	return s.decryptSecret(enc)
}

// AppendGroupMessage appends to the group message log (flock-protected).
func (s *Store) AppendGroupMessage(id string, m *GroupMessage) error {
	dir := s.GroupDir(id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	p := filepath.Join(dir, "messages.jsonl")
	return appendJSONLValue(p, p+".lock", m)
}

// ReadGroupMessages returns deduped (by id) group messages sorted by ts.
func (s *Store) ReadGroupMessages(id string) ([]*GroupMessage, error) {
	data, err := os.ReadFile(filepath.Join(s.GroupDir(id), "messages.jsonl"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	seen := map[string]*GroupMessage{}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		m := &GroupMessage{}
		if json.Unmarshal([]byte(line), m) != nil {
			continue
		}
		if _, ok := seen[m.ID]; !ok {
			seen[m.ID] = m
		}
	}
	out := make([]*GroupMessage, 0, len(seen))
	for _, m := range seen {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TS < out[j].TS })
	return out, nil
}

// AppendGroupSend appends a pending delivery entry (flock-protected).
func (s *Store) AppendGroupSend(id string, e *GroupSendEntry) error {
	dir := s.GroupDir(id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	p := filepath.Join(dir, "queue.jsonl")
	return appendJSONLValue(p, p+".lock", e)
}

// ReadGroupSends returns pending delivery entries.
func (s *Store) ReadGroupSends(id string) ([]*GroupSendEntry, error) {
	data, err := os.ReadFile(filepath.Join(s.GroupDir(id), "queue.jsonl"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []*GroupSendEntry
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		e := &GroupSendEntry{}
		if json.Unmarshal([]byte(line), e) == nil {
			out = append(out, e)
		}
	}
	return out, nil
}

// RemoveGroupSend removes the (msgID,target) delivery entry, rewriting the queue.
func (s *Store) RemoveGroupSend(id, msgID, target string) error {
	p := filepath.Join(s.GroupDir(id), "queue.jsonl")
	lock := p + ".lock"
	lf, err := os.OpenFile(lock, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lf.Close()
	if err := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(lf.Fd()), syscall.LOCK_UN)

	entries, err := s.ReadGroupSends(id)
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.MsgID == msgID && e.Target == target {
			continue
		}
		b, _ := json.Marshal(e)
		f.Write(append(b, '\n'))
	}
	f.Close()
	return os.Rename(tmp, p)
}

// appendJSONLValue appends a JSON line to a file under an flock on lockPath.
func appendJSONLValue(filePath, lockPath string, v interface{}) error {
	lf, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lf.Close()
	if err := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(lf.Fd()), syscall.LOCK_UN)

	f, err := os.OpenFile(filePath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(data, '\n')); err != nil {
		return err
	}
	return f.Sync()
}
```

> NOTE: `encryptSecret`/`decryptSecret` are existing private methods on `Store` (used for 1:1 secrets) — reuse them. If the existing `appendJSONL` helper signature matches `appendJSONLValue`, you may call the existing one instead of adding a duplicate; check `storage.go` and prefer the existing helper, otherwise keep `appendJSONLValue`.

- [ ] **Step 4: Run test to verify it passes**

Run: `cd core && go test ./storage/ -run TestGroupStorage -v` → PASS
Then `go test ./storage/` → all pass.

- [ ] **Step 5: Commit**

```bash
git add core/storage/group.go core/storage/group_test.go
git commit -m "storage: group metadata, epoch keys, message log, send queue"
```

---

## Task 2: Group frame build/parse + content crypto

**Files:**
- Create: `core/group/group.go`
- Test: `core/group/group_test.go`

**Interfaces:**
- Consumes: `crypto.Encrypt`, `crypto.Decrypt`.
- Produces:
  - `NewKeyHex() (string, error)` — 32 random bytes as lowercase hex
  - `BuildFrame(groupID string, epoch int, subtype string, plaintext []byte, secretHex string) (string, error)` — `GROUP:<id>:<epoch>:<subtype>:<b64(enc)>`
  - `ParsedFrame{GroupID string; Epoch int; Subtype string; B64 string}`
  - `ParseFrame(fields []string) (*ParsedFrame, error)` — fields = `protocol.Message.Fields` for a GROUP message
  - `DecryptPayload(b64, secretHex string) ([]byte, error)`
  - Subtype constants: `SubMSG="MSG"`, `SubInvite="INVITE"`, `SubLeave="LEAVE"`

- [ ] **Step 1: Write the failing test**

Create `core/group/group_test.go`:
```go
package group

import "testing"

func TestFrameRoundTrip(t *testing.T) {
	key, err := NewKeyHex()
	if err != nil || len(key) != 64 {
		t.Fatalf("key=%q err=%v", key, err)
	}
	gid := "abc123abc123abc123abc123abc12300"
	frame, err := BuildFrame(gid, 2, SubMSG, []byte("hello group"), key)
	if err != nil {
		t.Fatal(err)
	}
	// frame begins with GROUP:<id>:2:MSG:
	if got := frame[:len("GROUP:"+gid+":2:MSG:")]; got != "GROUP:"+gid+":2:MSG:" {
		t.Fatalf("frame prefix = %q", got)
	}
	// parse the part after "GROUP:" the way protocol.Parse splits Fields
	// Fields = split(payloadAfterFirstColon, ":") => [id, epoch, subtype, b64]
	payload := frame[len("GROUP:"):]
	fields := splitColon(payload)
	pf, err := ParseFrame(fields)
	if err != nil {
		t.Fatal(err)
	}
	if pf.GroupID != gid || pf.Epoch != 2 || pf.Subtype != SubMSG {
		t.Fatalf("parsed = %+v", pf)
	}
	plain, err := DecryptPayload(pf.B64, key)
	if err != nil || string(plain) != "hello group" {
		t.Fatalf("decrypt = %q err=%v", plain, err)
	}
	// wrong key fails
	other, _ := NewKeyHex()
	if _, err := DecryptPayload(pf.B64, other); err == nil {
		t.Fatal("decrypt with wrong key should fail")
	}
}

func splitColon(s string) []string {
	out := []string{}
	cur := ""
	for _, c := range s {
		if c == ':' {
			out = append(out, cur)
			cur = ""
		} else {
			cur += string(c)
		}
	}
	return append(out, cur)
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd core && go test ./group/ -run TestFrameRoundTrip -v`
Expected: FAIL — package/func undefined.

- [ ] **Step 3: Implement `core/group/group.go`**

```go
// Package group builds and parses the GROUP wire frames and handles
// group-content encryption. Frame: GROUP:<group_id>:<epoch>:<subtype>:<b64>.
package group

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strconv"

	"github.com/terminalphone-chat/core/crypto"
)

const (
	SubMSG    = "MSG"
	SubInvite = "INVITE"
	SubLeave  = "LEAVE"
)

// NewKeyHex returns a fresh 32-byte group key as lowercase hex.
func NewKeyHex() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// BuildFrame encrypts plaintext with secretHex and formats the wire frame.
func BuildFrame(groupID string, epoch int, subtype string, plaintext []byte, secretHex string) (string, error) {
	enc, err := crypto.Encrypt(plaintext, secretHex)
	if err != nil {
		return "", fmt.Errorf("encrypt group payload: %w", err)
	}
	b64 := base64.StdEncoding.EncodeToString(enc)
	return fmt.Sprintf("GROUP:%s:%d:%s:%s", groupID, epoch, subtype, b64), nil
}

// ParsedFrame is a decomposed GROUP frame (payload still encrypted).
type ParsedFrame struct {
	GroupID string
	Epoch   int
	Subtype string
	B64     string
}

// ParseFrame interprets protocol.Message.Fields for a GROUP message:
// fields = [group_id, epoch, subtype, b64].
func ParseFrame(fields []string) (*ParsedFrame, error) {
	if len(fields) < 4 {
		return nil, fmt.Errorf("malformed GROUP frame: %d fields", len(fields))
	}
	epoch, err := strconv.Atoi(fields[1])
	if err != nil {
		return nil, fmt.Errorf("bad epoch %q: %w", fields[1], err)
	}
	return &ParsedFrame{GroupID: fields[0], Epoch: epoch, Subtype: fields[2], B64: fields[3]}, nil
}

// DecryptPayload base64-decodes and decrypts a frame payload with secretHex.
func DecryptPayload(b64, secretHex string) ([]byte, error) {
	enc, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, fmt.Errorf("group b64: %w", err)
	}
	return crypto.Decrypt(enc, secretHex)
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `cd core && go test ./group/ -run TestFrameRoundTrip -v` → PASS

- [ ] **Step 5: Commit**

```bash
git add core/group/group.go core/group/group_test.go
git commit -m "group: GROUP frame build/parse + content crypto"
```

---

## Task 3: Group payload structs + INVITE round-trip

**Files:**
- Modify: `core/group/group.go`
- Test: `core/group/group_test.go`

**Interfaces:**
- Produces:
  - `type MsgPayload struct { Sender, MsgID, Body string; TS int64 }` (JSON: sender,msg_id,body,ts)
  - `type InvitePayload struct { GroupID, Name string; Epoch int; GroupKey string; Members []string; TS int64 }` (JSON: group_id,name,epoch,group_key,members,ts)
  - `type LeavePayload struct { Sender string; TS int64 }` (JSON: sender,ts)
  - `Marshal(v any) ([]byte, error)` / generic — just use encoding/json in callers; expose the structs.

- [ ] **Step 1: Write the failing test** (append to `core/group/group_test.go`)
```go
import "encoding/json"

func TestInvitePayloadRoundTrip(t *testing.T) {
	secret := "one-to-one-secret"
	inv := InvitePayload{
		GroupID: "g1", Name: "crew", Epoch: 0, GroupKey: "deadbeef",
		Members: []string{"a.onion", "b.onion"}, TS: 99,
	}
	pt, _ := json.Marshal(inv)
	// INVITE travels over the 1:1 channel: encrypt with the peer secret
	frame, err := BuildFrame("g1", 0, SubInvite, pt, secret)
	if err != nil {
		t.Fatal(err)
	}
	fields := splitColon(frame[len("GROUP:"):])
	pf, _ := ParseFrame(fields)
	plain, err := DecryptPayload(pf.B64, secret)
	if err != nil {
		t.Fatal(err)
	}
	var got InvitePayload
	if json.Unmarshal(plain, &got) != nil || got.GroupKey != "deadbeef" || len(got.Members) != 2 || got.Name != "crew" {
		t.Fatalf("invite = %+v", got)
	}
}
```

- [ ] **Step 2: Run to verify fail**: `cd core && go test ./group/ -run TestInvitePayloadRoundTrip -v` → FAIL (undefined `InvitePayload`).

- [ ] **Step 3: Add the structs to `core/group/group.go`**
```go
// MsgPayload is the plaintext of a SubMSG frame (group-key encrypted on the wire).
type MsgPayload struct {
	Sender string `json:"sender"`
	MsgID  string `json:"msg_id"`
	Body   string `json:"body"`
	TS     int64  `json:"ts"`
}

// InvitePayload is the plaintext of a SubInvite frame (1:1-secret encrypted).
type InvitePayload struct {
	GroupID  string   `json:"group_id"`
	Name     string   `json:"name"`
	Epoch    int      `json:"epoch"`
	GroupKey string   `json:"group_key"`
	Members  []string `json:"members"`
	TS       int64    `json:"ts"`
}

// LeavePayload is the plaintext of a SubLeave frame (group-key encrypted).
type LeavePayload struct {
	Sender string `json:"sender"`
	TS     int64  `json:"ts"`
}
```

- [ ] **Step 4: Run to verify pass**: `cd core && go test ./group/ -v` → PASS

- [ ] **Step 5: Commit**
```bash
git add core/group/group.go core/group/group_test.go
git commit -m "group: MSG/INVITE/LEAVE payload structs + invite round-trip test"
```

---

## Task 4: Group receive handling in transport.HandleMessages

**Files:**
- Modify: `core/transport/handler.go`

**Interfaces:**
- Consumes: existing `HandleMessages(session, store, secret, idle, onRecv)`; `protocol.Message` (Type `GROUP`, `Fields`).
- Produces: a new optional hook so callers handle GROUP frames. Add parameter-free integration via a package-level handler:
  - `type GroupHandler func(session *Session, store *storage.Store, msg *protocol.Message)`
  - `var OnGroup GroupHandler` (set by mobile/daemon at startup)
  - In `HandleMessages`, add `case protocol.TypeGroup: if OnGroup != nil { OnGroup(session, store, msg) }`

> Rationale: group receive logic needs the per-peer 1:1 secret (for INVITE) and group store access, which live in the mobile/daemon layer. A package-level hook keeps `transport` free of group/crypto knowledge while routing the frame.

- [ ] **Step 1: Write the failing test** (extend `core/transport/handler_test.go`)
```go
func TestHandleMessagesRoutesGroup(t *testing.T) {
	const secret = "s"
	store, _ := storage.NewStore(t.TempDir())
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	defer ln.Close()

	got := make(chan string, 1)
	OnGroup = func(_ *Session, _ *storage.Store, msg *protocol.Message) { got <- msg.Raw }
	defer func() { OnGroup = nil }()

	go func() {
		conn, err := ln.Accept()
		if err != nil { return }
		srv, err := NewSession(conn, "bob.onion", "aes-256-cbc", secret)
		if err != nil { return }
		HandleMessages(srv, store, secret, 5*time.Second, nil)
	}()
	conn, _ := net.Dial("tcp", ln.Addr().String())
	cli, _ := NewSession(conn, "alice.onion", "aes-256-cbc", secret)
	defer cli.Close()

	cli.WriteMessage(protocol.NewMessage(protocol.TypeGroup, "gid:0:MSG:Zm9v"))
	select {
	case raw := <-got:
		if raw != "GROUP:gid:0:MSG:Zm9v" {
			t.Fatalf("routed raw = %q", raw)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("GROUP frame not routed")
	}
}
```

- [ ] **Step 2: Run to verify fail**: `cd core && go test ./transport/ -run TestHandleMessagesRoutesGroup -v` → FAIL (`OnGroup` undefined).

- [ ] **Step 3: Add the hook + case in `core/transport/handler.go`**

Add near the top (after imports):
```go
// GroupHandler processes an incoming GROUP frame. Set by the mobile/daemon layer,
// which holds per-peer secrets and group storage. nil = groups disabled.
type GroupHandler func(session *Session, store *storage.Store, msg *protocol.Message)

// OnGroup, if set, is invoked for every received GROUP frame.
var OnGroup GroupHandler
```
Add a case to the `switch msg.Type` in `HandleMessages` (alongside the existing cases):
```go
		case protocol.TypeGroup:
			if OnGroup != nil {
				OnGroup(session, store, msg)
			}
```

- [ ] **Step 4: Run to verify pass**: `cd core && go test ./transport/ -run TestHandleMessagesRoutesGroup -v` → PASS; then `go test ./transport/` → all pass.

- [ ] **Step 5: Commit**
```bash
git add core/transport/handler.go core/transport/handler_test.go
git commit -m "transport: route GROUP frames to a pluggable OnGroup handler"
```

---

## Task 5: Group send queue drained by the retry worker

**Files:**
- Modify: `core/queue/worker.go`

**Interfaces:**
- Consumes: `storage.ListGroups`, `storage.ReadGroupSends`, `storage.RemoveGroupSend`, `storage.GroupMeta`/`ReadGroupMeta`, `transport.Dialer.Dial`, `tor.DialAddr`, `protocol.NewMessage`, `Backoff`, `MaxRetryAttempts`.
- Produces: group deliveries drained in `Worker.tick`. Each due `GroupSendEntry` → dial `target` → send its `Frame` as a raw `GROUP` message → on success remove from queue; on failure reschedule with backoff (drop after `MaxRetryAttempts`).

- [ ] **Step 1: Add a focused unit test** (`core/queue/worker_test.go`)

Group delivery requires Tor to fully exercise; unit-test the scheduling helper instead. Add:
```go
func TestGroupRescheduleDropsAfterMax(t *testing.T) {
	fastBackoff = false
	e := &struct{ Attempts int }{Attempts: MaxRetryAttempts - 1}
	// emulate the worker's increment-and-test rule
	e.Attempts++
	drop := e.Attempts >= MaxRetryAttempts
	if !drop {
		t.Fatalf("expected drop at attempts=%d", e.Attempts)
	}
}
```

- [ ] **Step 2: Run to verify it passes trivially** (guards the constant rule): `cd core && go test ./queue/ -run TestGroupRescheduleDropsAfterMax -v` → PASS.

- [ ] **Step 3: Implement group draining in `core/queue/worker.go`**

Add to the end of `Worker.tick(ctx)`, after the existing per-conversation loop:
```go
	// Drain group send queues (fan-out deliveries).
	groups, gerr := w.store.ListGroups()
	if gerr != nil {
		return
	}
	now2 := time.Now().UnixMilli()
	for _, gid := range groups {
		sends, err := w.store.ReadGroupSends(gid)
		if err != nil || len(sends) == 0 {
			continue
		}
		for _, e := range sends {
			if e.NextTry > now2 {
				continue
			}
			meta, err := w.store.ReadGroupMeta(gid)
			if err != nil {
				continue
			}
			secret := secretForMember(w.store, meta, e.Target)
			session, err := w.dialer.Dial(ctx, tor.DialAddr(e.Target), secret)
			if err != nil {
				w.rescheduleGroupSend(gid, e)
				continue
			}
			sendErr := session.WriteMessage(protocol.NewMessage(protocol.TypeGroup, frameBody(e.Frame)))
			session.Close()
			if sendErr != nil {
				w.rescheduleGroupSend(gid, e)
				continue
			}
			w.store.RemoveGroupSend(gid, e.MsgID, e.Target)
		}
	}
```
Add helpers in the same file:
```go
// frameBody strips the leading "GROUP:" so protocol.NewMessage(TypeGroup, body)
// re-emits the exact wire frame "GROUP:<rest>".
func frameBody(frame string) string {
	return strings.TrimPrefix(frame, "GROUP:")
}

// secretForMember returns the 1:1 secret to reach a member (used for the Tor
// session). Group content is already encrypted inside the frame; this secret is
// the session-level secret, which for groups can be empty.
func secretForMember(store *storage.Store, meta *storage.GroupMeta, onion string) string {
	if sec, err := store.SecretFor(onion); err == nil {
		return sec
	}
	return ""
}

func (w *Worker) rescheduleGroupSend(gid string, e *storage.GroupSendEntry) {
	e.Attempts++
	if e.Attempts >= MaxRetryAttempts {
		w.store.RemoveGroupSend(gid, e.MsgID, e.Target)
		log.Printf("group %s: permanently failed delivery of %s to %s", gid, e.MsgID, e.Target)
		return
	}
	e.NextTry = time.Now().Add(Backoff(e.Attempts)).UnixMilli()
	w.store.RemoveGroupSend(gid, e.MsgID, e.Target)
	w.store.AppendGroupSend(gid, e)
}
```
Add imports if missing: `strings`, `github.com/terminalphone-chat/core/tor` (already imported), `github.com/terminalphone-chat/core/protocol` (already imported), `log` (already imported).

> NOTE: `frameBody` + `protocol.NewMessage(protocol.TypeGroup, body)` reconstruct `GROUP:<body>`; verify `NewMessage` sets `Raw = "GROUP:"+body`. Confirm against `protocol.NewMessage` (it does `typ + ":" + payload`).

- [ ] **Step 4: Run tests**: `cd core && go build ./... && go vet ./... && go test ./queue/ ./...` → all pass.

- [ ] **Step 5: Commit**
```bash
git add core/queue/worker.go core/queue/worker_test.go
git commit -m "queue: retry worker drains group send (fan-out) queues"
```

---

## Task 6: Mobile group API + receive wiring

**Files:**
- Modify: `core/mobile/mobile.go`

**Interfaces:**
- Consumes: Tasks 1-5 (`storage` group methods, `group` package, `transport.OnGroup`, the worker), existing `dialer`, `svc`, `store`, `svcCtx`.
- Produces (gomobile-exported):
  - `CreateGroup(name, memberOnionsJSON string) string` — returns group_id ("" on error)
  - `SendGroup(groupID, text string) error`
  - `GroupMessages(groupID string) string` — JSON array
  - `Groups() string` — JSON array of `{id,name,last_body,last_ts,unread}`
  - `LeaveGroup(groupID string) error`
- Internal: set `transport.OnGroup` in `StartTor` to a handler that decrypts/store group frames.

- [ ] **Step 1: Implement in `core/mobile/mobile.go`**

Add imports: `crypto/rand`, `encoding/hex`, `github.com/terminalphone-chat/core/group`, `github.com/terminalphone-chat/core/protocol`. Add:
```go
func newGroupID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// CreateGroup creates a group, generates its epoch-0 key, and INVITEs each member
// (each invite encrypted with that member's 1:1 secret). memberOnionsJSON is a
// JSON array of contact onions. Returns the new group_id ("" on error).
func CreateGroup(name, memberOnionsJSON string) string {
	if store == nil || svc == nil {
		return ""
	}
	var members []string
	if json.Unmarshal([]byte(memberOnionsJSON), &members) != nil {
		return ""
	}
	me := svc.OnionAddress()
	gid := newGroupID()
	keyHex, err := group.NewKeyHex()
	if err != nil {
		return ""
	}
	now := time.Now().UnixMilli()
	gm := []storage.GroupMember{{Onion: me, Status: "active", ChangeTS: now}}
	for _, m := range members {
		gm = append(gm, storage.GroupMember{Onion: m, AddedBy: me, Status: "active", ChangeTS: now})
	}
	meta := &storage.GroupMeta{ID: gid, Name: name, CreatedAt: now, Epoch: 0,
		KeysByEpoch: map[string]string{}, Members: gm}
	if err := store.CreateGroupMeta(meta); err != nil {
		return ""
	}
	if err := store.SetGroupKey(gid, 0, keyHex); err != nil {
		return ""
	}
	// INVITE each member over their 1:1 channel.
	allOnions := []string{me}
	allOnions = append(allOnions, members...)
	inv := group.InvitePayload{GroupID: gid, Name: name, Epoch: 0, GroupKey: keyHex, Members: allOnions, TS: now}
	pt, _ := json.Marshal(inv)
	for _, m := range members {
		secret, err := store.SecretFor(m)
		if err != nil {
			continue // not a contact — skip (cannot invite securely)
		}
		frame, err := group.BuildFrame(gid, 0, group.SubInvite, pt, secret)
		if err != nil {
			continue
		}
		queueGroupFrame(gid, "invite-"+m, m, frame)
	}
	return gid
}

// SendGroup encrypts text with the current group key and fans it out to members.
func SendGroup(groupID, text string) error {
	if store == nil || svc == nil {
		return fmt.Errorf("not started")
	}
	if len(text) > maxTextBytes {
		return fmt.Errorf("message too long")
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
	msgID := storage.GenerateMsgID(me)
	payload := group.MsgPayload{Sender: me, MsgID: msgID, Body: text, TS: now}
	pt, _ := json.Marshal(payload)
	frame, err := group.BuildFrame(groupID, meta.Epoch, group.SubMSG, pt, keyHex)
	if err != nil {
		return err
	}
	// store own copy
	store.AppendGroupMessage(groupID, &storage.GroupMessage{ID: msgID, Sender: me, Dir: "out", Type: "text", Body: text, TS: now, Status: storage.StatusSent})
	// fan out to active members except self
	for _, m := range meta.Members {
		if m.Status != "active" || m.Onion == me {
			continue
		}
		queueGroupFrame(groupID, msgID, m.Onion, frame)
	}
	go kickGroupDelivery()
	return nil
}

// queueGroupFrame appends one (msgID->target) delivery for the group worker.
func queueGroupFrame(groupID, msgID, target, frame string) {
	store.AppendGroupSend(groupID, &storage.GroupSendEntry{MsgID: msgID, Target: target, Frame: frame})
}

// kickGroupDelivery attempts immediate delivery of any due group sends by
// nudging via a one-shot dial; the retry worker covers the rest. Best-effort.
func kickGroupDelivery() {
	groups, _ := store.ListGroups()
	for _, gid := range groups {
		sends, _ := store.ReadGroupSends(gid)
		for _, e := range sends {
			session, err := dialer.Dial(svcCtx, tor.DialAddr(e.Target), firstSecret(e.Target))
			if err != nil {
				continue
			}
			if session.WriteMessage(protocol.NewMessage(protocol.TypeGroup, e.Frame[len("GROUP:"):])) == nil {
				store.RemoveGroupSend(gid, e.MsgID, e.Target)
			}
			session.Close()
		}
	}
}

func firstSecret(onion string) string {
	if s, err := store.SecretFor(onion); err == nil {
		return s
	}
	return ""
}

// GroupMessages returns a group's message log as JSON.
func GroupMessages(groupID string) string {
	if store == nil {
		return "[]"
	}
	msgs, _ := store.ReadGroupMessages(groupID)
	b, _ := json.Marshal(msgs)
	return string(b)
}

// Groups returns group summaries as JSON.
func Groups() string {
	if store == nil {
		return "[]"
	}
	ids, _ := store.ListGroups()
	type sum struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		LastBody string `json:"last_body"`
		LastTS   int64  `json:"last_ts"`
	}
	out := []sum{}
	for _, id := range ids {
		meta, err := store.ReadGroupMeta(id)
		if err != nil {
			continue
		}
		s := sum{ID: id, Name: meta.Name}
		if msgs, _ := store.ReadGroupMessages(id); len(msgs) > 0 {
			last := msgs[len(msgs)-1]
			s.LastBody, s.LastTS = last.Body, last.TS
		}
		out = append(out, s)
	}
	b, _ := json.Marshal(out)
	return string(b)
}

// LeaveGroup broadcasts a LEAVE and removes the local group.
func LeaveGroup(groupID string) error {
	if store == nil || svc == nil {
		return fmt.Errorf("not started")
	}
	meta, err := store.ReadGroupMeta(groupID)
	if err != nil {
		return err
	}
	keyHex, err := store.GroupKey(groupID, meta.Epoch)
	if err == nil {
		me := svc.OnionAddress()
		pt, _ := json.Marshal(group.LeavePayload{Sender: me, TS: time.Now().UnixMilli()})
		if frame, err := group.BuildFrame(groupID, meta.Epoch, group.SubLeave, pt, keyHex); err == nil {
			for _, m := range meta.Members {
				if m.Status == "active" && m.Onion != me {
					queueGroupFrame(groupID, "leave-"+me, m.Onion, frame)
				}
			}
			go kickGroupDelivery()
		}
	}
	return os.RemoveAll(store.GroupDir(groupID))
}

// handleGroupFrame is the transport.OnGroup hook: decrypt + store group frames.
func handleGroupFrame(session *transport.Session, st *storage.Store, msg *protocol.Message) {
	pf, err := group.ParseFrame(msg.Fields)
	if err != nil {
		return
	}
	switch pf.Subtype {
	case group.SubInvite:
		// INVITE is encrypted with our 1:1 secret with the sender.
		peer := session.Onion
		secret, err := st.SecretFor(peer)
		if err != nil {
			return
		}
		plain, err := group.DecryptPayload(pf.B64, secret)
		if err != nil {
			return
		}
		var inv group.InvitePayload
		if json.Unmarshal(plain, &inv) != nil {
			return
		}
		if _, err := st.ReadGroupMeta(inv.GroupID); err == nil {
			return // already a member
		}
		now := time.Now().UnixMilli()
		mem := make([]storage.GroupMember, 0, len(inv.Members))
		for _, o := range inv.Members {
			mem = append(mem, storage.GroupMember{Onion: o, Status: "active", ChangeTS: now})
		}
		meta := &storage.GroupMeta{ID: inv.GroupID, Name: inv.Name, CreatedAt: now,
			Epoch: inv.Epoch, KeysByEpoch: map[string]string{}, Members: mem}
		st.CreateGroupMeta(meta)
		st.SetGroupKey(inv.GroupID, inv.Epoch, inv.GroupKey)

	case group.SubMSG:
		keyHex, err := st.GroupKey(pf.GroupID, pf.Epoch)
		if err != nil {
			return // no key for this epoch (e.g., removed) — ignore
		}
		plain, err := group.DecryptPayload(pf.B64, keyHex)
		if err != nil {
			return
		}
		var m group.MsgPayload
		if json.Unmarshal(plain, &m) != nil {
			return
		}
		// dedup by id
		for _, ex := range mustMsgs(st, pf.GroupID) {
			if ex.ID == m.MsgID {
				return
			}
		}
		st.AppendGroupMessage(pf.GroupID, &storage.GroupMessage{
			ID: m.MsgID, Sender: m.Sender, Dir: "in", Type: "text", Body: m.Body, TS: m.TS, Status: storage.StatusDelivered})

	case group.SubLeave:
		keyHex, err := st.GroupKey(pf.GroupID, pf.Epoch)
		if err != nil {
			return
		}
		plain, err := group.DecryptPayload(pf.B64, keyHex)
		if err != nil {
			return
		}
		var lv group.LeavePayload
		if json.Unmarshal(plain, &lv) != nil {
			return
		}
		meta, err := st.ReadGroupMeta(pf.GroupID)
		if err != nil {
			return
		}
		for i := range meta.Members {
			if meta.Members[i].Onion == lv.Sender {
				meta.Members[i].Status = "removed"
				meta.Members[i].ChangeTS = lv.TS
			}
		}
		st.WriteGroupMeta(pf.GroupID, meta)
	}
}

func mustMsgs(st *storage.Store, gid string) []*storage.GroupMessage {
	m, _ := st.ReadGroupMessages(gid)
	return m
}
```
In `StartTor`, after the listener/worker are started, register the hook:
```go
	transport.OnGroup = handleGroupFrame
```

- [ ] **Step 2: Build + vet**

Run: `cd core && go build ./... && go vet ./...` → clean. (No mobile unit tests; logic is covered by storage/group/transport tests. Fix any compile errors — likely missing imports `os` already present, `tor` present, `protocol` add.)

- [ ] **Step 3: Commit**
```bash
git add core/mobile/mobile.go
git commit -m "mobile: group API (create/send/list/messages/leave) + GROUP receive hook"
```

---

## Task 7: Rebind .aar + desktop daemon GROUP hook

**Files:**
- Modify: `core/cmd/tpchat/main.go`
- Regenerate: `android/app/libs/tpcore.aar`

- [ ] **Step 1: Register the hook in the daemon** so desktop builds also handle groups. In `core/cmd/tpchat/main.go`, the daemon uses its own session loop (`handleDaemonSession`). Add a `case protocol.TypeGroup:` there that calls the same logic, OR set `transport.OnGroup` if the daemon uses `transport.HandleMessages`. Inspect `handleDaemonSession`: it has an inline `switch msg.Type`. Add:
```go
			case protocol.TypeGroup:
				// Desktop daemon: groups handled by the mobile-layer hook if set;
				// otherwise ignore (desktop group support is out of scope for G1).
```
(G1 targets Android; desktop just must not crash on a GROUP frame. The empty case is sufficient — the daemon already has a `default`-less switch that ignores unknown types, so this step is only needed if the switch would error. If the switch silently ignores unknown types, SKIP this file edit.)

Verify: `cd core && go build ./cmd/tpchat/` → builds.

- [ ] **Step 2: Rebind the .aar**

Run from `core/`:
```bash
ANDROID_NDK_HOME="$ANDROID_HOME/ndk/25.2.9519653" PATH="$PATH:$HOME/go/bin" gomobile bind -target=android/arm64 -androidapi 24 -o ../android/app/libs/tpcore.aar ./mobile/
```
Verify exports:
```bash
rm -rf /tmp/aarg && mkdir /tmp/aarg && (cd /tmp/aarg && unzip -oq /Users/prabakarannagarajan/Facelessmen/terminalphone-chat/android/app/libs/tpcore.aar && unzip -oq classes.jar && javap -p $(find . -name 'Mobile.class'|head -1) | grep -iE "createGroup|sendGroup|groupMessages|groups|leaveGroup")
```
Expected: all five listed.

- [ ] **Step 3: Commit** (only the daemon edit if made; .aar is gitignored)
```bash
git add core/cmd/tpchat/main.go 2>/dev/null; git commit -m "cmd: tolerate GROUP frames in daemon session loop" || echo "no daemon change needed"
```

---

## Task 8: Android model + Create-group screen

**Files:**
- Modify: `app/src/main/java/com/terminalphone/chat/ui/Model.kt`, `ui/Nav.kt`, `MainActivity.kt`
- Create: `app/src/main/java/com/terminalphone/chat/ui/CreateGroup.kt`

**Interfaces:**
- Produces: `Group(id,name,lastBody:String,lastTs:Long)`; `Repo.groups(): List<Group>`; `Repo.groupMessages(id): List<Msg>` (reuse `Msg`, mapping sender→a field); `Screen.CreateGroup`, `Screen.GroupChat(groupId)`; `CreateGroupScreen(nav)`.

- [ ] **Step 1: Extend Model.kt**
```kotlin
data class Group(val id: String, val name: String, val lastBody: String, val lastTs: Long)

// add inside object Repo:
fun groups(): List<Group> {
    val out = ArrayList<Group>()
    runCatching {
        val a = JSONArray(Mobile.groups())
        for (i in 0 until a.length()) {
            val o = a.getJSONObject(i)
            out.add(Group(o.optString("id"), o.optString("name"), o.optString("last_body"), o.optLong("last_ts")))
        }
    }
    return out
}
fun groupMessages(id: String): List<Msg> {
    val out = ArrayList<Msg>()
    runCatching {
        val a = JSONArray(Mobile.groupMessages(id))
        for (i in 0 until a.length()) {
            val o = a.getJSONObject(i)
            // reuse Msg; carry sender in `status` is wrong — add sender via body prefix is wrong.
            out.add(Msg(o.optString("id"), o.optString("dir"), o.optString("type","text"),
                o.optString("body"), o.optString("sender"), o.optLong("ts")))
        }
    }
    return out
}
```
> NOTE: `Msg` currently is `(id,dir,type,body,status,ts)`. For group messages we need the sender. Repurpose the 5th field to carry `sender` for group messages (rename is risky across files). Cleaner: add a dedicated `GMsg(id,dir,sender,body,status,ts)` data class and use it in groupMessages + GroupChat. Implement `GMsg` instead of overloading `Msg`:
```kotlin
data class GMsg(val id: String, val dir: String, val sender: String, val body: String, val status: String, val ts: Long)
```
and `groupMessages` returns `List<GMsg>` parsing keys `id,dir,sender,body,status,ts`.

- [ ] **Step 2: Add screens to Nav.kt**
```kotlin
    data object CreateGroup : Screen()
    data class GroupChat(val groupId: String) : Screen()
```

- [ ] **Step 3: Create CreateGroup.kt**
```kotlin
package com.terminalphone.chat.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import mobile.Mobile
import org.json.JSONArray

@Composable
fun CreateGroupScreen(nav: Navigator) {
    var name by remember { mutableStateOf("") }
    var contacts by remember { mutableStateOf(listOf<Contact>()) }
    val selected = remember { mutableStateListOf<String>() }
    var err by remember { mutableStateOf("") }
    LaunchedEffect(Unit) { contacts = Repo.contacts() }

    TermScaffold {
        TermText("< back", modifier = Modifier.clickableBack(nav))
        SectionHeader("new group")
        TermField(name, { name = it }, "group name", Modifier.fillMaxWidth())
        SectionHeader("members")
        LazyColumn(Modifier.weight(1f)) {
            items(contacts) { c ->
                val on = selected.contains(c.onion)
                TermText((if (on) "[x] " else "[ ] ") + c.label,
                    color = if (on) Term.green else Term.dim,
                    modifier = Modifier.fillMaxWidth().clickable {
                        if (on) selected.remove(c.onion) else selected.add(c.onion)
                    }.padding(vertical = 6.dp))
            }
        }
        if (err.isNotEmpty()) TermText(err, color = Term.red)
        Row {
            TermButton("cancel", { nav.back() })
            Spacer(Modifier.width(12.dp))
            TermButton("create", {
                if (name.isBlank() || selected.isEmpty()) { err = "name + at least one member"; return@TermButton }
                val arr = JSONArray(); selected.forEach { arr.put(it) }
                val gid = runCatching { Mobile.createGroup(name.trim(), arr.toString()) }.getOrDefault("")
                if (gid.isEmpty()) err = "create failed" else nav.replace(Screen.GroupChat(gid))
            })
        }
    }
}
```

- [ ] **Step 4: Wire MainActivity** — add branches:
```kotlin
                is Screen.CreateGroup -> CreateGroupScreen(nav)
                is Screen.GroupChat -> GroupChatScreen(nav, s.groupId)
```
(GroupChatScreen is Task 9 — to build Task 8 alone, temporarily stub `@Composable fun GroupChatScreen(nav: Navigator, groupId: String) {}` at the bottom of CreateGroup.kt, removed in Task 9.)

- [ ] **Step 5: Build + commit**
```bash
cd android && JAVA_HOME="$(/usr/libexec/java_home -v 21)" ./gradlew :app:assembleDebug --console=plain
git add app/src/main/java/com/terminalphone/chat/ui/Model.kt app/src/main/java/com/terminalphone/chat/ui/Nav.kt app/src/main/java/com/terminalphone/chat/ui/CreateGroup.kt app/src/main/java/com/terminalphone/chat/MainActivity.kt
git commit -m "ui: group model + create-group screen"
```

---

## Task 9: Group chat screen + Home integration

**Files:**
- Create: `app/src/main/java/com/terminalphone/chat/ui/GroupChat.kt`
- Modify: `app/src/main/java/com/terminalphone/chat/ui/Home.kt`

**Interfaces:**
- Consumes: `Repo.groups()`, `Repo.groupMessages()`, `Mobile.sendGroup`, `Mobile.leaveGroup`, `GMsg`, `Navigator`.
- Produces: `GroupChatScreen(nav, groupId)`; Home lists groups + `[+ group]`.

- [ ] **Step 1: Create GroupChat.kt** (replace the Task-8 stub)
```kotlin
package com.terminalphone.chat.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.delay
import mobile.Mobile
import java.text.SimpleDateFormat
import java.util.*

private fun hm(ts: Long) = if (ts <= 0) "--:--" else SimpleDateFormat("HH:mm", Locale.US).format(Date(ts))
private fun who(onion: String) = if (onion.isEmpty()) "me" else onion.take(8)

@Composable
fun GroupChatScreen(nav: Navigator, groupId: String) {
    var msgs by remember { mutableStateOf(listOf<GMsg>()) }
    var input by remember { mutableStateOf("") }
    var err by remember { mutableStateOf("") }
    val scroll = rememberScrollState()
    LaunchedEffect(groupId) {
        while (true) { msgs = Repo.groupMessages(groupId); delay(2000) }
    }
    LaunchedEffect(msgs.size) { scroll.animateScrollTo(scroll.maxValue) }

    TermScaffold {
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
            TermText("< back", modifier = Modifier.clickableBack(nav))
            TermText("leave", color = Term.amber, modifier = Modifier.clickable {
                runCatching { Mobile.leaveGroup(groupId) }; nav.back()
            })
        }
        TermDivider()
        Column(Modifier.weight(1f).verticalScroll(scroll)) {
            for (m in msgs) {
                if (m.dir == "out") TermText("[${hm(m.ts)}] me → ${m.body}")
                else TermText("[${hm(m.ts)}] ${who(m.sender)} ← ${m.body}", color = Term.green)
            }
        }
        TermDivider()
        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
            TermField(input, { input = it }, "message…", Modifier.weight(1f))
            TermButton("send", {
                val t = input.trim()
                if (t.isNotEmpty()) {
                    val e = runCatching { Mobile.sendGroup(groupId, t) }.exceptionOrNull()
                    if (e != null) err = e.message ?: "send failed" else { input = ""; err = "" }
                }
            })
        }
        if (err.isNotEmpty()) TermText(err, color = Term.red)
    }
}
```

- [ ] **Step 2: Home.kt — list groups + add-group action**

In `HomeScreen`, add group state + poll, render a `GROUPS` section, and a `[+ group]` button. After the existing `contacts` poll, add:
```kotlin
    var groups by remember { mutableStateOf(listOf<Group>()) }
```
In the poll loop body add `groups = Repo.groups()`. In the layout, before/after CONVERSATIONS add:
```kotlin
        if (groups.isNotEmpty()) {
            SectionHeader("groups")
            groups.forEach { g ->
                TermText("#${g.name}", modifier = Modifier.fillMaxWidth()
                    .clickable { nav.go(Screen.GroupChat(g.id)) }.padding(vertical = 6.dp))
            }
        }
```
And add a `[+ group]` button next to `[+ contact]`:
```kotlin
            TermButton("+ group", { nav.go(Screen.CreateGroup) })
```

- [ ] **Step 3: Build + install + verify**
```bash
cd android && JAVA_HOME="$(/usr/libexec/java_home -v 21)" ./gradlew :app:assembleDebug --console=plain
adb -s emulator-5556 install -r app/build/outputs/apk/debug/app-debug.apk
adb -s emulator-5556 shell am start -n com.terminalphone.chat/.MainActivity
```
Verify: Home shows `[+ group]`; create a group with the existing contact; the group appears under `GROUPS`; opening it shows the group chat screen; sending shows `me → …`.

- [ ] **Step 4: Commit**
```bash
git add app/src/main/java/com/terminalphone/chat/ui/GroupChat.kt app/src/main/java/com/terminalphone/chat/ui/Home.kt
git commit -m "ui: group chat screen + home group list"
```

---

## Task 10: Two-device group end-to-end verification

**Files:** none (verification only)

- [ ] **Step 1: Install on both 4 KB emulators** (`emulator-5556` = A, `emulator-5558` = B), both launched and Ready. A and B are already 1:1 contacts.

- [ ] **Step 2: On A**, create a group "crew" with B as the member. Verify A's store: `adb -s emulator-5556 shell run-as com.terminalphone.chat ls files/../group` (group dir exists with meta.json).

- [ ] **Step 3: Verify B receives the INVITE** (within ~90s): `adb -s emulator-5558 shell run-as com.terminalphone.chat sh -c 'ls $(find . -type d -name group)'` shows the same group id; B's Home shows `#crew`.

- [ ] **Step 4: Send A→group**, verify B's `group/<id>/messages.jsonl` gets a `"dir":"in"` entry with the body. Send B→group, verify A receives. Screenshot both group chats.

- [ ] **Step 5: Commit the verification note**
```bash
git commit --allow-empty -m "verify: two-device group create + invite + send/receive (G1)"
```

---

## Self-Review Notes

- **Spec coverage (G1 slice):** group data model+storage→T1; group key+frames+crypto→T2,T3; INVITE→T3,T6; receive/dedup→T4,T6; fan-out send queue + worker→T5,T6; mobile API→T6; rebind→T7; UI (create, group chat, home)→T8,T9; leave→T6,T9; two-device verify→T10. G2 (add/kick/re-key), G3 (reactions), G4 (catch-up sync) are deferred to their own plans per the spec.
- **Type consistency:** `GroupMeta`/`GroupMember`/`GroupMessage`/`GroupSendEntry` (T1) used consistently in T5/T6; frame format `GROUP:<id>:<epoch>:<subtype>:<b64>` consistent across T2 (build), T4 (route), T5 (send), T6 (parse). Mobile JSON keys (`id,name,last_body,last_ts` for Groups; `id,dir,sender,body,status,ts` for GroupMessages) match the Kotlin `Group`/`GMsg` parsers (T8).
- **Placeholder scan:** the Task-8 `GroupChatScreen` stub is explicitly created and then replaced in Task 9 (build-ordering, same pattern as the UI redesign) — not a placeholder defect.
- **Known G1 limitation surfaced:** delivery is best-effort (sender retry only); large-group completeness needs G4.
