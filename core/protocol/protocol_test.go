package protocol

import (
	"strings"
	"testing"
)

func TestParseAllMessageTypes(t *testing.T) {
	tests := []struct {
		wire  string
		typ   string
		check func(*testing.T, *Message)
	}{
		{"ID:myonion123", TypeID, nil},
		{"VERSION:2", TypeVersion, nil},
		{"CIPHER:aes-256-cbc", TypeCipher, nil},
		{"MSG:dGhpcyBpcyBhIHRlc3Q=", TypeMSG, func(t *testing.T, m *Message) {
			if m.Payload != "dGhpcyBpcyBhIHRlc3Q=" {
				t.Errorf("MSG payload mismatch: %q", m.Payload)
			}
		}},
		{"AUDIO:base64data", TypeAudio, nil},
		{"VOICE_NOTE:msg123:30:base64opusdata", TypeVoiceNote, func(t *testing.T, m *Message) {
			if len(m.Fields) != 3 {
				t.Errorf("VOICE_NOTE should have 3 fields, got %d", len(m.Fields))
			}
		}},
		{"IMAGE:msg456:base64webpdata", TypeImage, func(t *testing.T, m *Message) {
			if len(m.Fields) != 2 {
				t.Errorf("IMAGE should have 2 fields, got %d", len(m.Fields))
			}
		}},
		{"SYNC:msg789:text:1234567890:base64payload", TypeSync, func(t *testing.T, m *Message) {
			if len(m.Fields) != 4 {
				t.Errorf("SYNC should have 4 fields, got %d", len(m.Fields))
			}
		}},
		{"ACK:msg456", TypeACK, nil},
		{"REJECT:msg123:size_exceeded", TypeReject, func(t *testing.T, m *Message) {
			if len(m.Fields) != 2 {
				t.Errorf("REJECT should have 2 fields, got %d", len(m.Fields))
			}
		}},
		{"HANGUP", TypeHangup, func(t *testing.T, m *Message) {
			if m.Payload != "" {
				t.Errorf("HANGUP should have empty payload, got %q", m.Payload)
			}
		}},
		{"PING", TypePing, nil},
		{"PONG", TypePong, nil},
		{"RELAY:target-onion", TypeRelay, nil},
		{"GROUP:group-id-123", TypeGroup, nil},
		{"BYE", TypeBye, nil},
	}

	for _, tt := range tests {
		t.Run(tt.typ, func(t *testing.T) {
			m := Parse(tt.wire)
			if m.Type != tt.typ {
				t.Errorf("Parse(%q).Type = %q, want %q", tt.wire, m.Type, tt.typ)
			}
			if m.Raw != tt.wire {
				t.Errorf("Parse(%q).Raw = %q, want %q", tt.wire, m.Raw, tt.wire)
			}
			if tt.check != nil {
				tt.check(t, m)
			}

			// Round-trip: encode should produce the original wire format.
			encoded := Encode(m)
			if encoded != tt.wire {
				t.Errorf("round-trip: Encode(Parse(%q)) = %q, want %q", tt.wire, encoded, tt.wire)
			}
		})
	}
}

func TestParseNoColon(t *testing.T) {
	m := Parse("GARBAGE")
	if m.Type != "GARBAGE" {
		t.Errorf("no-colon type: got %q, want GARBAGE", m.Type)
	}
	if m.Payload != "" {
		t.Errorf("no-colon payload should be empty, got %q", m.Payload)
	}
}

func TestParseEmptyLine(t *testing.T) {
	m := Parse("")
	if m.Type != "" {
		t.Errorf("empty line type: got %q, want empty", m.Type)
	}
}

func TestParseWhitespaceOnly(t *testing.T) {
	m := Parse("   \t  ")
	// Parse trims whitespace when there's no colon, so type becomes empty.
	if m.Type != "" {
		t.Errorf("whitespace-only: type should be empty after trim, got %q", m.Type)
	}
}

func TestParseBinaryGarbage(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("Parse panicked on binary garbage: %v", r)
		}
	}()
	m := Parse(string([]byte{0x00, 0xFF, 0xFE, ':', 0x01, 0x02}))
	_ = m // Just verify no panic.
}

func TestParseLongLine(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("Parse panicked on long line: %v", r)
		}
	}()
	longPayload := strings.Repeat("A", 10000)
	line := "MSG:" + longPayload
	m := Parse(line)
	if m.Type != TypeMSG {
		t.Errorf("long line type: got %q, want MSG", m.Type)
	}
	if len(m.Payload) != 10000 {
		t.Errorf("long line payload length: got %d, want 10000", len(m.Payload))
	}
}

