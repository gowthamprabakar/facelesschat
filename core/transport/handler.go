package transport

import (
	"encoding/base64"
	"fmt"
	"io"
	"time"

	"github.com/terminalphone-chat/core/crypto"
	"github.com/terminalphone-chat/core/protocol"
	"github.com/terminalphone-chat/core/storage"
)

// GroupHandler processes an incoming GROUP frame. Set by the mobile/daemon layer,
// which holds per-peer secrets and group storage. nil = groups disabled.
type GroupHandler func(session *Session, store *storage.Store, msg *protocol.Message)

// OnGroup, if set, is invoked for every received GROUP frame.
var OnGroup GroupHandler

// MaxTextB64 is the base64 ceiling for a 4 KB text payload (incl. OpenSSL salt
// header). Text MSG/SYNC larger than this is REJECTed.
const MaxTextB64 = 5500

// MaxImageBytes is the raw image size cap (spec: 2 MiB). MaxImageB64 bounds the
// base64-encoded IMAGE payload (base64 ~1.34x + OpenSSL salt header).
const MaxImageBytes = 2 << 20
const MaxImageB64 = 3_000_000

// HandleMessages runs the receive loop for an established session: it processes
// MSG, SYNC, ACK, REJECT and PING, persisting incoming messages (deduplicated
// by msg_id for SYNC) and updating outgoing status on ACK/REJECT. onRecv, if
// non-nil, is called for every stored/updated message so a UI can react.
// Blocks until the connection closes or an idle period of `idle` elapses.
//
// This is the canonical session handler. cmd/tpchat's daemon and TUI predate it
// and keep their own copies (proven over Tor); migrate them here when touched.
func HandleMessages(session *Session, store *storage.Store, secret string, idle time.Duration, onRecv func(*storage.Message)) error {
	peerOnion := session.Onion
	if peerOnion == "" {
		peerOnion = "unknown"
	}

	for {
		session.SetReadDeadline(time.Now().Add(idle))
		msg, err := session.Recv()
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}

		switch msg.Type {
		case protocol.TypeMSG:
			// Live message: sender assigns no id, so the receiver generates one.
			if len(msg.Payload) > MaxTextB64 {
				session.WriteMessage(protocol.NewMessage(protocol.TypeReject, "unknown:size_exceeded"))
				continue
			}
			plain, ok := decode(msg.Payload, secret)
			if !ok {
				continue
			}
			now := time.Now().UnixMilli()
			stored := &storage.Message{
				ID: fmt.Sprintf("%x", time.Now().UnixNano()), Dir: "in", Type: "text",
				Body: string(plain), TS: now, Status: storage.StatusDelivered,
			}
			store.AppendMessage(peerOnion, stored)
			session.SendAck(stored.ID)
			notify(onRecv, stored)

		case protocol.TypeSync:
			// SYNC:<id>:<type>:<ts>:<b64> — offline-delivered, deduped by id.
			f := msg.Fields
			if len(f) < 4 {
				continue
			}
			syncID, syncType := f[0], f[1]
			var syncTS int64
			fmt.Sscanf(f[2], "%d", &syncTS)

			if syncType == "text" && len(f[3]) > MaxTextB64 {
				session.WriteMessage(protocol.NewMessage(protocol.TypeReject,
					fmt.Sprintf("%s:%s", syncID, "size_exceeded")))
				continue
			}

			if isDup(store, peerOnion, syncID) {
				session.SendAck(syncID)
				continue
			}

			plain, ok := decode(f[3], secret)
			if !ok {
				continue
			}
			stored := &storage.Message{
				ID: syncID, Dir: "in", Type: syncType, TS: syncTS,
				Status: storage.StatusDelivered,
			}
			if syncType == "text" {
				stored.Body = string(plain)
			}
			store.AppendMessage(peerOnion, stored)
			session.SendAck(stored.ID)
			notify(onRecv, stored)

		case protocol.TypeImage:
			// IMAGE:<msgID>:<b64> — sender-assigned id, deduped by id.
			f := msg.Fields
			if len(f) < 2 {
				continue
			}
			imgID := f[0]
			if len(f[1]) > MaxImageB64 {
				session.WriteMessage(protocol.NewMessage(protocol.TypeReject,
					fmt.Sprintf("%s:%s", imgID, "size_exceeded")))
				continue
			}
			if isDup(store, peerOnion, imgID) {
				session.SendAck(imgID)
				continue
			}
			plain, ok := decode(f[1], secret)
			if !ok {
				continue
			}
			path, werr := store.WriteMediaFile(peerOnion, imgID, storage.FileTypeImage, plain)
			if werr != nil {
				continue
			}
			stored := &storage.Message{
				ID: imgID, Dir: "in", Type: "image", File: path,
				TS: time.Now().UnixMilli(), Status: storage.StatusDelivered,
			}
			store.AppendMessage(peerOnion, stored)
			session.SendAck(imgID)
			notify(onRecv, stored)

		case protocol.TypeACK:
			store.RemoveFromQueue(peerOnion, msg.Payload)
			d := &storage.Message{
				ID: msg.Payload, Dir: "out", Status: storage.StatusDelivered,
				TS: time.Now().UnixMilli(),
			}
			store.AppendMessage(peerOnion, d)
			notify(onRecv, d)

		case protocol.TypeReject:
			if f := msg.Fields; len(f) >= 2 {
				store.RemoveFromQueue(peerOnion, f[0])
				d := &storage.Message{
					ID: f[0], Dir: "out", Status: storage.StatusFailed,
					Body: "REJECT: " + f[1], TS: time.Now().UnixMilli(),
				}
				store.AppendMessage(peerOnion, d)
				notify(onRecv, d)
			}

		case protocol.TypeGroup:
			if OnGroup != nil {
				OnGroup(session, store, msg)
			}

		case protocol.TypePing:
			session.SendPing()

		case protocol.TypeHangup, protocol.TypeBye:
			return nil
		}
	}
}

func decode(b64, secret string) ([]byte, bool) {
	enc, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, false
	}
	plain, err := crypto.Decrypt(enc, secret)
	if err != nil {
		return nil, false
	}
	return plain, true
}

func isDup(store *storage.Store, peerOnion, id string) bool {
	existing, _ := store.ReadMessages(peerOnion)
	for _, em := range existing {
		if em.ID == id {
			return true
		}
	}
	return false
}

func notify(onRecv func(*storage.Message), m *storage.Message) {
	if onRecv != nil {
		onRecv(m)
	}
}
