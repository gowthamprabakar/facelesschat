# TerminalPhone Chat — Test Scripts

## test_phase1_integration.sh

Phase 1 integration test. Starts two `tpchat` instances (Alice and Bob),
bootstraps Tor for both, exchanges contacts, and tests message sending over
Tor onion services.

**Prerequisites:** `tpchat` binary built in `core/tpchat`.

**Run:**
```bash
cd core
go build -o tpchat ./cmd/tpchat/
./scripts/test_phase1_integration.sh
```

**What it verifies:**
- Tor onion service publishing (both instances)
- Contact storage (add-contact command)
- Message storage in JSONL format
- Encrypted message delivery over Tor
- Protocol handshake (ID + VERSION + CIPHER)

**Expected output:** "CHECKPOINT A PASSED" with both instances showing
messages in their JSONL logs.

## test_crypto_interop.sh (Checkpoint B)

Verifies byte-for-byte crypto compatibility between the Go implementation
and the Bash `terminalphone.sh` (OpenSSL enc).

**Run manually:**
```bash
cd core
./scripts/test_crypto_interop.sh
```

Or test directly with tpchat subcommands:
```bash
./tpchat crypto-encrypt --secret "test" --in plain.txt --out encrypted.bin
./tpchat crypto-decrypt --secret "test" --in encrypted.bin --out decrypted.txt

# Verify against Bash/OpenSSL:
openssl enc -d -aes-256-cbc -pbkdf2 -iter 10000 -pass "fd:3" \
    -in encrypted.bin -out openssl_decrypted.txt 3<<< "test"
diff plain.txt openssl_decrypted.txt
```

## soak_test.sh (Checkpoint C)

48-hour soak test harness. Runs tpchat in daemon mode and periodically
sends test messages, verifying the daemon doesn't crash.

**Run (quick smoke test — 10 minutes):**
```bash
cd core
./scripts/soak_test.sh 600
```

**Run (full 48-hour soak):**
```bash
cd core
./scripts/soak_test.sh 172800
```

**Run against a specific peer:**
```bash
./scripts/soak_test.sh 172800 "abc123...xyz.onion:7777"
```

**Monitoring while running:**
```bash
tail -f /tmp/tpchat_soak_*/soak.log
```

**On crash:** The harness captures:
- SIGQUIT goroutine dump from the daemon process
- Last 200 lines of daemon log
- Any core/panic files in the data directory
