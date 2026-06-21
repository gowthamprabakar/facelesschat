package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/terminalphone-chat/core/crypto"
	"github.com/terminalphone-chat/core/protocol"
	"github.com/terminalphone-chat/core/queue"
	"github.com/terminalphone-chat/core/storage"
	"github.com/terminalphone-chat/core/tor"
	"github.com/terminalphone-chat/core/transport"
)

const defaultCipher = "aes-256-cbc"

// maxTextBytes is the raw text message size limit (spec: 4 KB). Enforced at
// send time; the receiver also rejects oversized SYNC payloads.
const maxTextBytes = 4096

// maxTextB64 is the base64 ceiling for a 4 KB text payload (incl. OpenSSL salt
// header). The receiver REJECTs any text MSG/SYNC larger than this.
const maxTextB64 = 5500

func main() {
	if len(os.Args) < 2 {
		runTUI()
		return
	}

	switch os.Args[1] {
	case "daemon":
		runDaemonCmd()
	case "crypto-encrypt":
		runCryptoEncrypt()
	case "crypto-decrypt":
		runCryptoDecrypt()
	case "script":
		runScript()
	case "identity":
		if len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "Usage: tpchat identity <export|import> [args]")
			os.Exit(1)
		}
		switch os.Args[2] {
		case "export":
			runIdentityExport()
		case "import":
			runIdentityImport()
		default:
			fmt.Fprintf(os.Stderr, "Unknown identity subcommand: %s\n", os.Args[2])
			os.Exit(1)
		}
	case "help", "-h", "--help":
		printUsage()
	default:
		// Assume --flags style (backward compat with Phase 0)
		runTUI()
	}
}

func printUsage() {
	fmt.Println(`TerminalPhone Chat — tnchat

Usage:
  tpchat                  Interactive TUI
  tpchat daemon           Run as headless daemon
  tpchat script           Script mode (commands from stdin)
  tpchat crypto-encrypt   Encrypt file (OpenSSL-compatible AES-256-CBC)
  tpchat crypto-decrypt   Decrypt file (OpenSSL-compatible AES-256-CBC)
  tpchat identity export  Export onion secret key (base64 to stdout)
  tpchat identity import  Import onion secret key from file
  tpchat help             This help

Script mode commands (one per line):
  listen                  Start Tor and print onion address
  add-contact <onion> <secret>
  send <onion> <text>
  dump-log <onion>
  quit`)
}

// ============================================================================
// TUI MODE
// ============================================================================

var (
	tuiDataDir string
	tuiSocks   int
	tuiPort    int
)

func runTUI() {
	home, _ := os.UserHomeDir()
	fs := flag.NewFlagSet("tpchat", flag.ExitOnError)
	fs.StringVar(&tuiDataDir, "datadir", home+"/.terminalphone", "Data directory")
	fs.IntVar(&tuiSocks, "socks", tor.DefaultSocksPort, "Tor SOCKS5 port")
	fs.IntVar(&tuiPort, "port", tor.DefaultListenPort, "Local TCP target for the onion service (peers always dial :7777)")
	fs.Parse(os.Args[1:])

	p := tea.NewProgram(initialModel())
	if _, err := p.Run(); err != nil {
		log.Fatalf("TUI error: %v", err)
	}
}

func resolveSecret(store *storage.Store, onion string) (string, error) {
	secret, err := store.SecretFor(onion)
	if err != nil {
		return "", fmt.Errorf("no shared secret for %s — use 'add-contact %s <secret>' first", onion, onion)
	}
	return secret, nil
}

func idleTimeout() time.Duration {
	if s := os.Getenv("TPCHAT_IDLE_TIMEOUT_SEC"); s != "" {
		var v int
		if _, err := fmt.Sscanf(s, "%d", &v); err == nil {
			return time.Duration(v) * time.Second
		}
	}
	return 30 * time.Minute
}

type model struct {
	ctx    context.Context
	cancel context.CancelFunc
	svc    *tor.Service
	store  *storage.Store
	ln     *transport.Listener
	dialer *transport.Dialer

	screen   string
	contacts []string
	messages []*storage.Message
	input    string
	status   string
	convWith string

	width  int
	height int
	events chan tea.Msg
}

type torReadyMsg struct{ onion string }
type msgReceived struct{ msg *storage.Message }
type statusMsg string

func initialModel() *model {
	ctx, cancel := context.WithCancel(context.Background())
	m := &model{
		ctx:    ctx,
		cancel: cancel,
		screen: "menu",
		status: "Starting...",
		events: make(chan tea.Msg, 100),
	}
	go m.startTor()
	return m
}