func TestNewMessage(t *testing.T) {
	m := NewMessage(TypePing, "")
	if m.Type != TypePing {
		t.Errorf("NewMessage type: got %q, want %q", m.Type, TypePing)
	}
	if m.Raw != "PING" {
		t.Errorf("NewMessage raw: got %q, want PING", m.Raw)
	}

	m2 := NewMessage(TypeMSG, "hello")
	if m2.Raw != "MSG:hello" {
		t.Errorf("NewMessage with payload: got %q, want MSG:hello", m2.Raw)
	}
}

func TestHandshakeState(t *testing.T) {
	hs := &HandshakeState{PeerVersion: "2"}
	if !hs.PeerIsV2() {
		t.Error("PeerIsV2 should return true for version 2")
	}

	hs.PeerVersion = "1"
	if hs.PeerIsV2() {
		t.Error("PeerIsV2 should return false for version 1")
	}

	hs.PeerVersion = ""
	if hs.PeerIsV2() {
		t.Error("PeerIsV2 should return false for empty version")
	}
}

func TestNegotiatorSendHandshake(t *testing.T) {
	var buf strings.Builder
	w := NewWriter(&buf, false, "")

	n := &Negotiator{
		MyOnion:  "test-onion",
		MyCipher: "aes-256-cbc",
		Version:  ProtocolVersion,
	}

	if err := n.SendHandshake(w); err != nil {
		t.Fatalf("SendHandshake: %v", err)
	}

	output := buf.String()
	if !strings.Contains(output, "ID:test-onion") {
		t.Errorf("handshake missing ID: %q", output)
	}
	if !strings.Contains(output, "VERSION:2") {
		t.Errorf("handshake missing VERSION: %q", output)
	}
	if !strings.Contains(output, "CIPHER:aes-256-cbc") {
		t.Errorf("handshake missing CIPHER: %q", output)
	}
}

func TestNegotiatorReadHandshakeV2(t *testing.T) {
	handshake := "ID:peer-onion\nVERSION:2\nCIPHER:aes-256-cbc\n"
	r := NewReader(strings.NewReader(handshake), false, "")

	n := &Negotiator{MyOnion: "me", MyCipher: "aes-256-cbc", Version: ProtocolVersion}
	hs, err := n.ReadHandshake(r, 30)
	if err != nil {
		t.Fatalf("ReadHandshake: %v", err)
	}
	if !hs.Complete {
		t.Error("handshake should be complete")
	}
	if !hs.PeerIsV2() {
		t.Error("peer should be v2")
	}
	if hs.PeerID != "peer-onion" {
		t.Errorf("peer ID: got %q, want peer-onion", hs.PeerID)
	}
	if hs.PeerCipher != "aes-256-cbc" {
		t.Errorf("peer cipher: got %q, want aes-256-cbc", hs.PeerCipher)
	}
}

func TestNegotiatorReadHandshakeV1(t *testing.T) {
	// v1 client doesn't send VERSION.
	handshake := "ID:old-onion\nCIPHER:old-cipher\n"
	r := NewReader(strings.NewReader(handshake), false, "")

	n := &Negotiator{MyOnion: "me", MyCipher: "aes-256-cbc", Version: ProtocolVersion}
	hs, err := n.ReadHandshake(r, 30)
	if err != nil {
		t.Fatalf("ReadHandshake: %v", err)
	}
	if !hs.Complete {
		t.Error("handshake should be complete")
	}
	if hs.PeerIsV2() {
		t.Error("peer should NOT be v2 (missing VERSION)")
	}
}

func TestSizeLimitRejectLogic(t *testing.T) {
	// Verify we can construct a message that would trigger the size check.
	oversizedPayload := strings.Repeat("A", 5501)
	m := Parse("MSG:" + oversizedPayload)
	if m.Type != TypeMSG {
		t.Fatalf("expected MSG type, got %q", m.Type)
	}
	if len(m.Payload) != 5501 {
		t.Fatalf("payload length: got %d, want 5501", len(m.Payload))
	}
	// The size limit check is in the daemon handler (main.go), not in protocol.
	// This test verifies the protocol layer doesn't enforce limits itself.
	m2 := Parse("MSG:" + strings.Repeat("B", 100000))
	if m2.Type != TypeMSG {
		t.Fatalf("large MSG parsing failed")
	}
}
