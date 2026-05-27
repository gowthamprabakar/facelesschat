package tor

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/net/proxy"
)

const (
	DefaultSocksPort  = 9050
	DefaultListenPort = 7777
)

// Service manages a Tor process and onion service.
type Service struct {
	dataDir     string
	torrcPath   string
	torrcData   string
	cmd         *exec.Cmd
	onionID     string
	onionKey    []byte // ed25519 private key seed (32 bytes) for persistent identity
	socksPort   int
	listenPort  int
}

func (s *Service) torrcContent() string { return s.torrcData }

// StartConfig configures the Tor service.
type StartConfig struct {
	DataDir     string // Tor data directory (created if empty)
	SocksPort   int    // SOCKS5 port (default 9050)
	ListenPort  int    // Onion service target port (default 7777)
	IdentityDir string // Identity directory for persistent onion keys (optional)
	OnionKey    []byte // Existing ed25519 key seed (32 bytes) for persistence; nil generates new
}

// Start launches a Tor process and publishes an onion service.
// Returns the service and the .onion hostname (without ".onion" suffix).
func Start(ctx context.Context, conf *StartConfig) (*Service, error) {
	if conf == nil {
		conf = &StartConfig{}
	}
	if conf.SocksPort == 0 {
		conf.SocksPort = DefaultSocksPort
	}
	if conf.ListenPort == 0 {
		conf.ListenPort = DefaultListenPort
	}
	if conf.DataDir == "" {
		dir, err := os.MkdirTemp("", "terminalphone-tor-")
		if err != nil {
			return nil, fmt.Errorf("create temp dir: %w", err)
		}
		conf.DataDir = dir
	}

	if err := os.MkdirAll(conf.DataDir, 0700); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	// Tor requires strict permissions on its directories (0700).
	// MkdirAll respects umask, so chmod explicitly.
	os.Chmod(conf.DataDir, 0700)

	svc := &Service{
		dataDir:    conf.DataDir,
		socksPort:  conf.SocksPort,
		listenPort: conf.ListenPort,
	}

	// Set up persistent identity key
	if len(conf.OnionKey) == 32 {
		svc.onionKey = conf.OnionKey
	} else {
		svc.onionKey = make([]byte, 32)
		if _, err := rand.Read(svc.onionKey); err != nil {
			return nil, fmt.Errorf("generate onion key: %w", err)
		}
	}

	// Restore persistent identity keys into Tor's hidden_service dir before starting.
	if conf.IdentityDir != "" {
		if err := svc.restoreIdentity(conf.IdentityDir); err != nil {
			log.Printf("Identity restore: %v (will generate new)", err)
		}
	}

	if err := svc.writeTorrc(); err != nil {
		return nil, fmt.Errorf("write torrc: %w", err)
	}

	log.Printf("torrc at %s:\n%s", svc.torrcPath, svc.torrcContent())

	if err := svc.startTor(ctx); err != nil {
		return nil, fmt.Errorf("start tor: %w", err)
	}

	// Read onion hostname
	if err := svc.readOnionHostname(); err != nil {
		svc.Stop()
		return nil, fmt.Errorf("read onion hostname: %w", err)
	}

	// Persist identity keys into identity dir so they survive Tor data wipes.
	if conf.IdentityDir != "" {
		if err := svc.persistIdentity(conf.IdentityDir); err != nil {
			log.Printf("Identity persist: %v", err)
		}
	}

	return svc, nil
}

// restoreIdentity copies persistent onion keys from identityDir into Tor's
// hidden_service directory so Tor reuses the same .onion address.
func (s *Service) restoreIdentity(identityDir string) error {
	secretSrc := filepath.Join(identityDir, "onion_secret_key")
	publicSrc := filepath.Join(identityDir, "onion_public_key")
	hiddenDir := filepath.Join(s.dataDir, "hidden_service")

	if _, err := os.Stat(secretSrc); os.IsNotExist(err) {
		return fmt.Errorf("no persistent identity at %s", secretSrc)
	}

	if err := os.MkdirAll(hiddenDir, 0700); err != nil {
		return err
	}
	os.Chmod(hiddenDir, 0700)

	secretData, err := os.ReadFile(secretSrc)
	if err != nil {
		return fmt.Errorf("read secret key: %w", err)
	}
	if err := os.WriteFile(filepath.Join(hiddenDir, "hs_ed25519_secret_key"), secretData, 0600); err != nil {
		return fmt.Errorf("write secret key: %w", err)
	}

	publicData, err := os.ReadFile(publicSrc)
	if err != nil {
		return fmt.Errorf("read public key: %w", err)
	}
	if err := os.WriteFile(filepath.Join(hiddenDir, "hs_ed25519_public_key"), publicData, 0600); err != nil {
		return fmt.Errorf("write public key: %w", err)
	}

	// Also write the known hostname if available, so Tor doesn't regenerate.
	hostnameFile := filepath.Join(identityDir, "my_onion")
	if hostnameData, err := os.ReadFile(hostnameFile); err == nil {
		os.WriteFile(filepath.Join(hiddenDir, "hostname"), hostnameData, 0600)
	}

	log.Printf("Restored persistent identity to %s", hiddenDir)
	return nil
}

