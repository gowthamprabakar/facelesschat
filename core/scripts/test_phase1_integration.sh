#!/bin/bash
# Phase 1 Integration Test
# Two tpchat instances exchange text over Tor using tail -f for command input
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd -P)"
TPCHAT="${SCRIPT_DIR}/../tpchat"

if [ ! -x "$TPCHAT" ]; then
    echo "ERROR: tpchat binary not found. Build with: go build -o tpchat ./cmd/tpchat/"
    exit 1
fi

TMPDIR=$(mktemp -d /tmp/tp_phase1.XXXXXX)
mkdir -p "$TMPDIR/alice_data" "$TMPDIR/bob_data"

ALICE_CMDS="$TMPDIR/alice_cmds"
BOB_CMDS="$TMPDIR/bob_cmds"
touch "$ALICE_CMDS" "$BOB_CMDS"

echo "Test dir: $TMPDIR"

cleanup() {
    echo "Cleaning up..."
    kill %1 %2 2>/dev/null || true
    sleep 2
    rm -rf "$TMPDIR"
    echo "Done."
}
trap cleanup EXIT

# -------------------------------------------------------------------
# Start Alice and Bob — feed commands via tail -f
# -------------------------------------------------------------------
echo "[1] Starting Alice..."
tail -f "$ALICE_CMDS" 2>/dev/null | "$TPCHAT" script --datadir "$TMPDIR/alice_data" --socks=59052 --port=37777 \
    > "$TMPDIR/alice_stdout.txt" 2>"$TMPDIR/alice_stderr.txt" &
ALICE_PID=$!

echo "[1] Starting Bob..."
tail -f "$BOB_CMDS" 2>/dev/null | "$TPCHAT" script --datadir "$TMPDIR/bob_data" --socks=59053 --port=47777 \
    > "$TMPDIR/bob_stdout.txt" 2>"$TMPDIR/bob_stderr.txt" &
BOB_PID=$!

# -------------------------------------------------------------------
# Wait for Tor bootstrap
# -------------------------------------------------------------------
echo "[2] Waiting for Tor bootstrap..."

for i in $(seq 1 90); do
    sleep 2
    # Check if both have output indicating Tor is ready
    if grep -q "Onion:" "$TMPDIR/alice_stderr.txt" 2>/dev/null && \
       grep -q "Onion:" "$TMPDIR/bob_stderr.txt" 2>/dev/null; then
        echo "  Both bootstrapped after $((i*2))s"
        break
    fi
    kill -0 $ALICE_PID 2>/dev/null || { echo "Alice died!"; cat "$TMPDIR/alice_stderr.txt"; exit 1; }
    kill -0 $BOB_PID 2>/dev/null || { echo "Bob died!"; cat "$TMPDIR/bob_stderr.txt"; exit 1; }
done

# Send listen commands to trigger onion output on stdout
echo "listen" >> "$ALICE_CMDS"
sleep 2
ALICE_ONION=$(grep "^ONION " "$TMPDIR/alice_stdout.txt" 2>/dev/null | tail -1 | awk '{print $2}' | sed 's/\.onion//')
echo "  Alice: $ALICE_ONION"

echo "listen" >> "$BOB_CMDS"
sleep 2
BOB_ONION=$(grep "^ONION " "$TMPDIR/bob_stdout.txt" 2>/dev/null | tail -1 | awk '{print $2}' | sed 's/\.onion//')
echo "  Bob:   $BOB_ONION"

if [ -z "$ALICE_ONION" ] || [ -z "$BOB_ONION" ]; then
    echo "FAIL: Could not get onion addresses"
    echo "Alice stderr:"; cat "$TMPDIR/alice_stderr.txt" | tail -10
    echo "Bob stderr:"; cat "$TMPDIR/bob_stderr.txt" | tail -10
    exit 1
fi

# -------------------------------------------------------------------
# Exchange contacts
# -------------------------------------------------------------------
echo "[3] Adding contacts..."
echo "add-contact $BOB_ONION testsecret" >> "$ALICE_CMDS"
echo "add-contact $ALICE_ONION testsecret" >> "$BOB_CMDS"
sleep 2

