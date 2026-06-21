package transport

import (
	"encoding/base64"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/terminalphone-chat/core/crypto"
	"github.com/terminalphone-chat/core/protocol"
	"github.com/terminalphone-chat/core/storage"
)

// Exercises HandleMessages over a loopback TCP pair (no Tor): a peer sends SYNC
// messages and we assert dedup, ACK-by-id, persistence, and size-reject.
func TestHandleMessagesSyncDedupAndReject(t *testing.T) {
	const secret = "test-secret"
	store, err := storage.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	// Server: accept, handshake, run the handler under test.
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		srv, err := NewSession(conn, "bob.onion", "aes-256-cbc", secret)
		if err != nil {
			return
		}
		HandleMessages(srv, store, secret, 5*time.Second, nil)
	}()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	cli, err := NewSession(conn, "alice.onion", "aes-256-cbc", secret)
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()

	sendSync := func(id, body string) {
		enc, _ := crypto.Encrypt([]byte(body), secret)
		b64 := base64.StdEncoding.EncodeToString(enc)
		payload := fmt.Sprintf("%s:text:%d:%s", id, time.Now().UnixMilli(), b64)
		if err := cli.WriteMessage(protocol.NewMessage(protocol.TypeSync, payload)); err != nil {
			t.Fatal(err)
		}
	}
	recv := func() *protocol.Message {
		cli.SetReadDeadline(time.Now().Add(5 * time.Second))
		m, err := cli.Recv()
		if err != nil {
			t.Fatalf("recv: %v", err)
		}
		return m
	}

	// 1. New message → ACK by id, stored + decrypted.
	sendSync("m1", "hello")
	if ack := recv(); ack.Type != protocol.TypeACK || ack.Payload != "m1" {
		t.Fatalf("want ACK m1, got %s:%s", ack.Type, ack.Payload)
	}

	// 2. Duplicate → ACK again, but NOT stored twice.
	sendSync("m1", "hello")
	if ack := recv(); ack.Type != protocol.TypeACK || ack.Payload != "m1" {
		t.Fatalf("want ACK m1 (dup), got %s:%s", ack.Type, ack.Payload)
	}

	// 3. Oversized → REJECT with the real id.
	big := strings.Repeat("A", MaxTextB64+1)
	cli.WriteMessage(protocol.NewMessage(protocol.TypeSync, "big:text:0:"+big))
	if r := recv(); r.Type != protocol.TypeReject || len(r.Fields) < 1 || r.Fields[0] != "big" {
		t.Fatalf("want REJECT big, got %s:%v", r.Type, r.Fields)
	}

	// Assert store state: exactly one "m1", body decrypted, no "big".
	msgs, err := store.ReadMessages("alice.onion")
	if err != nil {
		t.Fatal(err)
	}
	var m1Count int
	for _, m := range msgs {
		if m.ID == "m1" {
			m1Count++
			if m.Body != "hello" {
				t.Errorf("m1 body = %q, want hello", m.Body)
			}
		}
		if m.ID == "big" {
			t.Error("oversized message should not be stored")
		}
	}
	if m1Count != 1 {
		t.Errorf("m1 stored %d times, want 1 (dedup failed)", m1Count)
	}
}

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
		if err != nil {
			return
		}
		srv, err := NewSession(conn, "bob.onion", "aes-256-cbc", secret)
		if err != nil {
			return
		}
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
