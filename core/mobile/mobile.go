// Package mobile provides a gomobile-compatible API surface for the core.
// Exported functions use only basic types: string, int, bool, []byte, error.
package mobile

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/terminalphone-chat/core/group"
	"github.com/terminalphone-chat/core/protocol"
	"github.com/terminalphone-chat/core/queue"
	"github.com/terminalphone-chat/core/storage"
	"github.com/terminalphone-chat/core/tor"
	"github.com/terminalphone-chat/core/transport"
)

const defaultCipher = "aes-256-cbc"

// maxTextBytes is the raw text size limit (spec: 4 KB).
const maxTextBytes = 4096

var (
	mu        sync.Mutex
	svc       *tor.Service
	store     *storage.Store
	dialer    *transport.Dialer
	ln        *transport.Listener
	svcCtx    context.Context
	svcCancel context.CancelFunc
	status    string
	dataDir   string // set by Init, used by StartTor
	torPath   string // path to the bundled tor binary (set by SetTorPath)
)

// SetTorPath tells the core where the bundled tor binary lives
// (nativeLibraryDir/libtor.so on Android). Call before StartTor.
func SetTorPath(path string) {
	mu.Lock()
	torPath = path
	mu.Unlock()
}

func setStatus(s string) {
	mu.Lock()
	status = s
	mu.Unlock()
	log.Printf("status: %s", s)
}

// Init initialises the core with the given data directory.
// Must be called once before any other functions.
func Init(appDataDir string) error {
	mu.Lock()
	defer mu.Unlock()

	dataDir = appDataDir
	redirectLogsToLogcat() // route Go logs to Android logcat

	// We already hold mu here; setStatus() would re-lock and deadlock (mutex is
	// not reentrant), so set status inline.
	status = "Initialising..."
	log.Printf("status: Initialising...")

	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}

	var err error
	store, err = storage.NewStore(dataDir)
	if err != nil {
		return fmt.Errorf("storage: %w", err)
	}

	log.Printf("Init complete: dataDir=%s", dataDir)
	return nil
}

// StartTor boots Tor and publishes the onion service. Blocks until ready or error.
func StartTor() error {
	mu.Lock()
	if svc != nil {
		mu.Unlock()
		return fmt.Errorf("Tor already running")
	}
	mu.Unlock()

	setStatus("Starting Tor...")

	torData := dataDir + "/tor"
	if dataDir == "" {
		return fmt.Errorf("Init must be called before StartTor")
	}

	log.Printf("Starting Tor: dataDir=%s", dataDir)
	log.Printf("Tor data directory: %s", torData)

	ctx := context.Background()

	var err error
	svc, err = tor.Start(ctx, &tor.StartConfig{
		DataDir:     torData,
		IdentityDir: dataDir + "/identity",
		TorPath:     torPath,
	})
	if err != nil {
		setStatus(fmt.Sprintf("Tor error: %v", err))
		return fmt.Errorf("tor start: %w", err)
	}

	// Start the messaging services: incoming listener + outgoing retry worker.
	myOnion := svc.OnionID()
	svcCtx, svcCancel = context.WithCancel(context.Background())

	ln, err = transport.StartListener(svc, tor.DefaultListenPort, myOnion, defaultCipher, "")
	if err != nil {
		setStatus(fmt.Sprintf("Listener error: %v", err))
		return fmt.Errorf("listener: %w", err)
	}
	dialer = transport.NewDialer(svc, myOnion, defaultCipher)
	go queue.NewWorker(store, dialer).Run(svcCtx)
	go acceptLoop()
	transport.OnGroup = handleGroupFrame
	queue.BuildDigestFrame = buildDigestFrame

	setStatus("Ready")
	log.Printf("Onion: %s", svc.OnionAddress())

	return nil
}

// acceptLoop handles incoming sessions until the service context is cancelled.
func acceptLoop() {
	for {
		session, err := ln.Accept(svcCtx)
		if err != nil {
			if svcCtx.Err() != nil {
				return
			}
			continue
		}
		go func(s *transport.Session) {
			peer := s.Onion
			if peer == "" {
				peer = "unknown"
			}
			store.InitConv(peer, nil)
			secret, secErr := store.SecretFor(peer)
			if secErr != nil {
				log.Printf("no secret for %s, dropping session", peer)
				s.Close()
				return
			}
			transport.HandleMessages(s, store, secret, 30*time.Minute, nil)
			s.Close()
		}(session)
	}
}