# -------------------------------------------------------------------
# Exchange messages — Alice sends to Bob
# -------------------------------------------------------------------
echo "[4] Alice sending message to Bob..."
echo "send $BOB_ONION hello bob from alice" >> "$ALICE_CMDS"

# Wait for Tor delivery (can take 10-30 seconds)
echo "  Waiting for Tor delivery (30s)..."
sleep 30

echo "  Alice message log:"
echo "dump-log $BOB_ONION" >> "$ALICE_CMDS"
sleep 2

echo "  Bob message log:"
echo "dump-log $ALICE_ONION" >> "$BOB_CMDS"
sleep 2

# Bob sends to Alice
echo "[4] Bob sending message to Alice..."
echo "send $ALICE_ONION hello alice from bob" >> "$BOB_CMDS"
sleep 30

echo "  Alice message log (after Bob's reply):"
echo "dump-log $BOB_ONION" >> "$ALICE_CMDS"
sleep 2

echo "  Bob message log (after Bob's reply):"
echo "dump-log $ALICE_ONION" >> "$BOB_CMDS"
sleep 2

# -------------------------------------------------------------------
# Verify
# -------------------------------------------------------------------
echo ""
echo "[5] Verification"
echo "=============================================="
echo "=== Alice stdout ==="
cat "$TMPDIR/alice_stdout.txt"
echo ""
echo "=== Bob stdout ==="
cat "$TMPDIR/bob_stdout.txt"
echo ""
echo "=== Alice messages.jsonl ==="
find "$TMPDIR/alice_data/conv" -name "messages.jsonl" -exec cat {} \; 2>/dev/null || echo "(none)"
echo ""
echo "=== Bob messages.jsonl ==="
find "$TMPDIR/bob_data/conv" -name "messages.jsonl" -exec cat {} \; 2>/dev/null || echo "(none)"
echo ""

# Verify
PASS=1
echo "Checks:"

# Check 1: Messages present in stdout
if grep -q "hello bob from alice" "$TMPDIR/alice_stdout.txt" 2>/dev/null; then
    echo "  ✓ Alice stdout has outgoing 'hello bob from alice'"
else
    echo "  ✗ Missing: Alice outgoing message"
    PASS=0
fi

if grep -q "hello alice from bob" "$TMPDIR/bob_stdout.txt" 2>/dev/null; then
    echo "  ✓ Bob stdout has outgoing 'hello alice from bob'"
else
    echo "  ✗ Missing: Bob outgoing message"
    PASS=0
fi

# Check 2: JSONL files exist with correct content
ALICE_JSONL=$(find "$TMPDIR/alice_data/conv" -name "messages.jsonl" 2>/dev/null | head -1)
BOB_JSONL=$(find "$TMPDIR/bob_data/conv" -name "messages.jsonl" 2>/dev/null | head -1)

if [ -n "$ALICE_JSONL" ] && grep -q "hello bob from alice" "$ALICE_JSONL" 2>/dev/null; then
    echo "  ✓ Alice JSONL has 'hello bob from alice'"
else
    echo "  ✗ Alice JSONL missing outgoing message"
    PASS=0
fi

if [ -n "$BOB_JSONL" ] && grep -q "hello alice from bob" "$BOB_JSONL" 2>/dev/null; then
    echo "  ✓ Bob JSONL has 'hello alice from bob'"
else
    echo "  ✗ Bob JSONL missing outgoing message"
    PASS=0
fi

# Check 3: Both directions show DELIVERED (ACK received)
if grep -q '"status":"delivered"' "$ALICE_JSONL" 2>/dev/null; then
    echo "  ✓ Alice messages show delivered status"
else
    echo "  ✗ Alice messages not delivered"
    PASS=0
fi

if grep -q '"status":"delivered"' "$BOB_JSONL" 2>/dev/null; then
    echo "  ✓ Bob messages show delivered status"
else
    echo "  ✗ Bob messages not delivered"
    PASS=0
fi

# Check 4: Queue files are EMPTY (messages went through live delivery, not retry)
echo ""
echo "Queue check (should be empty):"
ALICE_QUEUES=$(find "$TMPDIR/alice_data/conv" -name "queue.jsonl" 2>/dev/null)
BOB_QUEUES=$(find "$TMPDIR/bob_data/conv" -name "queue.jsonl" 2>/dev/null)

