// Package mobile provides a gomobile-compatible API surface for the core.
// Exported functions use only basic types: string, int, bool, []byte, error.
package mobile

import (
	"context"
	"fmt"
	"log"
	"os"
	"sync"

	"github.com/terminalphone-chat/core/storage"
	"github.com/terminalphone-chat/core/tor"
)

var (
	mu     sync.Mutex
	svc    *tor.Service
	store  *storage.Store
	status string
)

func setStatus(s string) {
	mu.Lock()
	status = s
	mu.Unlock()
	log.Printf("status: %s", s)
}

// Init initialises the core with the given data directory.
// Must be called once before any other functions.
func Init(dataDir string) error {
	mu.Lock()
	defer mu.Unlock()

	setStatus("Initialising...")

	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}

	var err error
	store, err = storage.NewStore(dataDir)
	if err != nil {
		return fmt.Errorf("storage: %w", err)
	}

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

	dataDir := os.Getenv("TPCHAT_DATA_DIR")
	if dataDir == "" {
		dataDir = "/data/data/com.terminalphone.chat/files"
	}

	ctx := context.Background()

	var err error
	svc, err = tor.Start(ctx, &tor.StartConfig{
		DataDir:     dataDir + "/tor",
		IdentityDir: dataDir + "/identity",
	})
	if err != nil {
		setStatus(fmt.Sprintf("Tor error: %v", err))
		return fmt.Errorf("tor start: %w", err)
	}

	setStatus("Ready")

	return nil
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
	setStatus("Stopping...")
	err := svc.Stop()
	svc = nil
	if err != nil {
		return fmt.Errorf("tor stop: %w", err)
	}
	setStatus("Stopped")
	return nil
}
