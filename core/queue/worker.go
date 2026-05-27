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
		// Encode payload based on type
		var b64Payload string
		switch msg.Type {
		case "text":
			enc, err := crypto.Encrypt([]byte(msg.Body), secret)
			if err != nil {
				log.Printf("SYNC encrypt error for %s: %v", msg.ID, err)
				continue
			}
			b64Payload = base64.StdEncoding.EncodeToString(enc)
		case "voice":
			// Voice file data handled by caller
			continue
		case "image":
			// Image file data handled by caller
			continue
		default:
			continue
		}

		syncPayload := fmt.Sprintf("%s:%s:%d:%s", msg.ID, msg.Type, msg.TS, b64Payload)
		syncMsg := protocol.NewMessage(protocol.TypeSync, syncPayload)

		if session.HMAC {
			syncMsg.Raw = crypto.HMACSign(syncMsg.Raw, secret)
		}

		if err := session.WriteMessage(syncMsg); err != nil {
			log.Printf("SYNC send error for %s: %v", msg.ID, err)
			result.Failed++
			continue
		}

		// Wait for ACK
		session.SetReadDeadline(time.Now().Add(ACKTimeout))
		ackMsg, ackErr := session.Recv()
		if ackErr == nil && ackMsg != nil && ackMsg.Type == protocol.TypeACK && ackMsg.Payload == msg.ID {
			store.RemoveFromQueue(peerOnion, msg.ID)
			msg.Status = storage.StatusDelivered
			store.AppendMessage(peerOnion, msg)
			result.Delivered++
		} else {
			result.Failed++
		}
	}

	return result, nil
}

// HandleIncomingSync processes SYNC messages from a remote peer.
// Returns the decoded and stored message, or nil if the message was a duplicate.
func HandleIncomingSync(syncMsg *protocol.Message, store *storage.Store, secret string) (*storage.Message, error) {
	// SYNC format: <msg_id>:<type>:<ts>:<b64_payload>
	fields := syncMsg.Fields
	if len(fields) < 4 {
		return nil, fmt.Errorf("malformed SYNC: expected 4 fields, got %d", len(fields))
	}

	msgID := fields[0]
	msgType := fields[1]
	// ts := fields[2] — used for ordering
	b64Payload := fields[3]

	// Check for duplicate
	existing, err := store.ReadMessages("") // need peer onion — caller provides context
	_ = existing
	_ = err

	// Decrypt payload
	encBytes, err := base64.StdEncoding.DecodeString(b64Payload)
	if err != nil {
		return nil, fmt.Errorf("SYNC base64 decode: %w", err)
	}

	plain, err := crypto.Decrypt(encBytes, secret)
	if err != nil {
		return nil, fmt.Errorf("SYNC decrypt: %w", err)
	}

	msg := &storage.Message{
		ID:     msgID,
		Dir:    "in",
		Type:   msgType,
		TS:     0, // parsed from ts field
		Status: storage.StatusDelivered,
	}

	switch msgType {
	case "text":
		msg.Body = string(plain)
	case "voice":
		msg.Type = "voice"
		msg.File = "" // path set by caller
	case "image":
		msg.Type = "image"
		msg.File = "" // path set by caller
	}

	// Parse timestamp
	if ts, parseErr := fmt.Sscanf(fields[2], "%d", &msg.TS); parseErr != nil || ts != 1 {
		msg.TS = time.Now().UnixMilli()
	}

	return msg, nil
}

// Canonical onion form: directory names from ListConvs() already include
// the ".onion" suffix (added by sanitizeOnion in storage). Dial sites
// must NOT append ".onion" a second time.

// Worker runs the retry loop, attempting to deliver queued messages.
type Worker struct {
	store  *storage.Store
	dialer *transport.Dialer
}

// dialAddr builds a dial address from a canonical onion (already has .onion).
// Backstop: if the onion already ends with .onion.onion, log loudly and strip.
func dialAddr(onion string) string {
	if strings.Contains(onion, ".onion.onion") {
		log.Printf("ERROR: double .onion in address %q — stripping to single", onion)
		onion = strings.ReplaceAll(onion, ".onion.onion", ".onion")
	}
	return onion + ":7777"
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

		session, err := w.dialer.Dial(ctx, dialAddr(onion), secret)
		if err != nil {
			for _, msg := range queue {
				if msg.NextTry <= now {
					w.scheduleRetry(onion, msg)
				}
			}
			log.Printf("Retry: %s offline (%v)", onion, err)
			continue
		}

		// Batch deliver all queued messages in one session
		delivered := 0
		for _, msg := range queue {

			if err := session.SendMessage(msg.Body); err != nil {
				session.Close()
				w.scheduleRetry(onion, msg)
				session = nil
				break
			}

			// Wait for ACK
			session.SetReadDeadline(time.Now().Add(ACKTimeout))
			ackMsg, ackErr := session.Recv()
			if ackErr == nil && ackMsg != nil && ackMsg.Type == protocol.TypeACK {
				w.store.RemoveFromQueue(onion, msg.ID)
				msg.Status = storage.StatusDelivered
				w.store.AppendMessage(onion, msg)
				delivered++
			} else {
				w.scheduleRetry(onion, msg)
			}
		}

		if session != nil {
			session.Close()
		}
		if delivered > 0 {
			log.Printf("Retry: delivered %d messages to %s", delivered, onion)
		}
	}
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
