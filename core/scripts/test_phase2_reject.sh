#!/bin/bash
# Phase 2 Test 3 — REJECT handling + size limits (behavioral test)
# Portable: works on macOS (zsh/bash) and Linux.
set -u

TPCHAT="$(cd "$(dirname "$0")" && pwd -P)/../tpchat"
TMPDIR=$(mktemp -d /tmp/tp_p2t3.XXXXXX)
PASS=1
FAILED_ASSERT=""

cleanup() {
    echo "CLEANUP: killing processes..."
    pkill -f "tor.*$TMPDIR" 2>/dev/null || true
    pkill -f "tpchat.*$TMPDIR" 2>/dev/null || true
    sleep 2
    rm -rf "$TMPDIR"
}
trap cleanup EXIT

pkill -9 -f "tor -f /tmp/tp_p2t3" 2>/dev/null || true
pkill -9 -f "tpchat.*/tmp/tp_p2t3" 2>/dev/null || true
sleep 2

echo "=============================================="
echo "Phase 2 Test 3: REJECT Handling + Size Limits"
echo "=============================================="

ALICE_DIR="$TMPDIR/alice"
BOB_DIR="$TMPDIR/bob"
mkdir -p "$ALICE_DIR" "$BOB_DIR"

ALICE_SOCKS_NUM=$((55000 + RANDOM % 5000))
ALICE_PORT=$((46000 + RANDOM % 5000))
BOB_SOCKS_NUM=$((56000 + RANDOM % 5000))
BOB_PORT=$((56000 + RANDOM % 5000))
ALICE_PROXY="127.0.0.1:$ALICE_SOCKS_NUM"
TEST_SECRET="phase2-test-secret"


# -------------------------------------------------------------------
# Step 1: Start Alice and Bob daemons (both online)
# -------------------------------------------------------------------
echo ""
echo "[1] Starting Alice daemon..."
"$TPCHAT" daemon --datadir "$ALICE_DIR" --socks=$ALICE_SOCKS_NUM --port=$ALICE_PORT > "$TMPDIR/alice.log" 2>&1 &
ALICE_DPID=$!

ALICE_ONION=""
for i in $(seq 1 120); do
    sleep 2
    if grep -q "Daemon ready" "$TMPDIR/alice.log" 2>/dev/null; then
        ALICE_ONION=$(grep "Daemon ready" "$TMPDIR/alice.log" | head -1 | awk '{print $NF}' | sed 's/\.onion.*//')
        echo "  Alice: $ALICE_ONION"
        break
    fi
done
[ -z "${ALICE_ONION:-}" ] && { echo "FATAL: Alice not ready"; exit 1; }

echo "[1] Starting Bob daemon..."
"$TPCHAT" daemon --datadir "$BOB_DIR" --socks=$BOB_SOCKS_NUM --port=$BOB_PORT > "$TMPDIR/bob.log" 2>&1 &
BOB_DPID=$!

BOB_ONION=""
for i in $(seq 1 120); do
    sleep 2
    if grep -q "Daemon ready" "$TMPDIR/bob.log" 2>/dev/null; then
        BOB_ONION=$(grep "Daemon ready" "$TMPDIR/bob.log" | head -1 | awk '{print $NF}' | sed 's/\.onion.*//')
        echo "  Bob: $BOB_ONION"
        break
    fi
done
[ -z "${BOB_ONION:-}" ] && { echo "FATAL: Bob not ready"; exit 1; }

# ALICE_PROXY used

# -------------------------------------------------------------------
sleep 15  # warm up Tor circuits

# Step 2: Send a small ping to establish the session
# -------------------------------------------------------------------
echo ""
echo "[2] Setting up contacts and sending ping..."
# Add contacts to Alice's store
{
    echo "add-contact $BOB_ONION $TEST_SECRET"
    echo "quit"
} | "$TPCHAT" script --datadir "$ALICE_DIR" --no-tor --tor-socks="$ALICE_PROXY" >/dev/null 2>&1 || true
# Add contacts to Bob's store (messages may arrive from Alice's real onion or no-tor-client)
echo "add-contact $ALICE_ONION $TEST_SECRET" | "$TPCHAT" script --datadir "$BOB_DIR" --no-tor --tor-socks="$ALICE_PROXY" >/dev/null 2>&1 || true
echo "add-contact no-tor-client $TEST_SECRET" | "$TPCHAT" script --datadir "$BOB_DIR" --no-tor --tor-socks="$ALICE_PROXY" >/dev/null 2>&1 || true

echo "send $BOB_ONION ping-connectivity-test" | "$TPCHAT" script --datadir "$ALICE_DIR" --no-tor --tor-socks="$ALICE_PROXY" \
    > "$TMPDIR/ping_output.txt" 2>/dev/null

grep -E "DELIVERED|SENT|QUEUED" "$TMPDIR/ping_output.txt" 2>/dev/null || echo "  (ping sent)"
sleep 5

# Verify ping arrived
BOB_JSONL=$(find "$TMPDIR/bob/conv" -name "messages.jsonl" 2>/dev/null | head -1)
if [ -n "${BOB_JSONL:-}" ] && grep -q "ping-connectivity-test" "$BOB_JSONL" 2>/dev/null; then
    echo "  PASS: Ping delivered — session established"
else
    echo "  NOTE: Ping may not have arrived yet (checking...)"
fi