func (m *model) startTor() {
	var err error
	m.svc, err = tor.Start(m.ctx, &tor.StartConfig{
		IdentityDir: tuiDataDir + "/identity",
		DataDir:     tuiDataDir + "/tor",
		SocksPort:   tuiSocks,
		ListenPort:  tuiPort,
	})
	if err != nil {
		m.events <- statusMsg(fmt.Sprintf("Tor error: %v", err))
		return
	}

	m.store, err = storage.NewStore(tuiDataDir)
	if err != nil {
		m.events <- statusMsg(fmt.Sprintf("Storage error: %v", err))
		return
	}

	m.ln, err = transport.StartListener(m.svc, tuiPort, m.svc.OnionID(), defaultCipher, "")
	if err != nil {
		m.events <- statusMsg(fmt.Sprintf("Listener error: %v", err))
		return
	}

	m.dialer = transport.NewDialer(m.svc, m.svc.OnionID(), defaultCipher)

	contacts, _ := m.store.ListConvs()
	m.contacts = contacts

	// Flush queued outgoing messages to peers as they come online.
	go queue.NewWorker(m.store, m.dialer).Run(m.ctx)

	go m.acceptLoop()
	m.events <- torReadyMsg{onion: m.svc.OnionID()}
}

func (m *model) acceptLoop() {
	for {
		session, err := m.ln.Accept(m.ctx)
		if err != nil {
			if m.ctx.Err() != nil {
				return
			}
			m.events <- statusMsg(fmt.Sprintf("Accept error: %v", err))
			continue
		}
		go m.handleSession(session)
	}
}

func (m *model) handleSession(session *transport.Session) {
	peerOnion := session.Onion
	if peerOnion == "" {
		peerOnion = "unknown"
	}
	_ = m.store.InitConv(peerOnion, nil)
	peerSecret, secErr := resolveSecret(m.store, peerOnion)
	if secErr != nil {
		m.events <- statusMsg(fmt.Sprintf("Secret error: %v", secErr))
		return
	}

	found := false
	for _, c := range m.contacts {
		if c == peerOnion {
			found = true
			break
		}
	}
	if !found {
		m.contacts = append(m.contacts, peerOnion)
		m.events <- statusMsg("new_contact:" + peerOnion)
	}

	for {
		session.SetReadDeadline(time.Now().Add(idleTimeout()))
		msg, err := session.Recv()
		if err != nil {
			if err != io.EOF {
				m.events <- statusMsg(fmt.Sprintf("Recv error: %v", err))
			}
			return
		}

		switch msg.Type {
		case protocol.TypeMSG:
			encBytes, _ := base64.StdEncoding.DecodeString(msg.Payload)
			plain, err := crypto.Decrypt(encBytes, peerSecret)
			if err != nil {
				m.events <- statusMsg(fmt.Sprintf("Decrypt error: %v", err))
				continue
			}
			now := time.Now().UnixMilli()
			stored := &storage.Message{
				ID:     fmt.Sprintf("%x", time.Now().UnixNano()),
				Dir:    "in",
				Type:   "text",
				Body:   string(plain),
				TS:     now,
				Status: storage.StatusDelivered,
			}
			m.store.AppendMessage(peerOnion, stored)
			m.events <- msgReceived{msg: stored}
			session.SendAck(stored.ID)

		case protocol.TypeSync:
			// SYNC:<msg_id>:<type>:<ts>:<b64_payload> — offline-delivered message.
			// ponytail: mirrors handleDaemonSession's SYNC path; unify if a 3rd consumer appears.
			fields := msg.Fields
			if len(fields) < 4 {
				continue
			}
			syncID, syncType := fields[0], fields[1]
			var syncTS int64
			fmt.Sscanf(fields[2], "%d", &syncTS)

			if syncType == "text" && len(fields[3]) > maxTextB64 {
				session.WriteMessage(protocol.NewMessage(protocol.TypeReject,
					fmt.Sprintf("%s:%s", syncID, "size_exceeded")))
				continue
			}

			existing, _ := m.store.ReadMessages(peerOnion)
			dup := false
			for _, em := range existing {
				if em.ID == syncID {
					dup = true
					break
				}
			}
			if dup {
				session.SendAck(syncID)
				continue
			}

			encBytes, err := base64.StdEncoding.DecodeString(fields[3])
			if err != nil {
				continue
			}
			plain, err := crypto.Decrypt(encBytes, peerSecret)
			if err != nil {
				continue
			}
			stored := &storage.Message{
				ID: syncID, Dir: "in", Type: syncType, TS: syncTS,
				Status: storage.StatusDelivered,
			}
			if syncType == "text" {
				stored.Body = string(plain)
			}
			m.store.AppendMessage(peerOnion, stored)
			m.events <- msgReceived{msg: stored}
			session.SendAck(stored.ID)

		case protocol.TypeACK:
			m.store.RemoveFromQueue(peerOnion, msg.Payload)
			delivered := &storage.Message{
				ID: msg.Payload, Dir: "out", Status: storage.StatusDelivered,
				TS: time.Now().UnixMilli(),
			}
			m.store.AppendMessage(peerOnion, delivered)
			m.events <- msgReceived{msg: delivered}

		case protocol.TypeReject:
			if f := msg.Fields; len(f) >= 2 {
				m.store.RemoveFromQueue(peerOnion, f[0])
				failed := &storage.Message{
					ID: f[0], Dir: "out", Status: storage.StatusFailed,
					Body: "REJECT: " + f[1], TS: time.Now().UnixMilli(),
				}
				m.store.AppendMessage(peerOnion, failed)
				m.events <- msgReceived{msg: failed}
			}

		case protocol.TypePing:
			session.SendPing()

		case protocol.TypeHangup, protocol.TypeBye:
			return
		}
	}
}

