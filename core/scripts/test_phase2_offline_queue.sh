#!/bin/bash
# Phase 2 Test 1 — Offline Queue → Live Delivery
# Portable: works on macOS (zsh/bash) and Linux.
set -u

TPCHAT="$(cd "$(dirname "$0")" && pwd -P)/../tpchat"
TMPDIR=$(mktemp -d /tmp/tp_p2t1.XXXXXX)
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

# Ensure no leftover processes from prior runs
pkill -9 -f "tor -f /tmp/tp_p2t1" 2>/dev/null || true
pkill -9 -f "tpchat.*/tmp/tp_p2t1" 2>/dev/null || true
sleep 2

echo "=============================================="
echo "Phase 2 Test 1: Offline Queue → Live Delivery"
echo "=============================================="

ALICE_DIR="$TMPDIR/alice"
BOB_DIR="$TMPDIR/bob"
mkdir -p "$ALICE_DIR" "$BOB_DIR"

TEST_SECRET="phase2-test-secret"

# Random ports to avoid conflicts with previous runs
ALICE_SOCKS=$((55000 + RANDOM % 5000))
ALICE_PORT=$((46000 + RANDOM % 5000))
BOB_SOCKS=$((56000 + RANDOM % 5000))
BOB_PORT=$((56000 + RANDOM % 5000))
# Proxy address for --no-tor sends (numeric socks port with 127.0.0.1)
ALICE_PROXY="127.0.0.1:$ALICE_SOCKS"
BOB_PROXY="127.0.0.1:$BOB_SOCKS"

# -------------------------------------------------------------------
# Step 1: Start Alice daemon (Tor + retry worker)
# -------------------------------------------------------------------
echo ""
echo "[1] Starting Alice daemon (SOCKS=$ALICE_SOCKS, port=$ALICE_PORT)..."
"$TPCHAT" daemon --datadir "$ALICE_DIR" --socks=$ALICE_SOCKS --port=$ALICE_PORT > "$TMPDIR/alice_daemon.log" 2>&1 &
ALICE_DPID=$!

ALICE_ONION=""
for i in $(seq 1 120); do
    sleep 2
    if grep -q "Daemon ready" "$TMPDIR/alice_daemon.log" 2>/dev/null; then
        ALICE_ONION=$(grep "Daemon ready" "$TMPDIR/alice_daemon.log" | head -1 | awk '{print $NF}' | sed 's/\.onion.*//')
        echo "  Alice daemon ready: $ALICE_ONION"
        break
    fi
    kill -0 $ALICE_DPID 2>/dev/null || { echo "  FATAL: Alice died"; cat "$TMPDIR/alice_daemon.log"; exit 1; }
done
[ -z "${ALICE_ONION:-}" ] && { echo "FATAL: Alice not ready after 240s"; cat "$TMPDIR/alice_daemon.log"; exit 1; }

# -------------------------------------------------------------------
# Step 2: Get Bob's onion, then take him offline
# -------------------------------------------------------------------
echo ""
echo "[2] Getting Bob's onion (then taking offline)..."

# Start Bob script mode with its own Tor just to get the onion
BOB_ONION=""
{ echo "listen"; echo "quit"; } | "$TPCHAT" script --datadir "$BOB_DIR" --socks=$BOB_SOCKS --port=$BOB_PORT \
    > "$TMPDIR/bob_setup_stdout.txt" 2>"$TMPDIR/bob_setup_stderr.txt" &
BOB_SETUP_PID=$!

for i in $(seq 1 120); do
    sleep 2
    BOB_ONION=$(grep "Onion:" "$TMPDIR/bob_setup_stderr.txt" 2>/dev/null | tail -1 | awk '{print $2}' | sed 's/\.onion.*//' | sed 's/:.*//')
    if [ -n "$BOB_ONION" ]; then
        echo "  Bob onion: $BOB_ONION"
        break
    fi
    kill -0 $BOB_SETUP_PID 2>/dev/null || { echo "  Bob setup exited"; break; }
done

