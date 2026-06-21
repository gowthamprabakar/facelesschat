package tor

import (
	"fmt"
	"strings"
)

// OnionPort is the well-known virtual port every TerminalPhone onion service
// listens on. Peers always dial this; it is independent of the local target
// port (DefaultListenPort / --port), which may vary to run several instances
// on one host.
const OnionPort = 7777

// DialAddr returns the canonical dial target for a peer onion: "<id>.onion:<OnionPort>".
// It is the single normalization point for peer addresses — it tolerates a
// scheme prefix, an existing host:port, and a missing or accidentally doubled
// ".onion" suffix, so callers never need their own backstops.
func DialAddr(onion string) string {
	onion = strings.TrimPrefix(onion, "http://")
	onion = strings.TrimPrefix(onion, "https://")
	if i := strings.IndexByte(onion, ':'); i >= 0 { // strip any existing :port
		onion = onion[:i]
	}
	for strings.HasSuffix(onion, ".onion") { // collapse .onion, .onion.onion, …
		onion = strings.TrimSuffix(onion, ".onion")
	}
	return fmt.Sprintf("%s.onion:%d", onion, OnionPort)
}