// AddContact stores a peer onion and its shared secret.
func AddContact(onion, secret string) error {
	mu.Lock()
	defer mu.Unlock()
	if store == nil {
		return fmt.Errorf("Init must be called first")
	}
	if err := store.InitConv(onion, &storage.ConversationMeta{CreatedAt: time.Now().UnixMilli()}); err != nil {
		return fmt.Errorf("add contact: %w", err)
	}
	return store.SetSecret(onion, secret)
}

// Send queues a text message and attempts immediate delivery; the retry worker
// covers the peer-offline case. Returns an error only on local/validation failure.
func Send(onion, text string) error {
	if store == nil || svc == nil {
		return fmt.Errorf("not started")
	}
	if len(text) > maxTextBytes {
		return fmt.Errorf("message too long (%d > %d bytes)", len(text), maxTextBytes)
	}
	secret, err := store.SecretFor(onion)
	if err != nil {
		return fmt.Errorf("no shared secret for %s — add the contact first", onion)
	}

	msg := &storage.Message{
		ID:     storage.GenerateMsgID(svc.OnionID()),
		Dir:    "out",
		Type:   "text",
		Body:   text,
		TS:     time.Now().UnixMilli(),
		Status: storage.StatusPending,
	}
	store.InitConv(onion, nil)
	store.AppendMessage(onion, msg)
	store.AppendQueue(onion, msg)

	// Best-effort immediate delivery via SYNC (deduped); worker retries on failure.
	go func() {
		session, err := dialer.Dial(svcCtx, tor.DialAddr(onion), secret)
		if err != nil {
			return
		}
		defer session.Close()
		queue.SyncQueue(session, store, onion)
	}()
	return nil
}

// maxImageBytes is the encoded-image size cap (spec: 2 MiB WebP).
const maxImageBytes = 2 << 20

// SendImage stores an already-encoded WebP image and queues it for 1:1 delivery
// as an encrypted IMAGE frame. Returns only local/validation errors.
func SendImage(onion string, webp []byte) error {
	if store == nil || svc == nil {
		return fmt.Errorf("not started")
	}
	if len(webp) == 0 {
		return fmt.Errorf("empty image")
	}
	if len(webp) > maxImageBytes {
		return fmt.Errorf("image too large (%d > %d bytes)", len(webp), maxImageBytes)
	}
	secret, err := store.SecretFor(onion)
	if err != nil {
		return fmt.Errorf("no shared secret for %s — add the contact first", onion)
	}
	msgID := storage.GenerateMsgID(svc.OnionID())
	path, err := store.WriteMediaFile(onion, msgID, storage.FileTypeImage, webp)
	if err != nil {
		return fmt.Errorf("store image: %w", err)
	}
	msg := &storage.Message{
		ID: msgID, Dir: "out", Type: "image", File: path,
		TS: time.Now().UnixMilli(), Status: storage.StatusPending,
	}
	store.InitConv(onion, nil)
	store.AppendMessage(onion, msg)
	store.AppendQueue(onion, msg)

	// Best-effort immediate delivery; the retry worker covers offline peers.
	go func() {
		session, derr := dialer.Dial(svcCtx, tor.DialAddr(onion), secret)
		if derr != nil {
			return
		}
		defer session.Close()
		queue.SyncQueue(session, store, onion)
	}()
	return nil
}

// ImagePath returns the absolute path to a stored image for a message, or "" if
// it does not exist (so the UI can show a placeholder). Used by Coil.
func ImagePath(onion, msgID string) string {
	if store == nil {
		return ""
	}
	p := store.FilePath(onion, msgID, storage.FileTypeImage)
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
}

// Contacts returns conversation summaries as a JSON array of ConvSummary.
func Contacts() string {
	if store == nil {
		return "[]"
	}
	sums, _ := store.ListConversationSummaries()
	b, _ := json.Marshal(sums)
	return string(b)
}

// SetNickname sets a contact's display name.
func SetNickname(onion, name string) error {
	if store == nil {
		return fmt.Errorf("not initialised")
	}
	return store.SetDisplayName(onion, name)
}

// MarkRead marks a conversation's incoming messages as read.
func MarkRead(onion string) error {
	if store == nil {
		return fmt.Errorf("not initialised")
	}
	return store.SetLastRead(onion)
}

// Messages returns the message log for a conversation as a JSON array.
func Messages(onion string) string {
	if store == nil {
		return "[]"
	}
	msgs, _ := store.ReadMessages(onion)
	b, _ := json.Marshal(msgs)
	return string(b)
}

