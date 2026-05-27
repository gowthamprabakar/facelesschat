#!/bin/bash
# Phase 2 Test 4 — Permanent failure after 14 attempts (behavioral test)
# Uses TPCHAT_FAST_BACKOFF=1 to run the full retry-to-failure path in ~60s.
# Portable: works on macOS (zsh/bash) and Linux.
set -u

TPCHAT="$(cd "$(dirname "$0")" && pwd -P)/../tpchat"
TMPDIR=$(mktemp -d /tmp/tp_p2t4.XXXXXX)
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

pkill -9 -f "tor -f /tmp/tp_p2t4" 2>/dev/null || true
pkill -9 -f "tpchat.*/tmp/tp_p2t4" 2>/dev/null || true
sleep 2

echo "=============================================="
echo "Phase 2 Test 4: Permanent Failure (14 attempts)"
echo "=============================================="

ALICE_DIR="$TMPDIR/alice"
mkdir -p "$ALICE_DIR"

ALICE_SOCKS_NUM=$((55000 + RANDOM % 5000))
ALICE_PORT=$((46000 + RANDOM % 5000))
ALICE_PROXY="127.0.0.1:$ALICE_SOCKS_NUM"
TEST_SECRET="phase2-test-secret"


# -------------------------------------------------------------------
# Step 1: Start Alice with FAST_BACKOFF
# -------------------------------------------------------------------
echo ""
echo "[1] Starting Alice daemon with TPCHAT_FAST_BACKOFF=1..."
TPCHAT_FAST_BACKOFF=1 "$TPCHAT" daemon --datadir "$ALICE_DIR" --socks=$ALICE_SOCKS_NUM --port=$ALICE_PORT \
    > "$TMPDIR/alice.log" 2>&1 &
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

# Verify fast backoff warning is logged
if grep -q "TPCHAT_FAST_BACKOFF" "$TMPDIR/alice.log" 2>/dev/null; then
    echo "  PASS: Fast backoff warning logged"
else
    echo "  NOTE: Fast backoff warning not found in log (may be in stderr)"
fi

# using ALICE_PROXY

