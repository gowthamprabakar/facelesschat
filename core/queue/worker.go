// Package queue implements the retry worker and SYNC flow
// for store-and-forward message delivery.
package queue

import (
	"context"
	"encoding/base64"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/terminalphone-chat/core/crypto"
	"github.com/terminalphone-chat/core/protocol"
	"github.com/terminalphone-chat/core/storage"
	"github.com/terminalphone-chat/core/tor"
	"github.com/terminalphone-chat/core/transport"
)

const (
	TickInterval     = 30 * time.Second
	ACKTimeout       = 30 * time.Second
	MaxRetryAttempts = 14
)

// fastBackoff is set when TPCHAT_FAST_BACKOFF=1 in the environment.
// It overrides the backoff schedule to 1s–6s intervals so tests
// can exercise the full retry-to-failure path in ~60 seconds.
// This MUST NOT be set in production.
// BuildDigestFrame, if set, returns a DIGEST frame for (groupID, targetOnion).
// Set by package mobile at Init. Sent best-effort after each group-frame
// delivery to piggyback catch-up sync (G4).
var BuildDigestFrame func(groupID, targetOnion string) (string, error)

var fastBackoff bool

func init() {
	if os.Getenv("TPCHAT_FAST_BACKOFF") == "1" {
		fastBackoff = true
		log.Printf("WARNING: TPCHAT_FAST_BACKOFF=1 — retry backoff reduced to seconds (TEST ONLY)")
	}
}

// Backoff returns the retry delay for a given attempt number (1-indexed).
func Backoff(attempts int) time.Duration {
	if fastBackoff {
		switch {
		case attempts <= 1:
			return 1 * time.Second
		case attempts <= 2:
			return 2 * time.Second
		case attempts <= 3:
			return 3 * time.Second
		case attempts <= 4:
			return 4 * time.Second
		case attempts <= 5:
			return 5 * time.Second
		default:
			return 6 * time.Second
		}
	}
	switch attempts {
	case 1:
		return 60 * time.Second
	case 2:
		return 5 * time.Minute
	case 3:
		return 15 * time.Minute
	case 4:
		return 1 * time.Hour
	case 5:
		return 6 * time.Hour
	default:
		return 24 * time.Hour
	}
}

// SyncResult holds the outcome of a SYNC operation.
type SyncResult struct {
	Delivered int
	Failed    int
}

// SyncQueue sends all queued messages for a peer over an established session.
// It reads the queue, sends SYNC messages, and removes ACK'd entries.
func SyncQueue(session *transport.Session, store *storage.Store, peerOnion string) (*SyncResult, error) {
	queue, err := store.ReadQueue(peerOnion)
	if err != nil {
		return nil, fmt.Errorf("read queue: %w", err)
	}

	result := &SyncResult{}
	if len(queue) == 0 {
		return result, nil
	}

	secret := session.Secret // Use the session's established secret

	for _, msg := range queue {
		// Build the wire frame for this queued message by type.
		var frame *protocol.Message
		switch msg.Type {
		case "text":
			enc, err := crypto.Encrypt([]byte(msg.Body), secret)
			if err != nil {
				log.Printf("SYNC encrypt error for %s: %v", msg.ID, err)
				continue
			}
			b64 := base64.StdEncoding.EncodeToString(enc)
			frame = protocol.NewMessage(protocol.TypeSync,
				fmt.Sprintf("%s:%s:%d:%s", msg.ID, msg.Type, msg.TS, b64))
		case "image":
			data, err := store.ReadMediaFile(peerOnion, msg.ID, storage.FileTypeImage)
			if err != nil {
				log.Printf("image read error for %s: %v", msg.ID, err)
				continue
			}
			enc, err := crypto.Encrypt(data, secret)
			if err != nil {
				log.Printf("image encrypt error for %s: %v", msg.ID, err)
				continue
			}
			b64 := base64.StdEncoding.EncodeToString(enc)
			frame = protocol.NewMessage(protocol.TypeImage,
				fmt.Sprintf("%s:%s", msg.ID, b64))
		default:
			continue
		}

		if err := session.WriteMessage(frame); err != nil {
			log.Printf("send error for %s: %v", msg.ID, err)
			result.Failed++
			continue
		}

		// Wait for ACK (matched by id) or REJECT (permanent — do not retry).
		session.SetReadDeadline(time.Now().Add(ACKTimeout))
		ackMsg, ackErr := session.Recv()
		switch {
		case ackErr == nil && ackMsg != nil && ackMsg.Type == protocol.TypeACK && ackMsg.Payload == msg.ID:
			store.RemoveFromQueue(peerOnion, msg.ID)
			msg.Status = storage.StatusDelivered
			store.AppendMessage(peerOnion, msg)
			result.Delivered++
		case ackErr == nil && ackMsg != nil && ackMsg.Type == protocol.TypeReject &&
			len(ackMsg.Fields) >= 1 && ackMsg.Fields[0] == msg.ID:
			reason := "rejected"
			if len(ackMsg.Fields) >= 2 {
				reason = ackMsg.Fields[1]
			}
			store.RemoveFromQueue(peerOnion, msg.ID)
			msg.Status = storage.StatusFailed
			store.AppendMessage(peerOnion, msg)
			log.Printf("SYNC rejected %s: %s", msg.ID, reason)
			result.Failed++
		default:
			result.Failed++
		}
	}

	return result, nil
}

