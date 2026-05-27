# TerminalPhone Chat — tpchat

Peer-to-peer encrypted messaging over Tor v3 onion services. No servers, no accounts, no analytics.

## Prerequisites

- **Go** 1.21 or later
- **Tor** (system binary):
  - macOS: `brew install tor`
  - Debian/Ubuntu: `apt install tor`
  - Fedora/RHEL: `dnf install tor`
  - Or set `TPCHAT_TOR_PATH` to a custom tor binary location

## Build

```bash
cd core
go build -o tpchat ./cmd/tpchat/
```

## Usage

```
tpchat                  Interactive TUI
tpchat daemon           Run as headless daemon
tpchat script           Script mode (commands from stdin)
tpchat crypto-encrypt   Encrypt file (OpenSSL-compatible AES-256-CBC)
tpchat crypto-decrypt   Decrypt file (OpenSSL-compatible AES-256-CBC)
tpchat identity export  Export onion secret key (base64 to stdout)
tpchat identity import  Import onion secret key from file
tpchat help             This help
```

## Architecture

```
tpchat daemon (Go)
  └── bine ── tor (system binary, child process)
       ├── SOCKS5 proxy
       ├── Control port (bootstrap events)
       └── v3 onion service (auto-published)

Storage:
  $DATA_DIR/
  ├── identity/         # device_key, onion_secret_key, my_onion
  ├── conv/<peer>.onion/
  │   ├── meta.json     # shared_secret_encrypted
  │   ├── messages.jsonl
  │   └── queue.jsonl
  └── tor/              # Tor data directory
```

## Wire protocol

Line-based, newline-delimited UTF-8. Binary payloads base64-encoded.
v2 protocol: ID → VERSION → CIPHER → MSG | VOICE_NOTE | IMAGE | SYNC | ACK | REJECT | BYE

## Dev status

- [x] Phase 0: Embedded Tor bootstrap + Hello World
- [x] Phase 1: Wire protocol (v2) + text chat TUI
- [x] Phase 2: Offline queue, retry worker, crash recovery, REJECT, permanent failure
- [ ] Phase 3: Android wrapper (gomobile + Kotlin/Compose)
- [ ] Phase 4: Voice notes (Opus)
- [ ] Phase 5: Images (WebP)
- [ ] Phase 6: Group chat via relay
- [ ] Phase 7: F-Droid, reproducible builds, QR onboarding

## License

MIT