# -------------------------------------------------------------------
# Step 2: Generate a fake v3 onion address (56 random base32 chars)
# -------------------------------------------------------------------
echo ""
echo "[2] Generating fake unreachable onion address..."
FAKE_ONION=$(python3 -c "
import random, string
b32 = 'abcdefghijklmnopqrstuvwxyz234567'
onion = ''.join(random.choice(b32) for _ in range(56))
print(onion)
")
echo "  Fake onion: $FAKE_ONION.onion"

# -------------------------------------------------------------------
# Step 3: Add fake contact and send message
# -------------------------------------------------------------------
echo ""
echo "[3] Sending message to fake peer (guaranteed unreachable)..."
T_SEND=$(date +%s)
{
    echo "add-contact $FAKE_ONION $TEST_SECRET"
    echo "send $FAKE_ONION permanent-failure-test-message"
    echo "quit"
} | "$TPCHAT" script --datadir "$ALICE_DIR" --no-tor --tor-socks="$ALICE_PROXY" \
    > "$TMPDIR/send_output.txt" 2>/dev/null

echo "  Send result:"
cat "$TMPDIR/send_output.txt" | head -5

# -------------------------------------------------------------------
# Step 4: Wait for all 14 retry attempts
# -------------------------------------------------------------------
echo ""
echo "[4] Waiting for retry worker to exhaust 14 attempts (fast backoff)..."
echo "  Backoff: 1s, 2s, 3s, 4s, 5s, 6s×9 = ~60s total"
# 14 attempts at 1-6s intervals = about 1+2+3+4+5+6*9 = 69s
# Add headroom: wait 90s
sleep 90

# -------------------------------------------------------------------
# Step 5: Check Alice's messages.jsonl for status:failed
# -------------------------------------------------------------------
echo ""
echo "[5] Checking for permanent failure..."
ALICE_MSGS=$(find "$ALICE_DIR/conv" -name "messages.jsonl" 2>/dev/null | head -1)
if [ -n "${ALICE_MSGS:-}" ] && [ -f "$ALICE_MSGS" ]; then
    echo "  Alice messages.jsonl:"
    cat "$ALICE_MSGS"

    FAILED_COUNT=$(grep -c '"status":"failed"' "$ALICE_MSGS" 2>/dev/null || echo 0)
    if [ "$FAILED_COUNT" -ge 1 ]; then
        echo "  PASS: Message marked status:failed"
    else
        echo "  FAIL: No failed message found"
        PASS=0; FAILED_ASSERT="$FAILED_ASSERT status-failed"
    fi
else
    echo "  FAIL: Alice messages.jsonl not found"
    PASS=0; FAILED_ASSERT="$FAILED_ASSERT alice-msgs-exist"
fi

# -------------------------------------------------------------------
# Step 6: Check queue.jsonl is empty (failed messages removed)
# -------------------------------------------------------------------
echo ""
echo "[6] Checking queue.jsonl is empty..."
ALICE_QUEUE=$(find "$ALICE_DIR/conv" -name "queue.jsonl" 2>/dev/null | head -1)
if [ -n "${ALICE_QUEUE:-}" ] && [ -f "$ALICE_QUEUE" ]; then
    QUEUE_LINES=$(wc -l < "$ALICE_QUEUE" | tr -d ' ')
    if [ "$QUEUE_LINES" -eq 0 ]; then
        echo "  PASS: Queue is empty (failed message removed)"
    else
        echo "  FAIL: Queue still has $QUEUE_LINES entries"
        cat "$ALICE_QUEUE"
        PASS=0; FAILED_ASSERT="$FAILED_ASSERT queue-empty"
    fi
else
    echo "  PASS: No queue file (all messages resolved)"
fi

# -------------------------------------------------------------------
# Step 7: Check daemon log for failure events
# -------------------------------------------------------------------
echo ""
echo "[7] Checking daemon log for failure event..."
FAILURE_LOG=$(grep -c "permanently failed\|StatusFailed\|attempt 14\|14 attempts" "$TMPDIR/alice.log" 2>/dev/null || echo 0)
RETRY_COUNT=$(grep -c "Retry:" "$TMPDIR/alice.log" 2>/dev/null || echo 0)

echo "  Retry: lines in log: $RETRY_COUNT"
if [ "$RETRY_COUNT" -ge 5 ]; then
    echo "  PASS: Multiple retry attempts logged"
else
    echo "  FAIL: Too few retry attempts logged ($RETRY_COUNT)"
    PASS=0; FAILED_ASSERT="$FAILED_ASSERT retry-count"
fi

if grep -q "permanently failed" "$TMPDIR/alice.log" 2>/dev/null; then
    echo "  PASS: Permanent failure event logged"
    grep "permanently failed" "$TMPDIR/alice.log" | tail -3
else
    echo "  FAIL: No 'permanently failed' log entry"
    # Check if we at least got close to attempt 14
    MAX_ATTEMPT=$(grep -o 'attempt [0-9]*' "$TMPDIR/alice.log" 2>/dev/null | sed 's/attempt //' | sort -n | tail -1)
    echo "  Max attempt reached: ${MAX_ATTEMPT:-0}"
    PASS=0; FAILED_ASSERT="$FAILED_ASSERT failure-event"
fi

# -------------------------------------------------------------------
echo ""
echo "=== Alice daemon log (last 20 lines) ==="
tail -20 "$TMPDIR/alice.log" 2>/dev/null || echo "(not found)"

echo ""
echo "=============================================="
if [ $PASS -eq 1 ]; then
    echo "TEST 4 PASSED"
else
    echo "TEST 4 FAILED — assertions failed: $FAILED_ASSERT"
fi
echo "=============================================="
exit $(( 1 - PASS ))