func (m *model) sendMessage(text string) {
	if m.convWith == "" {
		m.status = "No conversation selected"
		return
	}
	if len(text) > maxTextBytes {
		m.status = fmt.Sprintf("Message too long (%d > %d bytes)", len(text), maxTextBytes)
		return
	}
	now := time.Now().UnixMilli()
	msgID := storage.GenerateMsgID(m.svc.OnionID())
	stored := &storage.Message{
		ID:     msgID,
		Dir:    "out",
		Type:   "text",
		Body:   text,
		TS:     now,
		Status: storage.StatusPending,
	}
	m.store.InitConv(m.convWith, nil)
	m.store.AppendMessage(m.convWith, stored)
	m.messages = append(m.messages, stored)

	go func() {
		secret, secErr := resolveSecret(m.store, m.convWith)
		if secErr != nil {
			m.events <- statusMsg(fmt.Sprintf("Secret error: %v", secErr))
			return
		}
		session, err := m.dialer.Dial(m.ctx, tor.DialAddr(m.convWith), secret)
		if err != nil {
			m.store.AppendQueue(m.convWith, stored)
			m.events <- statusMsg(fmt.Sprintf("Queued (peer offline): %v", err))
			return
		}
		if err := session.SendMessage(text); err != nil {
			m.store.AppendQueue(m.convWith, stored)
			m.events <- statusMsg(fmt.Sprintf("Send failed: %v", err))
			session.Close()
			return
		}
		stored.Status = storage.StatusSent
		m.store.AppendMessage(m.convWith, stored)
		m.events <- msgReceived{msg: stored}
		time.Sleep(2 * time.Second)
		session.Close()
	}()
}

func (m *model) Init() tea.Cmd         { return m.waitForEvent }
func (m *model) waitForEvent() tea.Msg { return <-m.events }

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		return m.handleKey(msg)
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil
	case torReadyMsg:
		m.status = fmt.Sprintf("Ready — %s.onion:7777", msg.onion)
		return m, m.waitForEvent
	case msgReceived:
		if m.screen == "chat" {
			found := false
			for _, existing := range m.messages {
				if existing.ID == msg.msg.ID {
					found = true
					existing.Status = msg.msg.Status
					break
				}
			}
			if !found {
				m.messages = append(m.messages, msg.msg)
			}
		}
		return m, m.waitForEvent
	case statusMsg:
		s := string(msg)
		if strings.HasPrefix(s, "new_contact:") {
			m.contacts, _ = m.store.ListConvs()
		} else {
			m.status = s
		}
		return m, m.waitForEvent
	}
	return m, m.waitForEvent
}

func (m *model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "ctrl+d":
		m.cancel()
		if m.ln != nil {
			m.ln.Close()
		}
		if m.svc != nil {
			m.svc.Stop()
		}
		return m, tea.Quit
	case "esc":
		if m.screen == "chat" {
			m.screen = "menu"
			m.messages = nil
			m.convWith = ""
		}
		return m, m.waitForEvent
	case "enter":
		if m.screen == "menu" && m.input != "" {
			m.convWith = strings.TrimSpace(m.input)
			m.screen = "chat"
			m.input = ""
			m.status = "Connected to " + m.convWith
			msgs, _ := m.store.ReadMessages(m.convWith)
			m.messages = msgs
		} else if m.screen == "chat" && m.input != "" {
			m.sendMessage(m.input)
			m.input = ""
		}
		return m, m.waitForEvent
	case "backspace":
		if len(m.input) > 0 {
			m.input = m.input[:len(m.input)-1]
		}
		return m, m.waitForEvent
	default:
		if len(msg.Runes) == 1 && msg.Runes[0] >= 32 {
			m.input += string(msg.Runes)
		}
		return m, m.waitForEvent
	}
}