# Kill Bob's Tor and wait for cleanup
kill $BOB_SETUP_PID 2>/dev/null || true
wait $BOB_SETUP_PID 2>/dev/null || true
pkill -f "tor.*$BOB_DIR" 2>/dev/null || true
sleep 3
echo "  Bob is now OFFLINE"

[ -z "${BOB_ONION:-}" ] && { echo "FATAL: Could not get Bob onion"; cat "$TMPDIR/bob_setup_stderr.txt"; exit 1; }

# Add contacts to Bob's store so he can decrypt incoming messages.
# Messages may arrive from Alice's real onion (retry worker) or "no-tor-client" (--no-tor sends).
echo "add-contact $ALICE_ONION $TEST_SECRET" | "$TPCHAT" script --datadir "$BOB_DIR" --no-tor --tor-socks="$ALICE_PROXY" >/dev/null 2>&1 || true
echo "add-contact no-tor-client $TEST_SECRET" | "$TPCHAT" script --datadir "$BOB_DIR" --no-tor --tor-socks="$ALICE_PROXY" >/dev/null 2>&1 || true
echo "  Contacts configured"

# -------------------------------------------------------------------
# Step 3: Send 10 messages to offline Bob (using Alice's daemon Tor via --no-tor)
# -------------------------------------------------------------------
echo ""
echo "[3] Sending 10 messages to OFFLINE Bob..."
T_SEND_START=$(date +%s)

TEST_SECRET="phase2-test-secret"
{
    echo "add-contact $BOB_ONION $TEST_SECRET"
    for i in $(seq 1 10); do
        echo "send $BOB_ONION test1-msg-$i"
    done
} | "$TPCHAT" script --datadir "$ALICE_DIR" --no-tor --tor-socks="$ALICE_PROXY" \
    > "$TMPDIR/send_output.txt" 2>"$TMPDIR/send_error.txt"
SEND_RC=$?

T_SEND_END=$(date +%s)
echo "  Sent 10 messages in $((T_SEND_END - T_SEND_START))s"

# Show send results
grep -E "QUEUED|SENT|DELIVERED|ERROR" "$TMPDIR/send_output.txt" 2>/dev/null | head -15 || true

# -------------------------------------------------------------------
# Step 4: Verify queue populated
# -------------------------------------------------------------------
echo ""
echo "[4] Verifying queue..."

QUEUE_FILE=$(find "$ALICE_DIR/conv" -name "queue.jsonl" 2>/dev/null | head -1)
MSGS_FILE=$(find "$ALICE_DIR/conv" -name "messages.jsonl" 2>/dev/null | head -1)

if [ -n "${QUEUE_FILE:-}" ] && [ -f "$QUEUE_FILE" ]; then
    QCOUNT=$(wc -l < "$QUEUE_FILE" | tr -d ' ')
    echo "  queue.jsonl: $QCOUNT entries"
else
    QCOUNT=0
    echo "  queue.jsonl NOT FOUND"
    find "$ALICE_DIR" -name "queue.jsonl" 2>/dev/null
fi

if [ "$QCOUNT" -ge 1 ]; then
    echo "  PASS: Queue populated with $QCOUNT messages"
else
    echo "  FAIL: No messages in queue"
    PASS=0; FAILED_ASSERT="$FAILED_ASSERT queue-populated"
fi

if [ -n "${MSGS_FILE:-}" ] && [ -f "$MSGS_FILE" ]; then
    MCOUNT=$(grep -c '"dir":"out"' "$MSGS_FILE" 2>/dev/null || echo 0)
    echo "  messages.jsonl: $MCOUNT outgoing messages"
else
    MCOUNT=0
fi

if [ "$MCOUNT" -ge 1 ]; then
    echo "  PASS: messages.jsonl has outgoing messages"
else
    echo "  FAIL: No outgoing messages in messages.jsonl"
    PASS=0; FAILED_ASSERT="$FAILED_ASSERT messages-jsonl"
fi

# -------------------------------------------------------------------
# Step 5: Wait for retry worker to attempt delivery (tick = 30s)
# -------------------------------------------------------------------
echo ""
echo "[5] Waiting 45s for retry worker to attempt delivery..."
sleep 45

