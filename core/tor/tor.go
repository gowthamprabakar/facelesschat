//go:build !android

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

	"github.com/cretz/bine/control"
	bineTor "github.com/cretz/bine/tor"
	"golang.org/x/net/proxy"
)

const (
	DefaultSocksPort  = 9050
	DefaultListenPort = 7777
)

// Service manages a Tor process (via bine) and its onion service.
type Service struct {
	t          *bineTor.Tor
	dataDir    string
	onionID    string
	onionKey   []byte // ed25519 private key seed (32 bytes) for persistent identity
	socksPort  int
	listenPort int
}

// StartConfig configures the Tor service.
type StartConfig struct {
	DataDir     string
	SocksPort   int
	ListenPort  int
	IdentityDir string
	OnionKey    []byte
	TorPath     string // optional override for the tor binary path
}

// findTorBinary locates the system Tor binary.
func findTorBinary() (string, error) {
	if path := os.Getenv("TPCHAT_TOR_PATH"); path != "" {
		if _, err := os.Stat(path); err == nil {
			return path, nil
		}
		log.Printf("TPCHAT_TOR_PATH=%s not found, trying other paths", path)
	}
	for _, p := range []string{
		"/opt/homebrew/bin/tor",
		"/usr/local/bin/tor",
		"/usr/bin/tor",
		"/usr/sbin/tor",
	} {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	path, err := exec.LookPath("tor")
	if err != nil {
		return "", fmt.Errorf(
			"Tor binary not found. Install Tor:\n" +
				"  macOS:   brew install tor\n" +
				"  Debian/Ubuntu: apt install tor\n" +
				"Or set TPCHAT_TOR_PATH to the tor binary location.")
	}
	return path, nil
}

// Start launches a Tor process and publishes an onion service.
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
	os.Chmod(conf.DataDir, 0700)

	svc := &Service{
		dataDir:    conf.DataDir,
		socksPort:  conf.SocksPort,
		listenPort: conf.ListenPort,
	}

	if len(conf.OnionKey) == 32 {
		svc.onionKey = conf.OnionKey
	} else {
		svc.onionKey = make([]byte, 32)
		if _, err := rand.Read(svc.onionKey); err != nil {
			return nil, fmt.Errorf("generate onion key: %w", err)
		}
	}

	// Restore persistent identity into Tor's hidden_service dir before starting.
	if conf.IdentityDir != "" {
		svc.restoreIdentity(conf.IdentityDir)
	}

	torPath := conf.TorPath
	if torPath == "" {
		var err error
		torPath, err = findTorBinary()
		if err != nil {
			return nil, err
		}
	}
	log.Printf("Using Tor binary: %s", torPath)

	// Write torrc with our configuration.
	hiddenDir := filepath.Join(conf.DataDir, "hidden_service")
	if err := os.MkdirAll(hiddenDir, 0700); err != nil {
		return nil, fmt.Errorf("create hidden_service dir: %w", err)
	}
	os.Chmod(hiddenDir, 0700)

	torrcPath := filepath.Join(conf.DataDir, "torrc")
	torrc := fmt.Sprintf(`SocksPort %d
HiddenServiceDir %s
HiddenServicePort %d 127.0.0.1:%d
Log notice file %s
`,
		conf.SocksPort,
		hiddenDir,
		OnionPort,
		conf.ListenPort,
		filepath.Join(conf.DataDir, "tor.log"),
	)
	if err := os.WriteFile(torrcPath, []byte(torrc), 0600); err != nil {
		return nil, fmt.Errorf("write torrc: %w", err)
	}

	// Start Tor via bine with our torrc.
	t, err := bineTor.Start(ctx, &bineTor.StartConf{
		ExePath:         torPath,
		TorrcFile:       torrcPath,
		DataDir:         conf.DataDir,
		DebugWriter:     os.Stderr,
		NoAutoSocksPort: true,
		EnableNetwork:   true,
	})
	if err != nil {
		return nil, fmt.Errorf("start Tor: %w", err)
	}
	svc.t = t

	// Wait for bootstrap via control port.
	if err := svc.waitForBootstrap(ctx); err != nil {
		t.Close()
		return nil, fmt.Errorf("bootstrap: %w", err)
	}

	// Read the onion hostname.
	if err := svc.readOnionHostname(); err != nil {
		t.Close()
		return nil, fmt.Errorf("read onion hostname: %w", err)
	}

	log.Printf("Onion service ready: %s.onion", svc.onionID)

	// Persist identity.
	if conf.IdentityDir != "" {
		if err := svc.persistIdentity(conf.IdentityDir); err != nil {
			log.Printf("Identity persist: %v", err)
		}
	}

	return svc, nil
}