if [ -z "$ALICE_QUEUES" ]; then
    echo "  ✓ Alice queue.jsonl: absent (no queued messages)"
else
    for q in $ALICE_QUEUES; do
        QSIZE=$(wc -l < "$q" 2>/dev/null | tr -d ' ')
        if [ "$QSIZE" -eq 0 ]; then
            echo "  ✓ Alice $q: empty"
        else
            echo "  ✗ Alice $q: $QSIZE entries — messages went through retry path!"
            PASS=0
        fi
    done
fi

if [ -z "$BOB_QUEUES" ]; then
    echo "  ✓ Bob queue.jsonl: absent (no queued messages)"
else
    for q in $BOB_QUEUES; do
        QSIZE=$(wc -l < "$q" 2>/dev/null | tr -d ' ')
        if [ "$QSIZE" -eq 0 ]; then
            echo "  ✓ Bob $q: empty"
        else
            echo "  ✗ Bob $q: $QSIZE entries — messages went through retry path!"
            PASS=0
        fi
    done
fi

# Check 5: Timing — verify messages delivered within 30s of send
echo ""
echo "Timing check:"
# Extract timestamps from JSONL
A_OUT_TS=$(grep '"dir":"out"' "$ALICE_JSONL" 2>/dev/null | head -1 | python3 -c "import sys,json; print(json.loads(sys.stdin.readline())['ts'])" 2>/dev/null || echo "0")
B_IN_TS=$(grep '"dir":"in"' "$BOB_JSONL" 2>/dev/null | head -1 | python3 -c "import sys,json; print(json.loads(sys.stdin.readline())['ts'])" 2>/dev/null || echo "0")
B_OUT_TS=$(grep '"dir":"out"' "$BOB_JSONL" 2>/dev/null | head -1 | python3 -c "import sys,json; print(json.loads(sys.stdin.readline())['ts'])" 2>/dev/null || echo "0")
A_IN_TS=$(grep '"dir":"in"' "$ALICE_JSONL" 2>/dev/null | head -1 | python3 -c "import sys,json; print(json.loads(sys.stdin.readline())['ts'])" 2>/dev/null || echo "0")

A_TO_B_DELTA=$(( (B_IN_TS - A_OUT_TS) / 1000 ))
B_TO_A_DELTA=$(( (A_IN_TS - B_OUT_TS) / 1000 ))

echo "  Alice→Bob: t_out=${A_OUT_TS}, t_in=${B_IN_TS}, delta=${A_TO_B_DELTA}s"
echo "  Bob→Alice: t_out=${B_OUT_TS}, t_in=${A_IN_TS}, delta=${B_TO_A_DELTA}s"

if [ "$A_TO_B_DELTA" -gt 0 ] && [ "$A_TO_B_DELTA" -lt 30 ]; then
    echo "  ✓ Alice→Bob live delivery: ${A_TO_B_DELTA}s (within 30s)"
else
    echo "  ✗ Alice→Bob delivery: ${A_TO_B_DELTA}s (outside 30s, or timestamp parse failed)"
    PASS=0
fi

if [ "$B_TO_A_DELTA" -gt 0 ] && [ "$B_TO_A_DELTA" -lt 30 ]; then
    echo "  ✓ Bob→Alice live delivery: ${B_TO_A_DELTA}s (within 30s)"
else
    echo "  ✗ Bob→Alice delivery: ${B_TO_A_DELTA}s (outside 30s, or timestamp parse failed)"
    PASS=0
fi

echo ""
echo "=== Alice stderr (last 15 lines) ==="
tail -15 "$TMPDIR/alice_stderr.txt" 2>/dev/null || true
echo ""
echo "=== Bob stderr (last 15 lines) ==="
tail -15 "$TMPDIR/bob_stderr.txt" 2>/dev/null || true

if [ $PASS -eq 1 ]; then
    echo ""
    echo "=== CHECKPOINT A PASSED — Bidirectional live delivery verified ==="
    echo "All messages delivered via live path (not retry), queues empty."
else
    echo ""
    echo "=== CHECKPOINT A FAILED ==="
    echo "Some checks failed — see above."
    exit 1
fi