func (m *model) View() string {
	if m.svc == nil {
		return lipgloss.NewStyle().Padding(1).Render("Starting Tor...")
	}
	if m.screen == "menu" {
		return m.viewMenu()
	}
	return m.viewChat()
}

func (m *model) viewMenu() string {
	title := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("99")).Render("TerminalPhone Chat")
	status := lipgloss.NewStyle().Foreground(lipgloss.Color("245")).Render(m.status)

	var contactList string
	if len(m.contacts) == 0 {
		contactList = lipgloss.NewStyle().Foreground(lipgloss.Color("245")).Render("  No contacts yet")
	} else {
		for _, c := range m.contacts {
			contactList += fmt.Sprintf("  %s\n", c)
		}
	}
	input := lipgloss.NewStyle().Foreground(lipgloss.Color("252")).Render("> " + m.input + "_")

	return fmt.Sprintf("%s\n\n%s\n\nContacts:\n%s\n\n%s\n\nEnter .onion to chat, Esc to quit\n",
		title, status, contactList, input)
}

func (m *model) viewChat() string {
	title := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("99")).Render("Chat — " + m.convWith)
	status := lipgloss.NewStyle().Foreground(lipgloss.Color("245")).Render(m.status)

	var history string
	for _, msg := range m.messages {
		prefix := "< "
		color := lipgloss.Color("252")
		if msg.Dir == "out" {
			prefix = "> "
			color = lipgloss.Color("117")
		}
		switch msg.Type {
		case "text":
			history += lipgloss.NewStyle().Foreground(color).Render(prefix+msg.Body) + "\n"
		case "voice":
			history += lipgloss.NewStyle().Foreground(color).Render(fmt.Sprintf("%s[voice note: %ds]", prefix, msg.Duration)) + "\n"
		case "image":
			history += lipgloss.NewStyle().Foreground(color).Render(fmt.Sprintf("%s[image: %s]", prefix, msg.File)) + "\n"
		}
	}
	input := lipgloss.NewStyle().Foreground(lipgloss.Color("252")).Render("> " + m.input + "_")

	return fmt.Sprintf("%s\n%s\n\n%s\n\n%s\n\nEsc to go back",
		title, status, history, input)
}

// ============================================================================
// DAEMON MODE
// ============================================================================

func runDaemonCmd() {
	var dataDir, socksPort, listenPort string
	home, _ := os.UserHomeDir()
	fs := flag.NewFlagSet("daemon", flag.ExitOnError)
	fs.StringVar(&dataDir, "datadir", home+"/.terminalphone", "Data directory")
	fs.StringVar(&socksPort, "socks", "9050", "Tor SOCKS5 port")
	fs.StringVar(&listenPort, "port", "7777", "Local TCP target for the onion service (peers always dial :7777)")
	fs.Parse(os.Args[2:])

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt)
	go func() {
		<-sigCh
		log.Println("Shutting down daemon...")
		cancel()
	}()

	svc, err := tor.Start(ctx, &tor.StartConfig{
		IdentityDir: dataDir + "/identity",
		DataDir:     dataDir + "/tor",
		SocksPort:   atoi(socksPort, tor.DefaultSocksPort),
		ListenPort:  atoi(listenPort, tor.DefaultListenPort),
	})
	if err != nil {
		log.Fatalf("Tor: %v", err)
	}
	defer svc.Stop()

	store, err := storage.NewStore(dataDir)
	if err != nil {
		log.Fatalf("Storage: %v", err)
	}

	ln, err := transport.StartListener(svc, atoi(listenPort, tor.DefaultListenPort), svc.OnionID(), defaultCipher, "")
	if err != nil {
		log.Fatalf("Listener: %v", err)
	}
	defer ln.Close()

	// Start retry worker
	dialer := transport.NewDialer(svc, svc.OnionID(), defaultCipher)
	rw := queue.NewWorker(store, dialer)
	go rw.Run(ctx)

	log.Printf("Daemon ready — %s.onion:7777", svc.OnionID())

	for ctx.Err() == nil {
		session, err := ln.Accept(ctx)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			continue
		}
		go handleDaemonSession(session, store)
	}
}

