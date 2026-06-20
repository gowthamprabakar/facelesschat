// Package transport manages Tor connections and protocol sessions.
// It handles the handshake, message sending/receiving, and connection lifecycle.
package transport

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"log"
	"net"
	"sync"
	"time"

	"github.com/terminalphone-chat/core/crypto"
	"github.com/terminalphone-chat/core/protocol"
	"github.com/terminalphone-chat/core/storage"
	"github.com/terminalphone-chat/core/tor"
)

// Session represents an established protocol session with a peer.
type Session struct {
	Onion     string
	Version   string // "2" or "1"
	Cipher    string
	Secret    string
	conn      net.Conn
	r         *protocol.Reader
	w         *protocol.Writer
	handshake *protocol.HandshakeState
	mu        sync.Mutex
}

// NewSession establishes a protocol session over an existing net.Conn.
// If myOnion is non-empty, sends the local handshake.
func NewSession(conn net.Conn, myOnion, myCipher string, secret string) (*Session, error) {
	s := &Session{
		Cipher: myCipher,
		Secret: secret,
		conn:   conn,
	}

	s.r = protocol.NewReader(conn)
	s.w = protocol.NewWriter(conn)

	// Send our handshake
	n := &protocol.Negotiator{
		MyOnion:  myOnion,
		MyCipher: myCipher,
		Version:  protocol.ProtocolVersion,
	}

	if err := n.SendHandshake(s.w); err != nil {
		conn.Close()
		return nil, fmt.Errorf("send handshake: %w", err)
	}

	// Read remote handshake with a 30-second deadline (Tor can be slow)
	conn.SetReadDeadline(time.Now().Add(30 * time.Second))
	hs, err := n.ReadHandshake(s.r, 30)
	if err != nil && err != io.EOF {
		conn.Close()
		return nil, fmt.Errorf("read handshake: %w", err)
	}
	conn.SetReadDeadline(time.Time{}) // Clear deadline

	if hs != nil {
		s.handshake = hs
		s.Onion = hs.PeerID
		s.Version = hs.PeerVersion
	}

	return s, nil
}

// SendMessage sends an encrypted text message over the session.
func (s *Session) SendMessage(text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Encrypt the text
	enc, err := crypto.Encrypt([]byte(text), s.Secret)
	if err != nil {
		return fmt.Errorf("encrypt: %w", err)
	}

	b64 := base64.StdEncoding.EncodeToString(enc)
	msg := protocol.NewMessage(protocol.TypeMSG, b64)

	return s.w.Write(msg)
}

// SendVoiceNote sends an async voice note (pre-encoded Opus).
func (s *Session) SendVoiceNote(msgID string, durationSec int, opusData []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Encrypt the Opus data
	enc, err := crypto.Encrypt(opusData, s.Secret)
	if err != nil {
		return fmt.Errorf("encrypt: %w", err)
	}

	b64 := base64.StdEncoding.EncodeToString(enc)
	payload := fmt.Sprintf("%s:%d:%s", msgID, durationSec, b64)
	msg := protocol.NewMessage(protocol.TypeVoiceNote, payload)

	return s.w.Write(msg)
}

// SendImage sends an image (pre-compressed WebP/JPEG).
func (s *Session) SendImage(msgID string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Encrypt the image data
	enc, err := crypto.Encrypt(data, s.Secret)
	if err != nil {
		return fmt.Errorf("encrypt: %w", err)
	}

	b64 := base64.StdEncoding.EncodeToString(enc)
	payload := fmt.Sprintf("%s:%s", msgID, b64)
	msg := protocol.NewMessage(protocol.TypeImage, payload)

	return s.w.Write(msg)
}

// SendAck sends an ACK for a received message.
func (s *Session) SendAck(msgID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	msg := protocol.NewMessage(protocol.TypeACK, msgID)
	return s.w.Write(msg)
}

// SendPing sends a keepalive ping.
func (s *Session) SendPing() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	msg := protocol.NewMessage(protocol.TypePing, "")
	return s.w.Write(msg)
}

// SendBye sends a graceful disconnect.
func (s *Session) SendBye() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	msg := protocol.NewMessage(protocol.TypeBye, "")
	return s.w.Write(msg)
}

// WriteMessage writes a protocol message to the session.
func (s *Session) WriteMessage(msg *protocol.Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(msg)
}