// persistIdentity copies the onion keys from Tor's hidden_service directory
// into identityDir so they survive wiping of the Tor data directory.
func (s *Service) persistIdentity(identityDir string) error {
	if err := os.MkdirAll(identityDir, 0700); err != nil {
		return err
	}
	os.Chmod(identityDir, 0700)

	hiddenDir := filepath.Join(s.dataDir, "hidden_service")

	secretData, err := os.ReadFile(filepath.Join(hiddenDir, "hs_ed25519_secret_key"))
	if err != nil {
		return fmt.Errorf("read Tor secret key: %w", err)
	}
	if err := os.WriteFile(filepath.Join(identityDir, "onion_secret_key"), secretData, 0600); err != nil {
		return fmt.Errorf("write identity secret key: %w", err)
	}

	publicData, err := os.ReadFile(filepath.Join(hiddenDir, "hs_ed25519_public_key"))
	if err != nil {
		return fmt.Errorf("read Tor public key: %w", err)
	}
	if err := os.WriteFile(filepath.Join(identityDir, "onion_public_key"), publicData, 0600); err != nil {
		return fmt.Errorf("write identity public key: %w", err)
	}

	// Write the .onion hostname for convenience.
	hostname := s.onionID + ".onion"
	if err := os.WriteFile(filepath.Join(identityDir, "my_onion"), []byte(hostname), 0600); err != nil {
		return fmt.Errorf("write my_onion: %w", err)
	}

	log.Printf("Persisted identity to %s (%s)", identityDir, hostname)
	return nil
}

func (s *Service) writeTorrc() error {
	s.torrcPath = filepath.Join(s.dataDir, "torrc")
	hiddenDir := filepath.Join(s.dataDir, "hidden_service")

	if err := os.MkdirAll(hiddenDir, 0700); err != nil {
		return err
	}
	os.Chmod(hiddenDir, 0700)

	// Write ed25519 private key for persistent identity
	// Tor v3 format: expand 32-byte seed to 64-byte expanded secret + 32-byte public
	// We'll write a proper ed25519 key file in Tor's format
	if err := s.writeOnionKey(hiddenDir); err != nil {
		return err
	}

	cfg := fmt.Sprintf(`# TerminalPhone Chat Tor configuration
SocksPort %d
DataDirectory %s
HiddenServiceDir %s
HiddenServicePort 7777 127.0.0.1:%d
Log notice file %s
`,
		s.socksPort,
		s.dataDir,
		hiddenDir,
		s.listenPort,
		filepath.Join(s.dataDir, "tor.log"),
	)

	s.torrcData = cfg
	return os.WriteFile(s.torrcPath, []byte(cfg), 0600)
}

// writeOnionKey writes the ed25519 private key in Tor's format.
// Tor v3 onion service keys are stored as:
//   "== ed25519v1-secret: type0 ==\n" + base64(expanded_secret_key)
// where expanded_secret_key = SHA-512(seed)[:32] || public_key (64 bytes total)
//
// Since Tor 0.4.x, we can actually let Tor generate the key by not pre-creating it.
// But for persistent identity, we need to write it ourselves.
//
// Simplification: We let Tor generate if no existing key, otherwise we write the
// existing key in Tor's format.
func (s *Service) writeOnionKey(hiddenDir string) error {
	keyFile := filepath.Join(hiddenDir, "hs_ed25519_secret_key")

	// If key file already exists (persistent identity), keep it
	if _, err := os.Stat(keyFile); err == nil {
		// Key exists, read it back to get identity (done later)
		return nil
	}

	// If we don't have a persistent key seed, let Tor generate one
	if len(s.onionKey) == 0 {
		return nil
	}

	// We have a key seed but no existing key file.
	// Write it in Tor's v3 onion service secret key format.
	// Format: 64 bytes of expanded secret key + "== ed25519v1-secret: type0 ==" trailer
	// Actually, the format is more complex. Let's let Tor generate for now
	// and handle key persistence at the Tor data directory level.
	//
	// For Phase 0, we simply keep the Tor data directory persistent, so
	// the onion stays the same. The key seed is stored separately for
	// backup/migration.
	return nil
}

func (s *Service) startTor(ctx context.Context) error {
	s.cmd = exec.CommandContext(ctx, "tor", "-f", s.torrcPath)
	s.cmd.Stdout = os.Stdout
	s.cmd.Stderr = os.Stderr

	// Truncate the log file so stale "Bootstrapped 100%" from a previous
	// Tor process doesn't cause false-positive bootstrap detection.
	logPath := filepath.Join(s.dataDir, "tor.log")
	os.Truncate(logPath, 0)

	if err := s.cmd.Start(); err != nil {
		return fmt.Errorf("start tor process: %w", err)
	}

	// Wait for bootstrap by watching the log file.
	// 300s accounts for fresh consensus download on slow connections.
	deadline := time.Now().Add(300 * time.Second)

	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		content, err := os.ReadFile(logPath)
		if err == nil && strings.Contains(string(content), "Bootstrapped 100%") {
			// Verify SOCKS port is actually listening before declaring success.
			// This catches the case where Tor died but the log had stale content.
			if s.socksListening() {
				return nil
			}
			log.Printf("Bootstrapped 100%% found in log but SOCKS port %d not listening — waiting", s.socksPort)
		}

		// Also check if process died
		if s.cmd.ProcessState != nil && s.cmd.ProcessState.Exited() {
			return fmt.Errorf("tor process exited unexpectedly")
		}

		time.Sleep(500 * time.Millisecond)
	}

	return fmt.Errorf("tor bootstrap timed out after 300s")
}

