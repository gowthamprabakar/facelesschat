// Package mobile provides a gomobile-compatible API surface for the core.
// Exported functions use only basic types: string, int, bool, []byte, error.
package mobile

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"sync"
	"time"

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