func handleDaemonSession(session *transport.Session, store *storage.Store) {
	defer session.Close()
	peerOnion := session.Onion
	if peerOnion == "" {
		peerOnion = "unknown"
	}
	store.InitConv(peerOnion, nil)
	peerSecret, secErr := resolveSecret(store, peerOnion)
	if secErr != nil {
		log.Printf("[%s] %v", peerOnion, secErr)
		return
	}

	// After handshake, if peer is v2, drain our queue (SYNC)
	if session.IsV2() {
		q, _ := store.ReadQueue(peerOnion)
		for _, pending := range q {
			enc, _ := crypto.Encrypt([]byte(pending.Body), peerSecret)
			b64 := base64.StdEncoding.EncodeToString(enc)
			syncPayload := fmt.Sprintf("%s:%s:%d:%s", pending.ID, pending.Type, pending.TS, b64)
			session.WriteMessage(protocol.NewMessage(protocol.TypeSync, syncPayload))
		}
	}

	for {
		session.SetReadDeadline(time.Now().Add(idleTimeout()))
		msg, err := session.Recv()
		if err != nil {
			log.Printf("[%s] session closed: %v", peerOnion, err)
			return
		}

		switch msg.Type {
		case protocol.TypeMSG:
			// Size check: max 4 KB raw → ~5.5 KB base64
			if len(msg.Payload) > maxTextB64 {
				log.Printf("[%s] REJECT size_exceeded sending to peer", peerOnion)
				session.WriteMessage(protocol.NewMessage(protocol.TypeReject,
					fmt.Sprintf("%s:%s", "unknown", "size_exceeded")))
				continue
			}
			encBytes, err := base64.StdEncoding.DecodeString(msg.Payload)
			if err != nil {
				continue
			}
			plain, err := crypto.Decrypt(encBytes, peerSecret)
			if err != nil {
				continue
			}
			log.Printf("[%s] %s", peerOnion, string(plain))
			now := time.Now().UnixMilli()
			stored := &storage.Message{
				ID:     fmt.Sprintf("%x", now),
				Dir:    "in",
				Type:   "text",
				Body:   string(plain),
				TS:     now,
				Status: storage.StatusDelivered,
			}
			store.AppendMessage(peerOnion, stored)
			session.SendAck(stored.ID)

		case protocol.TypeSync:
			// SYNC:<msg_id>:<type>:<ts>:<b64_payload>
			fields := msg.Fields
			if len(fields) < 4 {
				continue
			}
			syncID := fields[0]
			syncType := fields[1]
			var syncTS int64
			fmt.Sscanf(fields[2], "%d", &syncTS)

			// Size guard (text only for now): 4 KB raw ≈ 5.5 KB base64.
			// REJECT carries the real msg id so the sender can correlate and stop retrying.
			if syncType == "text" && len(fields[3]) > maxTextB64 {
				log.Printf("[%s] REJECT %s size_exceeded", peerOnion, syncID)
				session.WriteMessage(protocol.NewMessage(protocol.TypeReject,
					fmt.Sprintf("%s:%s", syncID, "size_exceeded")))
				continue
			}

			// Dedup check
			existing, _ := store.ReadMessages(peerOnion)
			isDup := false
			for _, em := range existing {
				if em.ID == syncID {
					isDup = true
					break
				}
			}
			if isDup {
				session.SendAck(syncID)
				continue
			}

			// Decrypt
			b64Payload := fields[3]
			encBytes, err := base64.StdEncoding.DecodeString(b64Payload)
			if err != nil {
				continue
			}
			plain, err := crypto.Decrypt(encBytes, peerSecret)
			if err != nil {
				continue
			}

			stored := &storage.Message{
				ID:     syncID,
				Dir:    "in",
				Type:   syncType,
				TS:     syncTS,
				Status: storage.StatusDelivered,
			}
			if syncType == "text" {
				stored.Body = string(plain)
			}
			store.AppendMessage(peerOnion, stored)
			session.SendAck(stored.ID)

		case protocol.TypeACK:
			// ACK for our outgoing message — remove from queue
			store.RemoveFromQueue(peerOnion, msg.Payload)
			store.AppendMessage(peerOnion, &storage.Message{
				ID: msg.Payload, Dir: "out", Status: storage.StatusDelivered,
				TS: time.Now().UnixMilli(),
			})
			log.Printf("[%s] ACK received for %s", peerOnion, msg.Payload)

		case protocol.TypeReject:
			fields := msg.Fields
			if len(fields) >= 2 {
				rejectID := fields[0]
				reason := fields[1]
				log.Printf("[%s] REJECT: %s reason=%s", peerOnion, rejectID, reason)
				store.RemoveFromQueue(peerOnion, rejectID)
				store.AppendMessage(peerOnion, &storage.Message{
					ID: rejectID, Dir: "out", Status: storage.StatusFailed,
					Body: "REJECT: " + reason, TS: time.Now().UnixMilli(),
				})
			}

		case protocol.TypePing:
			session.SendPing()

		case protocol.TypeHangup, protocol.TypeBye:
			return
		}
	}
}

// ============================================================================
// CRYPTO ENCRYPT / DECRYPT (for Bash interop testing)
// ============================================================================

