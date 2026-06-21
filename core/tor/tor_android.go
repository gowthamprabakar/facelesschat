//go:build android

package tor

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	bineTor "github.com/cretz/bine/tor"
	"golang.org/x/net/proxy"
)

const (
	DefaultSocksPort  = 9050
	DefaultListenPort = 7777
)

// Service manages an embedded Tor process and its onion service.
type Service struct {
	t          *bineTor.Tor
	dataDir    string
	onionID    string
	onionKey   []byte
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
	TorPath     string // path to the prebuilt tor binary (nativeLibraryDir/libtor.so)
}

// Start launches an embedded Tor process via go-libtor and publishes an onion service.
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

	// Restore persistent identity.
	if conf.IdentityDir != "" {
		svc.restoreIdentity(conf.IdentityDir)
	}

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

	// Start the prebuilt tor binary (shipped as nativeLibraryDir/libtor.so) as a
	// child process via bine. No embedded/cgo Tor — keeps the gomobile .aar pure Go.
	if conf.TorPath == "" {
		return nil, fmt.Errorf("TorPath required: pass the path to the bundled libtor.so")
	}
	log.Printf("Starting Tor binary: %s", conf.TorPath)
	t, err := bineTor.Start(ctx, &bineTor.StartConf{
		ExePath:         conf.TorPath,
		TorrcFile:       torrcPath,
		DataDir:         conf.DataDir,
		NoAutoSocksPort: true,
		EnableNetwork:   true,
	})
	if err != nil {
		return nil, fmt.Errorf("start Tor binary: %w", err)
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

	if conf.IdentityDir != "" {
		if err := svc.persistIdentity(conf.IdentityDir); err != nil {
			log.Printf("Identity persist: %v", err)
		}
	}

	return svc, nil
}

// waitForBootstrap polls the control connection for bootstrap status.
func (s *Service) waitForBootstrap(ctx context.Context) error {
	deadline := time.Now().Add(600 * time.Second) // longer on mobile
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

		time.Sleep(time.Second)
	}
	return fmt.Errorf("bootstrap timed out after 600s")
}

func (s *Service) socksListening() bool {
	addr := fmt.Sprintf("127.0.0.1:%d", s.socksPort)
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

func (s *Service) readOnionHostname() error {
	hostnameFile := filepath.Join(s.dataDir, "hidden_service", "hostname")
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		content, err := os.ReadFile(hostnameFile)
		if err == nil {
			hostname := strings.TrimSpace(string(content))
			s.onionID = strings.TrimSuffix(hostname, ".onion")
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("timed out waiting for hostname file: %s", hostnameFile)
}

// OnionID returns the onion service ID (without ".onion" suffix).
func (s *Service) OnionID() string { return s.onionID }

// OnionAddress returns the full onion address (with ".onion" suffix).
func (s *Service) OnionAddress() string { return s.onionID + ".onion" }

// DataDir returns the Tor data directory path.
func (s *Service) DataDir() string { return s.dataDir }

// SOCKSProxy returns the SOCKS5 proxy address.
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
