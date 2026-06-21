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

// groupRoot returns the parent directory for all group subdirectories.
// s.root is $dataDir/conv/, so group goes to $dataDir/group/.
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
	if _, err := os.Stat(filepath.Join(dir, "meta.json")); err == nil {
		return nil // already exists — don't overwrite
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
// Reuses the existing appendJSONL helper from storage.go.
func (s *Store) AppendGroupMessage(id string, m *GroupMessage) error {
	dir := s.GroupDir(id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	p := filepath.Join(dir, "messages.jsonl")
	return appendJSONL(p, p+".lock", m)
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
// Reuses the existing appendJSONL helper from storage.go.
func (s *Store) AppendGroupSend(id string, e *GroupSendEntry) error {
	dir := s.GroupDir(id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	p := filepath.Join(dir, "queue.jsonl")
	return appendJSONL(p, p+".lock", e)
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

// RemoveGroupSend removes the (msgID, target) delivery entry by rewriting the queue.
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
	defer syscall.Flock(int(lf.Fd()), syscall.LOCK_UN) //nolint:errcheck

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
		b, err := json.Marshal(e)
		if err != nil {
			f.Close()
			os.Remove(tmp)
			return err
		}
		if _, err := f.Write(append(b, '\n')); err != nil {
			f.Close()
			os.Remove(tmp)
			return err
		}
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	f.Close()
	return os.Rename(tmp, p)
}