// MyOnion returns this device's .onion address. Empty until StartTor completes.
func MyOnion() string {
	mu.Lock()
	defer mu.Unlock()
	if svc == nil {
		return ""
	}
	return svc.OnionAddress()
}

// Status returns the current status string for display.
func Status() string {
	mu.Lock()
	defer mu.Unlock()
	return status
}

// Stop shuts down Tor cleanly.
func Stop() error {
	mu.Lock()
	defer mu.Unlock()
	if svc == nil {
		return nil
	}
	status = "Stopping..." // mu already held; setStatus would re-lock and deadlock
	log.Printf("status: Stopping...")
	if svcCancel != nil {
		svcCancel()
	}
	if ln != nil {
		ln.Close()
		ln = nil
	}
	err := svc.Stop()
	svc = nil
	if err != nil {
		return fmt.Errorf("tor stop: %w", err)
	}
	status = "Stopped"
	log.Printf("status: Stopped")
	return nil
}

// ClearConversation deletes a conversation's messages and queue (keeps contact).
func ClearConversation(onion string) error {
	if store == nil {
		return fmt.Errorf("not initialised")
	}
	return store.ClearMessages(onion)
}

// RotateIdentity destroys the current onion identity and starts a new one.
// The peer must be re-informed of the new address out-of-band.
func RotateIdentity() error {
	if dataDir == "" {
		return fmt.Errorf("not initialised")
	}
	_ = Stop()
	if err := os.RemoveAll(dataDir + "/identity"); err != nil {
		return fmt.Errorf("remove identity: %w", err)
	}
	if err := os.RemoveAll(dataDir + "/tor"); err != nil {
		return fmt.Errorf("remove tor data: %w", err)
	}
	return StartTor()
}

// ── Group API ────────────────────────────────────────────────────────────────

// withOnionSuffix normalizes an onion to the ".onion" form used in group meta.
// session.Onion (handshake PeerID) is the bare id; stored members carry the
// suffix. Compare in normalized form so membership gates don't silently fail.
func withOnionSuffix(o string) string {
	if o != "" && !strings.HasSuffix(o, ".onion") {
		return o + ".onion"
	}
	return o
}

