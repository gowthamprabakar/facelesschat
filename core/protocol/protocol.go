// Package protocol implements TerminalPhone's line-based wire protocol.
//
// Framing: newline-delimited UTF-8, binary payloads base64-encoded.
// Optional HMAC: nonce:message|hex_sha256_hmac (when HMAC mode is on).
//
// Handshake flow:
//
//	→ ID:<my_onion>
//	→ VERSION:2
//	→ CIPHER:<cipher>
//	← ID:<their_onion>
//	← VERSION:2  (may be absent → v1 client → live-only mode)
//	← CIPHER:<cipher>
package protocol

import (
	"bufio"
	"fmt"
	"io"
	"strings"
)

// Message represents a parsed protocol message.
type Message struct {
	Type    string   // ID, VERSION, CIPHER, MSG, AUDIO, VOICE_NOTE, IMAGE, SYNC, ACK, HANGUP, PING, PONG, RELAY, GROUP, BYE, REJECT
	Payload string   // Everything after the colon (for typed messages)
	Fields  []string // Colon-separated fields (for multi-field messages like SYNC, VOICE_NOTE)
	Raw     string   // Raw line (without HMAC wrapper)
}

// Parse splits a raw wire line into a Message.
// The line should already have HMAC verified if needed.
func Parse(line string) *Message {
	m := &Message{Raw: line}

	colonIdx := strings.IndexByte(line, ':')
	if colonIdx < 0 {
		// No colon — command-only message (HANGUP, PING, PONG, BYE)
		m.Type = strings.TrimSpace(line)
		return m
	}

	m.Type = line[:colonIdx]
	m.Payload = line[colonIdx+1:]
	m.Fields = strings.Split(m.Payload, ":")

	return m
}

// Encode encodes a message to wire format (without HMAC).
func Encode(m *Message) string {
	return m.Raw
}

// NewMessage creates a new protocol Message.
func NewMessage(typ string, payload string) *Message {
	raw := typ
	if payload != "" {
		raw += ":" + payload
	}
	return &Message{Type: typ, Payload: payload, Raw: raw}
}

// Message types
const (
	TypeID        = "ID"
	TypeVersion   = "VERSION"
	TypeCipher    = "CIPHER"
	TypeMSG       = "MSG"
	TypeAudio     = "AUDIO"
	TypeVoiceNote = "VOICE_NOTE"
	TypeImage     = "IMAGE"
	TypeSync      = "SYNC"
	TypeACK       = "ACK"
	TypeHangup    = "HANGUP"
	TypePing      = "PING"
	TypePong      = "PONG"
	TypeRelay     = "RELAY"
	TypeGroup     = "GROUP"
	TypeBye       = "BYE"
	TypeReject    = "REJECT"
)

// ProtocolVersion is the current protocol version for v2 clients.
const ProtocolVersion = "2"

// HandshakeState tracks the state of a connection handshake.
type HandshakeState struct {
	PeerID      string
	PeerCipher  string
	PeerVersion string // "2", "1", or "" if unknown
	IsRelay     bool
	Complete    bool
}

// PeerIsV2 returns true if the peer supports v2 protocol features.
func (h *HandshakeState) PeerIsV2() bool {
	return h.PeerVersion == ProtocolVersion
}

// Reader reads and parses protocol messages from a connection.
type Reader struct {
	br    *bufio.Reader
	HMAC  bool
	Secret string
}

// NewReader creates a new protocol reader.
func NewReader(r io.Reader, hmacEnabled bool, secret string) *Reader {
	return &Reader{
		br:     bufio.NewReader(r),
		HMAC:   hmacEnabled,
		Secret: secret,
	}
}

// Read reads the next protocol message from the connection.
// Returns nil on EOF or error.
func (r *Reader) Read() (*Message, error) {
	line, err := r.br.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimRight(line, "\r\n")

	if line == "" {
		return nil, nil
	}

	return Parse(line), nil
}

// Writer writes protocol messages to a connection.
type Writer struct {
	w      io.Writer
	HMAC   bool
	Secret string
}

// NewWriter creates a new protocol writer.
func NewWriter(w io.Writer, hmacEnabled bool, secret string) *Writer {
	return &Writer{
		w:      w,
		HMAC:   hmacEnabled,
		Secret: secret,
	}
}

// Write writes a message to the wire.
// If HMAC is enabled, wraps the message with HMAC signing.
func (w *Writer) Write(msg *Message) error {
	wire := msg.Raw

	// HMAC signing is handled by the caller (crypto.HMACSign)
	// This method focuses on the wire format

	_, err := fmt.Fprintf(w.w, "%s\n", wire)
	return err
}

// Negotiator handles version and cipher negotiation on a new connection.
type Negotiator struct {
	MyOnion  string
	MyCipher string
	Version  string
	HMAC     bool
	Secret   string // for HMAC, not for cipher negotiation
}

// SendHandshake sends the local handshake (ID + VERSION + CIPHER).
func (n *Negotiator) SendHandshake(w *Writer) error {
	if n.MyOnion != "" {
		if err := w.Write(NewMessage(TypeID, n.MyOnion)); err != nil {
			return fmt.Errorf("send ID: %w", err)
		}
	}
	if n.Version != "" {
		if err := w.Write(NewMessage(TypeVersion, n.Version)); err != nil {
			return fmt.Errorf("send VERSION: %w", err)
		}
	}
	if n.MyCipher != "" {
		if err := w.Write(NewMessage(TypeCipher, n.MyCipher)); err != nil {
			return fmt.Errorf("send CIPHER: %w", err)
		}
	}
	return nil
}

// ReadHandshake reads the remote handshake, populating HandshakeState.
// Stops after collecting ID + CIPHER (the essential fields) or after
// encountering a non-handshake message. VERSION is optional.
func (n *Negotiator) ReadHandshake(r *Reader, timeoutSeconds int) (*HandshakeState, error) {
	hs := &HandshakeState{}

	for i := 0; i < 8; i++ { // Read up to 8 lines (covers ID, VERSION, CIPHER + optional RELAY, GROUP)
		msg, err := r.Read()
		if err != nil {
			if err == io.EOF {
				break
			}
			return hs, err
		}
		if msg == nil {
			continue
		}

		switch msg.Type {
		case TypeID:
			hs.PeerID = msg.Payload
		case TypeVersion:
			hs.PeerVersion = msg.Payload
		case TypeCipher:
			hs.PeerCipher = msg.Payload
			// CIPHER is the last standard handshake message — we're done
			hs.Complete = true
			return hs, nil
		case TypeRelay:
			hs.IsRelay = true
			hs.Complete = true
			return hs, nil
		case TypeGroup:
			hs.Complete = true
			return hs, nil
		default:
			// Not a handshake message — data is already flowing, stop
			hs.Complete = true
			return hs, nil
		}
	}

	hs.Complete = true
	return hs, nil
}