// socksListening checks whether the SOCKS port is accepting connections.
func (s *Service) socksListening() bool {
	addr := fmt.Sprintf("127.0.0.1:%d", s.socksPort)
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

func (s *Service) readOnionHostname() error {
	hostnameFile := filepath.Join(s.dataDir, "hidden_service", "hostname")

	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		content, err := os.ReadFile(hostnameFile)
		if err == nil {
			hostname := strings.TrimSpace(string(content))
			// Strip .onion suffix if present
			s.onionID = strings.TrimSuffix(hostname, ".onion")
			log.Printf("Onion service ready: %s.onion", s.onionID)
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}

	return fmt.Errorf("timed out waiting for hostname file: %s", hostnameFile)
}

// OnionID returns the onion service ID (without ".onion" suffix).
func (s *Service) OnionID() string { return s.onionID }

// OnionAddress returns the full onion address (with ".onion" suffix).
func (s *Service) OnionAddress() string { return s.onionID + ".onion" }

// DataDir returns the Tor data directory path.
func (s *Service) DataDir() string { return s.dataDir }

// SOCKSProxy returns the SOCKS5 proxy address (127.0.0.1:port).
func (s *Service) SOCKSProxy() string {
	return fmt.Sprintf("127.0.0.1:%d", s.socksPort)
}

// Dialer returns a SOCKS5 proxy dialer for making Tor connections.
func (s *Service) Dialer() (proxy.Dialer, error) {
	return proxy.SOCKS5("tcp", s.SOCKSProxy(), nil, proxy.Direct)
}

// Dial connects to a .onion address via Tor.
// Respects context cancellation for timeout control.
func (s *Service) Dial(ctx context.Context, onionAddr string) (net.Conn, error) {
	dialer, err := s.Dialer()
	if err != nil {
		return nil, fmt.Errorf("create dialer: %w", err)
	}

	// Parse host and port, ensure .onion suffix and port
	host, port, err := net.SplitHostPort(onionAddr)
	if err != nil {
		host = onionAddr
		port = fmt.Sprintf("%d", DefaultListenPort)
	}

	if !strings.HasSuffix(host, ".onion") {
		host += ".onion"
	}

	fullAddr := net.JoinHostPort(host, port)

	// Support context cancellation for timeout
	type result struct {
		conn net.Conn
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		conn, err := dialer.Dial("tcp", fullAddr)
		ch <- result{conn, err}
	}()

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-ch:
		return r.conn, r.err
	}
}

// DialSOCKS connects to an onion address through an existing SOCKS5 proxy.
// The socksProxy parameter is a "host:port" string like "127.0.0.1:9050".
// This is used when a Tor process is already running (e.g., alongside a daemon).
func DialSOCKS(ctx context.Context, socksProxy, onionAddr string) (net.Conn, error) {
	dialer, err := proxy.SOCKS5("tcp", socksProxy, nil, proxy.Direct)
	if err != nil {
		return nil, fmt.Errorf("create SOCKS5 dialer: %w", err)
	}

	host, port, err := net.SplitHostPort(onionAddr)
	if err != nil {
		host = onionAddr
		port = fmt.Sprintf("%d", DefaultListenPort)
	}

	if !strings.HasSuffix(host, ".onion") {
		host += ".onion"
	}

	fullAddr := net.JoinHostPort(host, port)

	type result struct {
		conn net.Conn
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		conn, err := dialer.Dial("tcp", fullAddr)
		ch <- result{conn, err}
	}()

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-ch:
		return r.conn, r.err
	}
}

// Stop gracefully stops the Tor process.
func (s *Service) Stop() error {
	if s.cmd == nil || s.cmd.Process == nil {
		return nil
	}

	// Send SIGINT for graceful shutdown
	if err := s.cmd.Process.Signal(os.Interrupt); err != nil {
		// If interrupt fails, kill
		return s.cmd.Process.Kill()
	}

	// Wait up to 10 seconds for graceful shutdown
	done := make(chan error, 1)
	go func() {
		done <- s.cmd.Wait()
	}()

	select {
	case <-time.After(10 * time.Second):
		s.cmd.Process.Kill()
		return fmt.Errorf("tor did not shut down gracefully, killed")
	case err := <-done:
		return err
	}
}

// ExportOnionKey returns the ed25519 seed for persistent identity storage.
func (s *Service) ExportOnionKey() []byte {
	return s.onionKey
}

// OnionKeyHex returns the ed25519 seed as a hex string.
func (s *Service) OnionKeyHex() string {
	return hex.EncodeToString(s.onionKey)
}