// isActiveMember reports whether onion is an active member of meta.
func isActiveMember(meta *storage.GroupMeta, onion string) bool {
	onion = withOnionSuffix(onion)
	for _, m := range meta.Members {
		if withOnionSuffix(m.Onion) == onion && m.Status == "active" {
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
	meta.Epoch = newEpoch
	if err := store.WriteGroupMeta(groupID, meta); err != nil { // membership + new epoch
		return err
	}
	if err := store.SetGroupKey(groupID, newEpoch, newKey); err != nil { // adds key — MUST be last write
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

func newGroupID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// CreateGroup creates a group, generates its epoch-0 key, and INVITEs each
// member (each invite encrypted with that member's 1:1 secret).
// memberOnionsJSON is a JSON array of contact onions.
// Returns the new group_id, or "" on any error.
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
	meta := &storage.GroupMeta{
		ID: gid, Name: name, CreatedAt: now, Epoch: 0,
		KeysByEpoch: map[string]string{}, Members: gm,
	}
	if err := store.CreateGroupMeta(meta); err != nil {
		return ""
	}
	if err := store.SetGroupKey(gid, 0, keyHex); err != nil {
		os.RemoveAll(store.GroupDir(gid))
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
			continue // not a contact — cannot invite securely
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
	// Store own copy.
	store.AppendGroupMessage(groupID, &storage.GroupMessage{
		ID: msgID, Sender: me, Dir: "out", Type: "text", Body: text,
		TS: now, Status: storage.StatusSent,
	})
	// Fan out to active members except self.
	for _, m := range meta.Members {
		if m.Status != "active" || m.Onion == me {
			continue
		}
		queueGroupFrame(groupID, msgID, m.Onion, frame)
	}
	go kickGroupDelivery()
	return nil
}

// queueGroupFrame appends one (msgID->target) pending delivery entry.
func queueGroupFrame(groupID, msgID, target, frame string) {
	if err := store.AppendGroupSend(groupID, &storage.GroupSendEntry{MsgID: msgID, Target: target, Frame: frame}); err != nil {
		log.Printf("group %s: queue send to %s failed: %v", groupID, target, err)
	}
}

// kickGroupDelivery attempts immediate delivery of pending group sends.
// The retry worker covers the peer-offline case. Best-effort.
func kickGroupDelivery() {
	groups, _ := store.ListGroups()
	for _, gid := range groups {
		sends, _ := store.ReadGroupSends(gid)
		for _, e := range sends {
			secret := firstSecret(e.Target)
			session, err := dialer.Dial(svcCtx, tor.DialAddr(e.Target), secret)
			if err != nil {
				continue
			}
			// Frame stored as "GROUP:<rest>"; strip prefix to build protocol message.
			const prefix = "GROUP:"
			payload := e.Frame
			if len(payload) > len(prefix) && payload[:len(prefix)] == prefix {
				payload = payload[len(prefix):]
			}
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
		}
	}
}

func firstSecret(onion string) string {
	if s, err := store.SecretFor(onion); err == nil {
		return s
	}
	return ""
}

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

	if err := store.AppendReaction(groupID, &storage.ReactionEntry{
		Target: targetMsgID, Sender: me, Emoji: emoji, On: on, TS: now}); err != nil {
		return err
	}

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
	for key, e := range latest {
		if !e.On {
			continue
		}
		id := key.target + "\x00" + key.emoji
		a, ok := byTE[id]
		if !ok {
			a = &ag{Target: key.target, Emoji: key.emoji}
			byTE[id] = a
		}
		a.Count++
		if key.sender == me {
			a.Mine = true
		}
	}
	out := make([]*ag, 0, len(byTE))
	for _, a := range byTE {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Target != out[j].Target {
			return out[i].Target < out[j].Target
		}
		return out[i].Emoji < out[j].Emoji
	})
	b, _ := json.Marshal(out)
	return string(b)
}

// GroupMessages returns a group's message log as a JSON array.
func GroupMessages(groupID string) string {
	if store == nil {
		return "[]"
	}
	msgs, _ := store.ReadGroupMessages(groupID)
	b, _ := json.Marshal(msgs)
	return string(b)
}

// Groups returns group summaries as a JSON array of {id,name,last_body,last_ts}.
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

// LeaveGroup broadcasts a LEAVE frame to all active members and removes
// the local group directory.
func LeaveGroup(groupID string) error {
	if store == nil || svc == nil {
		return fmt.Errorf("not started")
	}
	meta, err := store.ReadGroupMeta(groupID)
	if err != nil {
		return err
	}
	keyHex, kerr := store.GroupKey(groupID, meta.Epoch)
	if kerr == nil {
		me := svc.OnionAddress()
		pt, _ := json.Marshal(group.LeavePayload{Sender: me, TS: time.Now().UnixMilli()})
		if frame, ferr := group.BuildFrame(groupID, meta.Epoch, group.SubLeave, pt, keyHex); ferr == nil {
			body := frame[len("GROUP:"):]
			var wg sync.WaitGroup
			for _, m := range meta.Members {
				if m.Status != "active" || m.Onion == me {
					continue
				}
				wg.Add(1)
				go func(onion string) {
					defer wg.Done()
					ctx, cancel := context.WithTimeout(svcCtx, 8*time.Second)
					defer cancel()
					if session, derr := dialer.Dial(ctx, tor.DialAddr(onion), firstSecret(onion)); derr == nil {
						session.WriteMessage(protocol.NewMessage(protocol.TypeGroup, body))
						session.Close()
					}
				}(m.Onion)
			}
			done := make(chan struct{})
			go func() { wg.Wait(); close(done) }()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
			}
		}
	}
	return os.RemoveAll(store.GroupDir(groupID))
}

// handleGroupFrame is the transport.OnGroup hook: decrypt and store GROUP frames.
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
			return // already a member — ignore duplicate invite
		}
		now := time.Now().UnixMilli()
		mem := make([]storage.GroupMember, 0, len(inv.Members))
		for _, o := range inv.Members {
			mem = append(mem, storage.GroupMember{Onion: o, Status: "active", ChangeTS: now})
		}
		groupMeta := &storage.GroupMeta{
			ID: inv.GroupID, Name: inv.Name, CreatedAt: now,
			Epoch: inv.Epoch, KeysByEpoch: map[string]string{}, Members: mem,
		}
		if err := st.CreateGroupMeta(groupMeta); err != nil {
			return
		}
		st.SetGroupKey(inv.GroupID, inv.Epoch, inv.GroupKey)

	case group.SubMSG:
		// MSG is encrypted with the epoch group key.
		keyHex, err := st.GroupKey(pf.GroupID, pf.Epoch)
		if err != nil {
			return // no key for this epoch — ignore
		}
		plain, err := group.DecryptPayload(pf.B64, keyHex)
		if err != nil {
			return
		}
		var m group.MsgPayload
		if json.Unmarshal(plain, &m) != nil {
			return
		}
		// Drop messages from non-active-members (guards against kicked members replaying old keys).
		gmeta, gerr := st.ReadGroupMeta(pf.GroupID)
		if gerr != nil || !isActiveMember(gmeta, m.Sender) {
			return // ignore messages from non-active-members
		}
		// Dedup by message id.
		existing, _ := st.ReadGroupMessages(pf.GroupID)
		for _, ex := range existing {
			if ex.ID == m.MsgID {
				return
			}
		}
		st.AppendGroupMessage(pf.GroupID, &storage.GroupMessage{
			ID: m.MsgID, Sender: m.Sender, Dir: "in", Type: "text",
			Body: m.Body, TS: m.TS, Status: storage.StatusDelivered,
		})

	case group.SubLeave:
		// LEAVE is encrypted with the epoch group key.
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
		groupMeta, err := st.ReadGroupMeta(pf.GroupID)
		if err != nil {
			return
		}
		for i := range groupMeta.Members {
			if groupMeta.Members[i].Onion == lv.Sender {
				groupMeta.Members[i].Status = "removed"
				groupMeta.Members[i].ChangeTS = lv.TS
			}
		}
		st.WriteGroupMeta(pf.GroupID, groupMeta)

	case group.SubAdd:
		// ADD is encrypted with the epoch group key.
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

	case group.SubRemove:
		// REMOVE is encrypted with the old epoch group key (so target can read it too).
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
		if !isActiveMember(meta, session.Onion) {
			return // only an active member may hand us a new key
		}
		if kp.Epoch > meta.Epoch {
			meta.Epoch = kp.Epoch
		}
		listed := map[string]bool{}
		for _, o := range kp.Members {
			listed[o] = true
			meta.ApplyMember(o, "active", "", kp.TS)
		}
		me := svc.OnionAddress()
		for i := range meta.Members {
			if !listed[meta.Members[i].Onion] && meta.Members[i].Onion != me {
				meta.ApplyMember(meta.Members[i].Onion, "removed", "", kp.TS)
			}
		}
		if err := st.WriteGroupMeta(kp.GroupID, meta); err != nil { // membership + epoch
			return
		}
		st.SetGroupKey(kp.GroupID, kp.Epoch, kp.GroupKey) // key — MUST be last write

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
		if dp.GroupID != pf.GroupID {
			return // digest must be for the frame's group
		}
		meta, err := st.ReadGroupMeta(dp.GroupID)
		if err != nil {
			return
		}
		if !isActiveMember(meta, session.Onion) {
			return // only an existing active member may sync/merge membership
		}
		// LWW-merge the dialer's member list into ours.
		me := svc.OnionAddress()
		for _, dm := range dp.Members {
			if withOnionSuffix(dm.Onion) == withOnionSuffix(me) {
				continue // never let a peer's digest evict us; only an explicit REMOVE drops the group
			}
			meta.ApplyMember(dm.Onion, dm.Status, dm.AddedBy, dm.ChangeTS)
		}
		if err := st.WriteGroupMeta(dp.GroupID, meta); err != nil {
			return
		}
		// No-backfill floor + active gate for the dialer, from the merged list.
		var joinTS int64
		peerActive := false
		dialerN := withOnionSuffix(dialer)
		for _, m := range meta.Members {
			if withOnionSuffix(m.Onion) == dialerN {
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
			myReacts = append(myReacts, group.DigestReact{Target: r.Target, Sender: r.Sender, Emoji: r.Emoji, On: r.On, TS: r.TS})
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
			rp := group.ReactPayload{Sender: r.Sender, TargetMsgID: r.Target, Emoji: r.Emoji, On: r.On, TS: r.TS}
			if pt, e := json.Marshal(rp); e == nil {
				if frame, e2 := group.BuildFrame(dp.GroupID, meta.Epoch, group.SubReact, pt, keyHex); e2 == nil {
					queueGroupFrame(dp.GroupID, fmt.Sprintf("g4react-%s-%s-%d-%s", r.Target, r.Emoji, r.TS, dialer), dialer, frame)
				}
			}
		}
		go kickGroupDelivery()
	}
}