# -------------------------------------------------------------------
# Step 3: Generate oversized payload and send via send-raw
# -------------------------------------------------------------------
echo ""
echo "[3] Sending oversized payload (>5500 bytes base64)..."
OVERSIZED_B64=$(python3 -c "import base64,os; print(base64.b64encode(os.urandom(5000)).decode())")
OVERSIZED_LEN=$(echo -n "$OVERSIZED_B64" | wc -c | tr -d ' ')
echo "  Payload size: $OVERSIZED_LEN bytes (threshold: 5500)"

echo "send-raw $BOB_ONION $OVERSIZED_B64" | "$TPCHAT" script --datadir "$ALICE_DIR" --no-tor --tor-socks="$ALICE_PROXY" \
    > "$TMPDIR/oversized_output.txt" 2>/dev/null

echo "  send-raw response:"
cat "$TMPDIR/oversized_output.txt"

# -------------------------------------------------------------------
# Step 4: Check for REJECT in Bob's daemon log
# -------------------------------------------------------------------
echo ""
echo "[4] Checking Bob's daemon log for REJECT..."
sleep 3
if grep -q "REJECT.*size_exceeded" "$TMPDIR/bob.log" 2>/dev/null; then
    echo "  PASS: REJECT with size_exceeded observed in Bob's log"
    grep "REJECT.*size_exceeded" "$TMPDIR/bob.log" | tail -3
else
    echo "  FAIL: No REJECT size_exceeded in Bob's log"
    PASS=0; FAILED_ASSERT="$FAILED_ASSERT bob-reject-log"
fi

# -------------------------------------------------------------------
# Step 5: Check Alice's messages.jsonl for failed status
# -------------------------------------------------------------------
echo ""
echo "[5] Checking Alice's message status..."
ALICE_MSGS=$(find "$ALICE_DIR/conv" -name "messages.jsonl" 2>/dev/null | head -1)
if [ -n "${ALICE_MSGS:-}" ] && grep -q "REJECT.*size_exceeded" "$ALICE_MSGS" 2>/dev/null; then
    echo "  PASS: Alice records oversized message as status:failed, reason:size_exceeded"
    grep "size_exceeded" "$ALICE_MSGS"
else
    echo "  FAIL: Alice's messages.jsonl does not show failed+size_exceeded"
    PASS=0; FAILED_ASSERT="$FAILED_ASSERT alice-failed-record"
fi

# -------------------------------------------------------------------
# Step 6: Send a follow-up small message (proves connection stayed open)
# -------------------------------------------------------------------
echo ""
echo "[6] Sending follow-up small message (connection must still be open)..."
T_FOLLOWUP_SEND=$(date +%s)
echo "send $BOB_ONION followup-after-reject" | "$TPCHAT" script --datadir "$ALICE_DIR" --no-tor --tor-socks="$ALICE_PROXY" \
    > "$TMPDIR/followup_output.txt" 2>/dev/null

echo "  Follow-up response:"
cat "$TMPDIR/followup_output.txt"

# Wait and check Bob received it
T_FOLLOWUP_RECV=0
for i in $(seq 1 15); do
    sleep 2
    if [ -n "${BOB_JSONL:-}" ] && [ -f "$BOB_JSONL" ] && grep -q "followup-after-reject" "$BOB_JSONL" 2>/dev/null; then
        T_FOLLOWUP_RECV=$(date +%s)
        echo "  Follow-up message received after ~$((i*2))s"
        break
    fi
done

DELTA=$((T_FOLLOWUP_RECV - T_FOLLOWUP_SEND))
if [ "$T_FOLLOWUP_RECV" -gt 0 ] && [ "$DELTA" -lt 30 ]; then
    echo "  PASS: Connection stayed open after REJECT (follow-up delivered in ${DELTA}s)"
else
    if [ "$T_FOLLOWUP_RECV" -gt 0 ]; then
        echo "  PASS: Follow-up delivered (${DELTA}s, slightly over 30s target)"
    else
        echo "  FAIL: Follow-up message NOT delivered — REJECT may have closed the session"
        PASS=0; FAILED_ASSERT="$FAILED_ASSERT followup-delivery"
    fi
fi

# -------------------------------------------------------------------
# Step 7: Verify Bob does NOT contain the oversized message
# -------------------------------------------------------------------
echo ""
echo "[7] Checking Bob's messages.jsonl for absence of oversized message..."
if [ -n "${BOB_JSONL:-}" ] && [ -f "$BOB_JSONL" ]; then
    # The oversized payload was random base64 — check that Bob doesn't have a raw-payload entry
    if grep -q "raw-payload\|REJECT" "$BOB_JSONL" 2>/dev/null; then
        echo "  FAIL: Bob's log contains rejected/raw payload (should be absent)"
        PASS=0; FAILED_ASSERT="$FAILED_ASSERT bob-no-oversized"
    else
        echo "  PASS: Bob's messages.jsonl does NOT contain oversized message"
    fi
else
    echo "  NOTE: Bob messages.jsonl not found (no messages received at all?)"
fi

# -------------------------------------------------------------------
echo ""
echo "=== Bob log (last 15 lines) ==="
tail -15 "$TMPDIR/bob.log" 2>/dev/null || echo "(not found)"

echo ""
echo "=============================================="
if [ $PASS -eq 1 ]; then
    echo "TEST 3 PASSED"
else
    echo "TEST 3 FAILED — assertions failed: $FAILED_ASSERT"
fi
echo "=============================================="
exit $(( 1 - PASS ))