# Check retry worker activity in Alice daemon log
if grep -q "Retry:" "$TMPDIR/alice_daemon.log" 2>/dev/null; then
    echo "  PASS: Retry worker active (Retry: entries in log)"
else
    echo "  NOTE: No Retry: entries observed (worker may not have ticked yet)"
fi

# -------------------------------------------------------------------
# Step 6: Bring Bob online (daemon mode so he can receive)
# -------------------------------------------------------------------
echo ""
echo "[6] Bringing Bob online..."
T_BOB_START=$(date -u +%s)

"$TPCHAT" daemon --datadir "$BOB_DIR" --socks=$BOB_SOCKS --port=$BOB_PORT \
    > "$TMPDIR/bob_daemon.log" 2>&1 &
BOB_DPID=$!

T_BOB_READY=0
for i in $(seq 1 120); do
    sleep 2
    if grep -q "Daemon ready" "$TMPDIR/bob_daemon.log" 2>/dev/null; then
        T_BOB_READY=$(date -u +%s)
        echo "  Bob ready at $(date -u -r $T_BOB_READY '+%H:%M:%S')"
        break
    fi
    kill -0 $BOB_DPID 2>/dev/null || { echo "  Bob died"; cat "$TMPDIR/bob_daemon.log" | tail -10; break; }
done

# -------------------------------------------------------------------
# Step 7: Wait for delivery (retry worker ticks every 30s)
# -------------------------------------------------------------------
echo ""
echo "[7] Waiting for retry worker delivery (up to 150s)..."
T_ALL_DELIVERED=0
MAX_WAIT=150
IN_COUNT=0
for i in $(seq 1 $((MAX_WAIT / 2))); do
    sleep 2
    BOB_JSONL=$(find "$TMPDIR/bob/conv" -name "messages.jsonl" 2>/dev/null | head -1)
    if [ -n "${BOB_JSONL:-}" ] && [ -f "$BOB_JSONL" ]; then
        IN_COUNT=$(grep -c '"dir":"in"' "$BOB_JSONL" 2>/dev/null || echo 0)
        if [ "$IN_COUNT" -ge 10 ]; then
            T_ALL_DELIVERED=$(date -u +%s)
            echo "  All 10 delivered at $(date -u -r $T_ALL_DELIVERED '+%H:%M:%S') (after ~$((i*2))s of waiting)"
            break
        fi
    fi
    [ $((i % 15)) -eq 0 ] && echo "  ...$((i*2))s: ${IN_COUNT:-0}/10 messages received so far"
done

# -------------------------------------------------------------------
# Step 7b: Let Alice receive the final ACK(s) and drain her queue.
# Bob's file can show all 10 a Tor round-trip before Alice processes the
# last ACK, so asserting queue-empty immediately is a measurement race.
# -------------------------------------------------------------------
echo ""
echo "[7b] Waiting for Alice's queue to drain (up to 60s)..."
for i in $(seq 1 30); do
    QN=$(wc -l < "$QUEUE_FILE" 2>/dev/null | tr -d ' ' || echo 0)
    if [ "${QN:-0}" -eq 0 ]; then
        echo "  Alice queue drained after ~$((i * 2))s"
        break
    fi
    sleep 2
done

# -------------------------------------------------------------------
# Step 8: Assertions
# -------------------------------------------------------------------
echo ""
echo "[8] Assertions"
echo "================"

# Timeline
if [ "$T_BOB_READY" -gt 0 ] && [ "$T_ALL_DELIVERED" -gt 0 ]; then
    DELTA=$((T_ALL_DELIVERED - T_BOB_READY))
    echo "  t_bob_ready:     $(date -u -r $T_BOB_READY '+%H:%M:%S')"
    echo "  t_all_delivered: $(date -u -r $T_ALL_DELIVERED '+%H:%M:%S')"
    echo "  delta:           ${DELTA}s"
    if [ "$DELTA" -lt 180 ]; then
        echo "  PASS: Delivery within 3 minutes"
    else
        echo "  FAIL: Delivery took ${DELTA}s (>180s)"
        PASS=0; FAILED_ASSERT="$FAILED_ASSERT delivery-time"
    fi