func runCryptoEncrypt() {
	var secret, inFile, outFile string
	fs := flag.NewFlagSet("crypto-encrypt", flag.ExitOnError)
	fs.StringVar(&secret, "secret", "", "Shared secret (required)")
	fs.StringVar(&inFile, "in", "", "Input file (plaintext)")
	fs.StringVar(&outFile, "out", "", "Output file (encrypted)")
	fs.Parse(os.Args[2:])

	if secret == "" || inFile == "" || outFile == "" {
		fmt.Fprintln(os.Stderr, "Usage: tpchat crypto-encrypt --secret S --in FILE --out FILE")
		os.Exit(1)
	}

	plain, err := os.ReadFile(inFile)
	if err != nil {
		log.Fatalf("Read input: %v", err)
	}

	enc, err := crypto.Encrypt(plain, secret)
	if err != nil {
		log.Fatalf("Encrypt: %v", err)
	}

	if err := os.WriteFile(outFile, enc, 0600); err != nil {
		log.Fatalf("Write output: %v", err)
	}

	fmt.Printf("Encrypted %d bytes → %d bytes (%s)\n", len(plain), len(enc), outFile)
}

func runCryptoDecrypt() {
	var secret, inFile, outFile string
	fs := flag.NewFlagSet("crypto-decrypt", flag.ExitOnError)
	fs.StringVar(&secret, "secret", "", "Shared secret (required)")
	fs.StringVar(&inFile, "in", "", "Input file (encrypted)")
	fs.StringVar(&outFile, "out", "", "Output file (decrypted)")
	fs.Parse(os.Args[2:])

	if secret == "" || inFile == "" || outFile == "" {
		fmt.Fprintln(os.Stderr, "Usage: tpchat crypto-decrypt --secret S --in FILE --out FILE")
		os.Exit(1)
	}

	enc, err := os.ReadFile(inFile)
	if err != nil {
		log.Fatalf("Read input: %v", err)
	}

	plain, err := crypto.Decrypt(enc, secret)
	if err != nil {
		log.Fatalf("Decrypt: %v", err)
	}

	if err := os.WriteFile(outFile, plain, 0600); err != nil {
		log.Fatalf("Write output: %v", err)
	}

	fmt.Printf("Decrypted %d bytes → %d bytes (%s)\n", len(enc), len(plain), outFile)
}

// ============================================================================
// SCRIPT MODE (for integration tests)
// ============================================================================