// Recv reads and parses the next protocol message.
func (s *Session) Recv() (*protocol.Message, error) {
	msg, err := s.r.Read()
	if err != nil {
		return nil, err
	}
	if msg == nil {
		return nil, io.EOF
	}
	return msg, nil
}

// Close closes the underlying connection.
func (s *Session) Close() error {
	return s.conn.Close()
}

// SetReadDeadline sets the read deadline on the underlying connection.
func (s *Session) SetReadDeadline(t time.Time) error {
	return s.conn.SetReadDeadline(t)
}

// Handshake returns the completed handshake state.
func (s *Session) Handshake() *protocol.HandshakeState {
	return s.handshake
}

// IsV2 returns whether the peer supports v2 protocol.
func (s *Session) IsV2() bool {
	if s.handshake == nil {
		return false
	}
	return s.handshake.PeerIsV2()
}

// Listener accepts incoming Tor connections and wraps them in Sessions.
type Listener struct {
	svc     *tor.Service
	ln      net.Listener
	myOnion string
	cipher  string
	secret  string // default secret (per-conv secrets handled by caller)
}

// StartListener creates a listener bound to the local target port.
func StartListener(svc *tor.Service, port int, myOnion, cipher string, secret string) (*Listener, error) {
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("listen: %w", err)
	}

	return &Listener{
		svc:     svc,
		ln:      ln,
		myOnion: myOnion,
		cipher:  cipher,
		secret:  secret,
	}, nil
}

// Accept accepts an incoming connection and performs the protocol handshake.
func (l *Listener) Accept(ctx context.Context) (*Session, error) {
	conn, err := l.ln.Accept()
	if err != nil {
		return nil, err
	}

	session, err := NewSession(conn, l.myOnion, l.cipher, l.secret)
	if err != nil {
		log.Printf("Handshake failed with incoming connection: %v", err)
		return nil, err
	}

	log.Printf("Accepted session from %s (v%s)", session.Onion, session.Version)
	return session, nil
}

// Close closes the listener.
func (l *Listener) Close() error {
	return l.ln.Close()
}

// Dialer creates outgoing sessions to peers.
type Dialer struct {
	svc        *tor.Service
	socksProxy string // direct SOCKS5 proxy address (bypasses svc when set)
	myOnion    string
	cipher     string
}

// NewDialer creates a new Dialer backed by a Tor service.
func NewDialer(svc *tor.Service, myOnion, cipher string) *Dialer {
	return &Dialer{
		svc:     svc,
		myOnion: myOnion,
		cipher:  cipher,
	}
}

// NewDialerFromSOCKS creates a Dialer that connects through an existing
// SOCKS5 proxy (e.g. a daemon's already-running Tor). No Tor process is started.
// This is intended for testing and CLI-client usage alongside a daemon.
func NewDialerFromSOCKS(socksProxy, myOnion, cipher string) *Dialer {
	return &Dialer{
		socksProxy: socksProxy,
		myOnion:    myOnion,
		cipher:     cipher,
	}
}

// Dial connects to a peer's onion address and performs the handshake.
func (d *Dialer) Dial(ctx context.Context, onionAddr, secret string) (*Session, error) {
	// onionAddr is expected canonical (tor.DialAddr); no per-caller normalization here.
	var conn net.Conn
	var err error
	if d.socksProxy != "" {
		conn, err = tor.DialSOCKS(ctx, d.socksProxy, onionAddr)
	} else {
		conn, err = d.svc.Dial(ctx, onionAddr)
	}
	if err != nil {
		return nil, fmt.Errorf("dial: %w", err)
	}

	session, err := NewSession(conn, d.myOnion, d.cipher, secret)
	if err != nil {
		return nil, fmt.Errorf("handshake: %w", err)
	}

	log.Printf("Connected to %s (v%s)", session.Onion, session.Version)
	return session, nil
}

// MessageHandler is called for each incoming protocol message.
// The session, parsed message, and store are provided.
type MessageHandler func(session *Session, msg *protocol.Message, store *storage.Store) error

// HandleSession processes all incoming messages on a session.
// Calls handler for each message. Blocks until connection closes.
func HandleSession(session *Session, store *storage.Store, handler MessageHandler) error {
	defer session.Close()

	for {
		msg, err := session.Recv()
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return fmt.Errorf("recv: %w", err)
		}
		if msg == nil {
			continue
		}

		if err := handler(session, msg, store); err != nil {
			log.Printf("Handler error for %s: %v", msg.Type, err)
		}
	}
}