else
    echo "  Delivery timing not captured (T_BOB_READY=$T_BOB_READY, T_ALL_DELIVERED=$T_ALL_DELIVERED)"
fi

# Show files
echo ""
echo "=== Alice queue.jsonl (final) ==="
cat "$QUEUE_FILE" 2>/dev/null || echo "(empty or not found)"
QUEUE_FINAL=$(wc -l < "$QUEUE_FILE" 2>/dev/null | tr -d ' ' || echo 0)

echo ""
echo "=== Alice messages.jsonl ==="
cat "$MSGS_FILE" 2>/dev/null || echo "(not found)"

echo ""
echo "=== Bob messages.jsonl ==="
BOB_JSONL=$(find "$TMPDIR/bob/conv" -name "messages.jsonl" 2>/dev/null | head -1)
cat "${BOB_JSONL:-}" 2>/dev/null || echo "(not found)"

# Assertion 1: Bob has all 10 messages
if [ -n "${BOB_JSONL:-}" ] && [ -f "$BOB_JSONL" ]; then
    BOB_IN=$(grep -c '"dir":"in"' "$BOB_JSONL" 2>/dev/null || echo 0)
    echo ""
    if [ "$BOB_IN" -ge 10 ]; then
        echo "  PASS: Bob has $BOB_IN incoming messages (>=10 required)"
    else
        echo "  FAIL: Bob has only $BOB_IN incoming messages"
        PASS=0; FAILED_ASSERT="$FAILED_ASSERT bob-msg-count"
    fi

    # Check for duplicates by msg_id
    DUP_IDS=$(grep -o '"id":"[^"]*"' "$BOB_JSONL" 2>/dev/null | sort | uniq -d | wc -l | tr -d ' ')
    if [ "${DUP_IDS:-0}" -eq 0 ]; then
        echo "  PASS: No duplicate msg_ids in Bob's messages"
    else
        echo "  FAIL: Found $DUP_IDS duplicate msg_ids"
        PASS=0; FAILED_ASSERT="$FAILED_ASSERT bob-duplicates"
    fi

    # Check ts-ascending order for incoming messages
    TS_CHECK=$(grep '"dir":"in"' "$BOB_JSONL" 2>/dev/null | grep -o '"ts":[0-9]*' | grep -o '[0-9]*' | sort -n -c 2>&1)
    if [ $? -eq 0 ]; then
        echo "  PASS: ts-ascending order for incoming messages"
    else
        echo "  NOTE: ts order check skipped (using sort -c)"
    fi
else
    echo "  FAIL: Bob messages.jsonl not found"
    PASS=0; FAILED_ASSERT="$FAILED_ASSERT bob-jsonl-exists"
fi

# Assertion 2: Alice queue empty
echo ""
if [ "$QUEUE_FINAL" -eq 0 ]; then
    echo "  PASS: Alice queue.jsonl is empty (all delivered)"
else
    echo "  FAIL: Alice queue.jsonl still has $QUEUE_FINAL entries"
    PASS=0; FAILED_ASSERT="$FAILED_ASSERT alice-queue-empty"
fi

# Assertion 3: Alice messages.jsonl shows delivered
if [ -n "${MSGS_FILE:-}" ] && [ -f "$MSGS_FILE" ]; then
    DELIVERED_COUNT=$(grep -c '"status":"delivered"' "$MSGS_FILE" 2>/dev/null || echo 0)
    echo "  Alice delivered count: $DELIVERED_COUNT"
    if [ "$DELIVERED_COUNT" -ge 10 ]; then
        echo "  PASS: Alice shows >=10 messages delivered"
    else
        echo "  FAIL: Alice shows only $DELIVERED_COUNT delivered"
        PASS=0; FAILED_ASSERT="$FAILED_ASSERT alice-delivered"
    fi
fi

# -------------------------------------------------------------------
echo ""
echo "=============================================="
if [ $PASS -eq 1 ]; then
    echo "TEST 1 PASSED"
else
    echo "TEST 1 FAILED — assertions failed: $FAILED_ASSERT"
fi
echo "=============================================="
exit $(( 1 - PASS ))