func runScript() {
	var dataDir string
	home, _ := os.UserHomeDir()
	fs := flag.NewFlagSet("script", flag.ExitOnError)
	fs.StringVar(&dataDir, "datadir", home+"/.terminalphone", "Data directory")
	socks := fs.Int("socks", tor.DefaultSocksPort, "Tor SOCKS5 port")
	listenPort := fs.Int("port", tor.DefaultListenPort, "Local TCP target for the onion service (peers always dial :7777)")
	noTor := fs.Bool("no-tor", false, "Skip Tor (use existing SOCKS proxy)")
	torSocks := fs.String("tor-socks", "", "Use existing Tor SOCKS proxy at host:port")
	fs.Parse(os.Args[2:])

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	store, err := storage.NewStore(dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Storage error: %v\n", err)
		os.Exit(1)
	}

	var myOnion string
	var dialer *transport.Dialer

	if *noTor || *torSocks != "" {
		proxyAddr := *torSocks
		if proxyAddr == "" {
			proxyAddr = fmt.Sprintf("127.0.0.1:%d", *socks)
		}
		myOnion = "no-tor-client"
		dialer = transport.NewDialerFromSOCKS(proxyAddr, myOnion, defaultCipher)
		fmt.Fprintf(os.Stderr, "Using existing Tor SOCKS at %s (no local Tor)\n", proxyAddr)
	} else {
		fmt.Fprintln(os.Stderr, "Starting Tor...")
		svc, err := tor.Start(ctx, &tor.StartConfig{
			IdentityDir: dataDir + "/identity",
			DataDir:     dataDir + "/tor",
			SocksPort:   *socks,
			ListenPort:  *listenPort,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "Tor error: %v\n", err)
			os.Exit(1)
		}
		defer svc.Stop()

		myOnion = svc.OnionID()
		dialer = transport.NewDialer(svc, myOnion, defaultCipher)

		ln, err := transport.StartListener(svc, *listenPort, myOnion, defaultCipher, "")
		if err != nil {
			fmt.Fprintf(os.Stderr, "Listener error: %v\n", err)
			os.Exit(1)
		}
		defer ln.Close()

		rw := queue.NewWorker(store, dialer)
		go rw.Run(ctx)

		go func() {
			for {
				session, err := ln.Accept(ctx)
				if err != nil {
					return
				}
				go handleDaemonSession(session, store)
			}
		}()
	}

	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		parts := strings.Fields(line)
		if len(parts) == 0 {
			continue
		}

		switch parts[0] {
		case "listen":
			fmt.Printf("ONION %s.onion\n", myOnion)
			fmt.Fprintf(os.Stderr, "Onion: %s.onion:7777\n", myOnion)

		case "add-contact":
			if len(parts) < 3 {
				fmt.Println("ERROR usage: add-contact <onion> <secret>")
				continue
			}
			onion := strings.TrimSuffix(parts[1], ".onion")
			secret := parts[2]
			meta := &storage.ConversationMeta{
				CreatedAt:   time.Now().UnixMilli(),
				SecretPlain: secret,
			}
			if err := store.InitConv(onion, meta); err != nil {
				fmt.Printf("ERROR add-contact: %v\n", err)
				continue
			}
			if err := store.SetSecret(onion, secret); err != nil {
				fmt.Printf("ERROR storing secret: %v\n", err)
				continue
			}
			fmt.Printf("OK added contact %s\n", onion)

		case "send":
			if len(parts) < 3 {
				fmt.Println("ERROR usage: send <onion> <text>")
				continue
			}
			onion := strings.TrimSuffix(parts[1], ".onion")
			text := strings.Join(parts[2:], " ")
			if len(text) > maxTextBytes {
				fmt.Printf("ERROR message too long (%d > %d bytes)\n", len(text), maxTextBytes)
				continue
			}
			now := time.Now().UnixMilli()
			msgID := storage.GenerateMsgID(myOnion)

			store.InitConv(onion, nil)
			stored := &storage.Message{
				ID:     msgID,
				Dir:    "out",
				Type:   "text",
				Body:   text,
				TS:     now,
				Status: storage.StatusPending,
			}
			store.AppendMessage(onion, stored)

			secret, secErr := resolveSecret(store, onion)
			if secErr != nil {
				fmt.Printf("ERROR no secret for %s: %v\n", onion, secErr)
				continue
			}
			dialCtx, dialCancel := context.WithTimeout(ctx, 15*time.Second)
			session, err := dialer.Dial(dialCtx, tor.DialAddr(onion), secret)
			dialCancel()
			if err != nil {
				store.AppendQueue(onion, stored)
				fmt.Printf("QUEUED %s (peer offline: %v)\n", msgID, err)
				continue
			}

			if err := session.SendMessage(text); err != nil {
				store.AppendQueue(onion, stored)
				fmt.Printf("FAIL %s send error: %v\n", msgID, err)
				session.Close()
				continue
			}

			// Mark as sent
			stored.Status = storage.StatusSent
			store.AppendMessage(onion, stored)

			// Wait for ACK (up to 15 seconds)
			session.SetReadDeadline(time.Now().Add(15 * time.Second))
			ackMsg, ackErr := session.Recv()
			if ackErr == nil && ackMsg != nil && ackMsg.Type == protocol.TypeACK {
				stored.Status = storage.StatusDelivered
				store.AppendMessage(onion, stored)
				fmt.Printf("DELIVERED %s\n", msgID)
			} else {
				fmt.Printf("SENT %s (no ACK: %v)\n", msgID, ackErr)
			}
			session.Close()

		case "send-raw":
			if len(parts) < 3 {
				fmt.Println("ERROR usage: send-raw <onion> <b64payload>")
				continue
			}
			rawOnion := strings.TrimSuffix(parts[1], ".onion")
			b64Payload := parts[2]
			nowRaw := time.Now().UnixMilli()
			msgIDRaw := storage.GenerateMsgID(myOnion)

			store.InitConv(rawOnion, nil)
			storedRaw := &storage.Message{
				ID:     msgIDRaw,
				Dir:    "out",
				Type:   "text",
				Body:   "[raw-payload]",
				TS:     nowRaw,
				Status: storage.StatusPending,
			}
			store.AppendMessage(rawOnion, storedRaw)

			secret2, secErr2 := resolveSecret(store, rawOnion)
			if secErr2 != nil {
				fmt.Printf("ERROR no secret for %s: %v\n", rawOnion, secErr2)
				continue
			}
			dialCtx2, dialCancel2 := context.WithTimeout(ctx, 15*time.Second)
			sess2, dialErr := dialer.Dial(dialCtx2, tor.DialAddr(rawOnion), secret2)
			dialCancel2()
			if dialErr != nil {
				store.AppendQueue(rawOnion, storedRaw)
				fmt.Printf("QUEUED %s (peer offline): %v\n", msgIDRaw, dialErr)
				continue
			}
			rawMsg := protocol.NewMessage(protocol.TypeMSG, b64Payload)
			if err := sess2.WriteMessage(rawMsg); err != nil {
				fmt.Printf("FAIL %s send-raw error: %v\n", msgIDRaw, err)
				sess2.Close()
				continue
			}
			sess2.SetReadDeadline(time.Now().Add(15 * time.Second))
			respMsg, respErr := sess2.Recv()
			if respErr == nil && respMsg != nil {
				switch respMsg.Type {
				case protocol.TypeACK:
					storedRaw.Status = storage.StatusDelivered
					store.AppendMessage(rawOnion, storedRaw)
					fmt.Printf("DELIVERED %s\n", msgIDRaw)
				case protocol.TypeReject:
					reason := "unknown"
					if len(respMsg.Fields) >= 2 {
						reason = respMsg.Fields[1]
					}
					storedRaw.Status = storage.StatusFailed
					storedRaw.Body = "REJECT: " + reason
					store.AppendMessage(rawOnion, storedRaw)
					fmt.Printf("REJECTED %s reason=%s\n", msgIDRaw, reason)
				default:
					fmt.Printf("SENT %s (unexpected response: %s)\n", msgIDRaw, respMsg.Type)
				}
			} else {
				fmt.Printf("SENT %s (no response: %v)\n", msgIDRaw, respErr)
			}
			sess2.Close()

		case "dump-log":
			if len(parts) < 2 {
				fmt.Println("ERROR usage: dump-log <onion>")
				continue
			}
			onion := strings.TrimSuffix(parts[1], ".onion")
			msgs, err := store.ReadMessages(onion)
			if err != nil {
				fmt.Printf("ERROR dump-log: %v\n", err)
				continue
			}
			for _, m := range msgs {
				body := m.Body
				if m.Type == "voice" {
					body = fmt.Sprintf("[voice:%ds]", m.Duration)
				} else if m.Type == "image" {
					body = fmt.Sprintf("[image:%s]", m.File)
				}
				fmt.Printf("%s %s %s %s %s\n", m.ID, m.Dir, m.Type, m.Status, body)
			}
			fmt.Println("END")

		case "quit", "exit":
			fmt.Println("OK bye")
			return

		default:
			fmt.Printf("ERROR unknown command: %s\n", parts[0])
		}
	}

	if err := scanner.Err(); err != nil {
		fmt.Fprintf(os.Stderr, "Input error: %v\n", err)
	}
}

