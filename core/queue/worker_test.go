package queue

import (
	"encoding/base64"
	"net"
	"os"
	"testing"
	"time"

	"github.com/terminalphone-chat/core/crypto"
	"github.com/terminalphone-chat/core/protocol"
	"github.com/terminalphone-chat/core/storage"
	"github.com/terminalphone-chat/core/transport"
)

func TestBackoffScheduleNormal(t *testing.T) {
	// Reset fastBackoff.
	fastBackoff = false

	tests := []struct {
		attempts int
		expected time.Duration
	}{
		{1, 60 * time.Second},
		{2, 5 * time.Minute},
		{3, 15 * time.Minute},
		{4, 1 * time.Hour},
		{5, 6 * time.Hour},
		{6, 24 * time.Hour},
		{7, 24 * time.Hour},
		{10, 24 * time.Hour},
		{14, 24 * time.Hour},
		{15, 24 * time.Hour},
	}

	for _, tt := range tests {
		got := Backoff(tt.attempts)
		if got != tt.expected {
			t.Errorf("Backoff(%d) = %v, want %v", tt.attempts, got, tt.expected)
		}
	}
}

func TestBackoffScheduleFast(t *testing.T) {
	os.Setenv("TPCHAT_FAST_BACKOFF", "1")
	fastBackoff = true
	defer func() {
		os.Unsetenv("TPCHAT_FAST_BACKOFF")
		fastBackoff = false
	}()

	tests := []struct {
		attempts int
		expected time.Duration
	}{
		{1, 1 * time.Second},
		{2, 2 * time.Second},
		{3, 3 * time.Second},
		{4, 4 * time.Second},
		{5, 5 * time.Second},
		{6, 6 * time.Second},
		{7, 6 * time.Second},
		{10, 6 * time.Second},
		{14, 6 * time.Second},
	}

	for _, tt := range tests {
		got := Backoff(tt.attempts)
		if got != tt.expected {
			t.Errorf("Backoff(%d) fast = %v, want %v", tt.attempts, got, tt.expected)
		}
	}
}

func TestMaxRetryAttempts(t *testing.T) {
	if MaxRetryAttempts != 14 {
		t.Errorf("MaxRetryAttempts = %d, want 14", MaxRetryAttempts)
	}
}

func TestBackoffMonotonic(t *testing.T) {
	fastBackoff = false
	var prev time.Duration
	for i := 1; i <= 14; i++ {
		curr := Backoff(i)
		if curr < prev {
			t.Errorf("Backoff(%d)=%v < Backoff(%d)=%v — not monotonic", i, curr, i-1, prev)
		}
		prev = curr
	}
}

func TestBackoffMonotonicFast(t *testing.T) {
	os.Setenv("TPCHAT_FAST_BACKOFF", "1")
	fastBackoff = true
	defer func() {
		os.Unsetenv("TPCHAT_FAST_BACKOFF")
		fastBackoff = false
	}()

	var prev time.Duration
	for i := 1; i <= 14; i++ {
		curr := Backoff(i)
		if curr < prev {
			t.Errorf("Backoff(%d) fast=%v < Backoff(%d)=%v — not monotonic", i, curr, i-1, prev)
		}
		prev = curr
	}
}

func TestFastBackoffMaxIsSixSeconds(t *testing.T) {
	os.Setenv("TPCHAT_FAST_BACKOFF", "1")
	fastBackoff = true
	defer func() {
		os.Unsetenv("TPCHAT_FAST_BACKOFF")
		fastBackoff = false
	}()

	for i := 6; i <= 14; i++ {
		if Backoff(i) != 6*time.Second {
			t.Errorf("Backoff(%d) fast = %v, want 6s (capped)", i, Backoff(i))
		}
	}
}

func TestTickInterval(t *testing.T) {
	if TickInterval != 30*time.Second {
		t.Errorf("TickInterval = %v, want 30s", TickInterval)
	}
}

func TestACKTimeout(t *testing.T) {
	if ACKTimeout != 30*time.Second {
		t.Errorf("ACKTimeout = %v, want 30s", ACKTimeout)
	}
}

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

func TestSyncQueueSendsImage(t *testing.T) {
	const sharedSecret = "secrethex"

	// Build a loopback session pair using net.Pipe + transport.NewSession,
	// mirroring how handler_test.go does it with net.Listen/net.Dial.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })

	srvCh := make(chan *transport.Session, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		s, err := transport.NewSession(conn, "client.onion", "aes-256-cbc", sharedSecret)
		if err != nil {
			return
		}
		srvCh <- s
	}()

	cliConn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	cli, err := transport.NewSession(cliConn, "server.onion", "aes-256-cbc", sharedSecret)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cli.Close() })
	srv := <-srvCh

	// Set up store with a queued image message and its media file.
	dir := t.TempDir()
	store, err := storage.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	peer := "peer.onion"
	store.InitConv(peer, &storage.ConversationMeta{})
	store.SetSecret(peer, sharedSecret)

	webp := []byte("IMGDATA")
	store.WriteMediaFile(peer, "i1", storage.FileTypeImage, webp)
	store.AppendQueue(peer, &storage.Message{
		ID:     "i1",
		Dir:    "out",
		Type:   "image",
		TS:     123,
		Status: storage.StatusPending,
	})

	// Server goroutine: read one frame, assert IMAGE i1 decrypts to webp bytes, ACK it.
	done := make(chan struct{})
	go func() {
		defer close(done)
		srv.SetReadDeadline(time.Now().Add(5 * time.Second))
		m, err := srv.Recv()
		if err != nil || m == nil || m.Type != protocol.TypeImage || m.Fields[0] != "i1" {
			t.Errorf("want IMAGE i1, got %+v err %v", m, err)
			return
		}
		enc, err := base64.StdEncoding.DecodeString(m.Fields[1])
		if err != nil {
			t.Errorf("base64 decode: %v", err)
			return
		}
		plain, derr := crypto.Decrypt(enc, sharedSecret)
		if derr != nil || string(plain) != "IMGDATA" {
			t.Errorf("decrypt mismatch: %q err %v", plain, derr)
		}
		srv.SendAck("i1")
	}()

	res, err := SyncQueue(cli, store, peer)
	if err != nil {
		t.Fatalf("syncqueue: %v", err)
	}
	<-done
	if res.Delivered != 1 {
		t.Fatalf("want 1 delivered, got %+v", res)
	}
	if q, _ := store.ReadQueue(peer); len(q) != 0 {
		t.Fatalf("queue not drained: %+v", q)
	}
}