// Worker runs the retry loop, attempting to deliver queued messages.
// Peer dial addresses are built via tor.DialAddr (the single normalization point);
// conv directory names from ListConvs() already carry the ".onion" suffix.
type Worker struct {
	store  *storage.Store
	dialer *transport.Dialer
}

// NewWorker creates a new retry Worker.
func NewWorker(store *storage.Store, dialer *transport.Dialer) *Worker {
	return &Worker{store: store, dialer: dialer}
}

// Run starts the retry worker. Blocks until ctx is cancelled.
func (w *Worker) Run(ctx context.Context) {
	interval := TickInterval
	if fastBackoff {
		interval = 1 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.tick(ctx)
		}
	}
}

func (w *Worker) tick(ctx context.Context) {
	convs, err := w.store.ListConvs()
	if err != nil {
		log.Printf("Retry worker: list convs error: %v", err)
		return
	}

	for _, onion := range convs {
		queue, err := w.store.ReadQueue(onion)
		if err != nil || len(queue) == 0 {
			continue
		}

		// Check if any message is due for retry
		hasDue := false
		now := time.Now().UnixMilli()
		for _, msg := range queue {
			if msg.NextTry <= now {
				hasDue = true
				break
			}
		}
		if !hasDue {
			continue
		}

		// Attempt delivery — open one session and SYNC all queued messages
		secret, secErr := w.store.SecretFor(onion)
		if secErr != nil {
			log.Printf("Retry: %s - no shared secret, skipping", onion)
			continue
		}

		session, err := w.dialer.Dial(ctx, tor.DialAddr(onion), secret)
		if err != nil {
			for _, msg := range queue {
				if msg.NextTry <= now {
					w.scheduleRetry(onion, msg)
				}
			}
			log.Printf("Retry: %s offline (%v)", onion, err)
			continue
		}

		// Deliver via SYNC: carries msg_id so the receiver dedups, and ACK is
		// matched by id. Delivered + rejected entries are removed from the queue.
		result, syncErr := SyncQueue(session, w.store, onion)
		session.Close()
		if syncErr != nil {
			log.Printf("Retry: SYNC error for %s: %v", onion, syncErr)
		}

		// Reschedule whatever is still queued and due (got no response this round).
		remaining, _ := w.store.ReadQueue(onion)
		now = time.Now().UnixMilli()
		for _, msg := range remaining {
			if msg.NextTry <= now {
				w.scheduleRetry(onion, msg)
			}
		}
		if result != nil && result.Delivered > 0 {
			log.Printf("Retry: delivered %d messages to %s", result.Delivered, onion)
		}
	}

	// Drain group send queues (fan-out deliveries).
	groups, gerr := w.store.ListGroups()
	if gerr != nil {
		return
	}
	groupNow := time.Now().UnixMilli()
	for _, gid := range groups {
		sends, err := w.store.ReadGroupSends(gid)
		if err != nil || len(sends) == 0 {
			continue
		}
		meta, err := w.store.ReadGroupMeta(gid)
		if err != nil {
			continue
		}
		for _, e := range sends {
			if e.NextTry > groupNow {
				continue
			}
			secret := secretForMember(w.store, meta, e.Target)
			session, derr := w.dialer.Dial(ctx, tor.DialAddr(e.Target), secret)
			if derr != nil {
				w.rescheduleGroupSend(gid, e)
				continue
			}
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
		}
	}
}

// frameBody strips the leading "GROUP:" prefix so that
// protocol.NewMessage(TypeGroup, frameBody(frame)) re-emits the exact wire
// frame "GROUP:<rest>".
func frameBody(frame string) string {
	return strings.TrimPrefix(frame, "GROUP:")
}

// secretForMember returns the 1:1 session secret to reach a member.
// Group content is already encrypted inside the frame; this is the
// transport-level secret. Falls back to "" if no secret exists.
func secretForMember(store *storage.Store, _ *storage.GroupMeta, onion string) string {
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

func (w *Worker) scheduleRetry(onion string, msg *storage.Message) {
	msg.Attempts++
	if msg.Attempts >= MaxRetryAttempts {
		msg.Status = storage.StatusFailed
		w.store.AppendMessage(onion, msg)
		w.store.RemoveFromQueue(onion, msg.ID)
		log.Printf("Retry: permanently failed %s after %d attempts", msg.ID, msg.Attempts)
		return
	}

	backoff := Backoff(msg.Attempts)
	msg.NextTry = time.Now().Add(backoff).UnixMilli()
	// Update the queue entry by removing and re-adding
	w.store.RemoveFromQueue(onion, msg.ID)
	w.store.AppendQueue(onion, msg)
	log.Printf("Retry: scheduled %s attempt %d in %v", msg.ID, msg.Attempts, backoff)
}