// waitForBootstrap polls Tor's control port for bootstrap status.
func (s *Service) waitForBootstrap(ctx context.Context) error {
	deadline := time.Now().Add(300 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		resp, err := s.t.Control.GetInfo("status/bootstrap-phase")
		if err == nil {
			for _, kv := range resp {
				if kv.Key == "status/bootstrap-phase" {
					log.Printf("Tor bootstrap: %s", kv.Val)
					if strings.Contains(kv.Val, "PROGRESS=100") {
						if s.socksListening() {
							return nil
						}
					}
				}
			}
		}

		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("bootstrap timed out after 300s")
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
			s.onionID = strings.TrimSuffix(hostname, ".onion")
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

// Dialer returns a SOCKS5 proxy dialer.
func (s *Service) Dialer() (proxy.Dialer, error) {
	return proxy.SOCKS5("tcp", s.SOCKSProxy(), nil, proxy.Direct)
}

// Dial connects to a .onion address via Tor.
func (s *Service) Dial(ctx context.Context, onionAddr string) (net.Conn, error) {
	dialer, err := s.Dialer()
	if err != nil {
		return nil, fmt.Errorf("create dialer: %w", err)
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

// DialSOCKS connects to an onion address through an existing SOCKS5 proxy.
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

// Stop gracefully shuts down the Tor process.
func (s *Service) Stop() error {
	if s.t != nil {
		return s.t.Close()
	}
	return nil
}

// ExportOnionKey returns the ed25519 seed for persistent identity.
func (s *Service) ExportOnionKey() []byte {
	return s.onionKey
}

// OnionKeyHex returns the ed25519 seed as a hex string.
func (s *Service) OnionKeyHex() string {
	return hex.EncodeToString(s.onionKey)
}

// restoreIdentity copies persistent onion keys into Tor's hidden_service dir.
func (s *Service) restoreIdentity(identityDir string) {
	secretSrc := filepath.Join(identityDir, "onion_secret_key")
	publicSrc := filepath.Join(identityDir, "onion_public_key")
	hiddenDir := filepath.Join(s.dataDir, "hidden_service")

	if _, err := os.Stat(secretSrc); os.IsNotExist(err) {
		return
	}

	os.MkdirAll(hiddenDir, 0700)
	os.Chmod(hiddenDir, 0700)

	if data, err := os.ReadFile(secretSrc); err == nil {
		os.WriteFile(filepath.Join(hiddenDir, "hs_ed25519_secret_key"), data, 0600)
	}
	if data, err := os.ReadFile(publicSrc); err == nil {
		os.WriteFile(filepath.Join(hiddenDir, "hs_ed25519_public_key"), data, 0600)
	}

	log.Printf("Restored persistent identity to %s", hiddenDir)
}

// persistIdentity saves onion keys and address to the identity directory.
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
		return fmt.Errorf("write identity key: %w", err)
	}

	if publicData, err := os.ReadFile(filepath.Join(hiddenDir, "hs_ed25519_public_key")); err == nil {
		os.WriteFile(filepath.Join(identityDir, "onion_public_key"), publicData, 0600)
	}

	hostname := s.onionID + ".onion"
	if err := os.WriteFile(filepath.Join(identityDir, "my_onion"), []byte(hostname), 0600); err != nil {
		return fmt.Errorf("write my_onion: %w", err)
	}

	log.Printf("Persisted identity to %s (%s)", identityDir, hostname)
	return nil
}

// Ensure control import is used.
var _ *control.KeyVal