// ============================================================================
// IDENTITY EXPORT / IMPORT
// ============================================================================

func runIdentityExport() {
	home, _ := os.UserHomeDir()
	dataDir := home + "/.terminalphone"
	fs := flag.NewFlagSet("identity-export", flag.ExitOnError)
	fs.StringVar(&dataDir, "datadir", dataDir, "Data directory")
	fs.Parse(os.Args[3:])

	keyPath := filepath.Join(dataDir, "identity", "onion_secret_key")
	keyData, err := os.ReadFile(keyPath)
	if err != nil {
		log.Fatalf("Read identity key: %v\n(No identity found — run 'tpchat daemon' first to create one.)", err)
	}
	fmt.Println(base64.StdEncoding.EncodeToString(keyData))
}

func runIdentityImport() {
	home, _ := os.UserHomeDir()
	dataDir := home + "/.terminalphone"
	var force bool
	fs := flag.NewFlagSet("identity-import", flag.ExitOnError)
	fs.StringVar(&dataDir, "datadir", dataDir, "Data directory")
	fs.BoolVar(&force, "force", false, "Overwrite existing identity")
	fs.Parse(os.Args[3:])

	if fs.NArg() < 1 {
		log.Fatalf("Usage: tpchat identity import [--force] <path>\n  path: file containing base64-encoded onion secret key")
	}

	identityDir := filepath.Join(dataDir, "identity")
	keyPath := filepath.Join(identityDir, "onion_secret_key")

	if _, err := os.Stat(keyPath); err == nil && !force {
		log.Fatalf("Identity already exists at %s. Use --force to overwrite.", keyPath)
	}

	b64Data, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		log.Fatalf("Read import file: %v", err)
	}

	keyData, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b64Data)))
	if err != nil {
		log.Fatalf("Decode base64: %v", err)
	}

	if err := os.MkdirAll(identityDir, 0700); err != nil {
		log.Fatalf("Create identity dir: %v", err)
	}
	if err := os.WriteFile(keyPath, keyData, 0600); err != nil {
		log.Fatalf("Write identity key: %v", err)
	}

	fmt.Printf("Identity imported to %s\n", keyPath)
}

// ============================================================================
// HELPERS
// ============================================================================

func atoi(s string, def int) int {
	var n int
	if _, err := fmt.Sscanf(s, "%d", &n); err != nil {
		return def
	}
	return n
}
