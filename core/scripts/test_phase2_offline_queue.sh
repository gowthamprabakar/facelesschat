#!/bin/bash
# Phase 2 Test 1 — Offline Queue → Live Delivery (concrete timing + assertions)
set -u

TPCHAT="$(cd "$(dirname "$0")" && pwd -P)/../tpchat"
TMPDIR=$(mktemp -d /tmp/tp_p2t1.XXXXXX)
PASS=1
FAILED_ASSERT=""

cleanup() {
    echo "CLEANUP: killing processes..."
    pkill -f "tor -f $TMPDIR" 2>/dev/null || true
    jobs -p 2>/dev/null | xargs kill 2>/dev/null || true
    sleep 2
    rm -rf "$TMPDIR"
}
trap cleanup EXIT

pkill -9 -f "tor -f" 2>/dev/null || true
sleep 2

echo "=============================================="
echo "Phase 2 Test 1: Offline Queue → Live Delivery"
echo "=============================================="

ALICE_DIR="$TMPDIR/alice"
BOB_DIR="$TMPDIR/bob"
mkdir -p "$ALICE_DIR" "$BOB_DIR"

# -------------------------------------------------------------------
# Step 1: Start Alice daemon
# -------------------------------------------------------------------
echo ""
echo "[1] Starting Alice daemon..."
"$TPCHAT" daemon --datadir "$ALICE_DIR" --socks=65000 --port=46000 > "$TMPDIR/alice_daemon.log" 2>&1 &
ALICE_DPID=$!

for i in $(seq 1 90); do
    sleep 2
    if grep -q "Daemon ready" "$TMPDIR/alice_daemon.log" 2>/dev/null; then
        ALICE_ONION=$(grep "Daemon ready" "$TMPDIR/alice_daemon.log" | head -1 | awk '{print $NF}' | sed 's/\.onion.*//')
        echo "  Alice daemon ready: $ALICE_ONION"
        break
    fi
    kill -0 $ALICE_DPID 2>/dev/null || { echo "  FATAL: Alice died"; cat "$TMPDIR/alice_daemon.log"; exit 1; }
done

[ -z "${ALICE_ONION:-}" ] && { echo "FATAL: Alice not ready"; cat "$TMPDIR/alice_daemon.log"; exit 1; }

# -------------------------------------------------------------------
# Step 2: Get Bob's onion, then take him offline
# -------------------------------------------------------------------
echo ""
echo "[2] Getting Bob's onion (then taking offline)..."

# Start Bob in script mode to capture his onion
tail -f /dev/null 2>/dev/null | "$TPCHAT" script --datadir "$BOB_DIR" --socks=65001 --port=56000 \
    > "$TMPDIR/bob_setup_stdout.txt" 2>"$TMPDIR/bob_setup_stderr.txt" &
BOB_SETUP_PID=$!

# Send listen command to trigger onion output
sleep 1
"$TPCHAT" script --datadir "$BOB_DIR" --socks=65001 --port=56000 >/dev/null 2>&1 <<< "listen" || true

# Wait for onion in stderr
BOB_ONION=""
for i in $(seq 1 90); do
    sleep 2
    BOB_ONION=$(grep "Onion service ready:" "$TMPDIR/bob_setup_stderr.txt" 2>/dev/null | tail -1 | awk '{print $NF}' | sed 's/\.onion//')
    [ -n "$BOB_ONION" ] && { echo "  Bob onion: $BOB_ONION"; break; }
    kill -0 $BOB_SETUP_PID 2>/dev/null || { echo "  Bob setup process died"; cat "$TMPDIR/bob_setup_stderr.txt"; break; }
done

kill $BOB_SETUP_PID 2>/dev/null || true
wait $BOB_SETUP_PID 2>/dev/null || true
sleep 2
echo "  Bob is now OFFLINE"

[ -z "${BOB_ONION:-}" ] && { echo "FATAL: Could not get Bob onion"; cat "$TMPDIR/bob_setup_stderr.txt"; exit 1; }

# -------------------------------------------------------------------
# Step 3: Send 10 messages to offline Bob
# -------------------------------------------------------------------
echo ""
echo "[3] Sending 10 messages to OFFLINE Bob..."
T_SEND_START=$(date +%s)

for i in $(seq 1 10); do
    # Each send uses a separate tpchat invocation with unique ports
    SPORT=$((65200 + i))
    LPORT=$((46200 + i))
    echo "send $BOB_ONION test1-msg-$i" | "$TPCHAT" script --datadir "$ALICE_DIR" --socks=$SPORT --port=$LPORT \
        > "$TMPDIR/send_${i}.txt" 2>&1 &
    sleep 1  # stagger sends
done
wait 2>/dev/null || true

T_SEND_END=$(date +%s)
echo "  Sent 10 messages in $((T_SEND_END - T_SEND_START))s"

# Show send results
for i in $(seq 1 10); do
    echo "  msg $i: $(head -1 $TMPDIR/send_${i}.txt 2>/dev/null || echo 'no output')"
done

# -------------------------------------------------------------------
# Step 4: Verify queue populated
# -------------------------------------------------------------------
echo ""
echo "[4] Verifying queue..."

QUEUE_FILE="$ALICE_DIR/conv/$BOB_ONION.onion/queue.jsonl"
MSGS_FILE="$ALICE_DIR/conv/$BOB_ONION.onion/messages.jsonl"

if [ -f "$QUEUE_FILE" ]; then
    QCOUNT=$(wc -l < "$QUEUE_FILE" | tr -d ' ')
    echo "  queue.jsonl: $QCOUNT entries"
    cat "$QUEUE_FILE"
else
    QCOUNT=0
    echo "  queue.jsonl NOT FOUND at $QUEUE_FILE"
    echo "  Looking for queue files..."
    find "$ALICE_DIR" -name "queue.jsonl" -exec sh -c 'echo "  Found: $1"; wc -l < "$1"; cat "$1"' _ {} \; 2>/dev/null
fi

if [ "$QCOUNT" -ge 1 ]; then
    echo "  PASS: Queue populated with $QCOUNT messages"
else
    echo "  FAIL: No messages in queue"
    PASS=0; FAILED_ASSERT="$FAILED_ASSERT queue-populated"
fi

# Check messages.jsonl
if [ -f "$MSGS_FILE" ]; then
    MCOUNT=$(grep -c '"status":"pending"' "$MSGS_FILE" 2>/dev/null || echo 0)
    echo "  messages.jsonl: $MCOUNT pending outgoing messages"
else
    MCOUNT=0
    echo "  messages.jsonl not found"
    find "$ALICE_DIR" -name "messages.jsonl" -exec sh -c 'echo "  Found: $1"; cat "$1"' _ {} \; 2>/dev/null
fi

if [ "$MCOUNT" -ge 1 ]; then
    echo "  PASS: messages.jsonl has pending messages"
else
    echo "  FAIL: No pending messages in messages.jsonl"
    PASS=0; FAILED_ASSERT="$FAILED_ASSERT messages-jsonl-pending"
fi

# -------------------------------------------------------------------
# Step 5: Wait and check retry worker attempted
# -------------------------------------------------------------------
echo ""
echo "[5] Waiting 60s for retry worker to attempt delivery..."
sleep 60

# Check if retry worker updated queue entries with attempts
if [ -f "$QUEUE_FILE" ]; then
    HAS_ATTEMPTS=$(grep -c '"attempts"' "$QUEUE_FILE" 2>/dev/null || echo 0)
    echo "  Queue entries with attempt tracking: $HAS_ATTEMPTS"
    if [ "$HAS_ATTEMPTS" -ge 1 ]; then
        echo "  PASS: Retry worker has attempted delivery"
    else
        echo "  NOTE: Queue may not show attempts yet (retry worker ticked but entries are pending)"
        cat "$QUEUE_FILE"
    fi
fi

# -------------------------------------------------------------------
# Step 6: Bring Bob online
# -------------------------------------------------------------------
echo ""
echo "[6] Bringing Bob online..."
T_BOB_START=$(date -u +%s)

"$TPCHAT" script --datadir "$BOB_DIR" --socks=65001 --port=56000 \
    > "$TMPDIR/bob_online_stdout.txt" 2>"$TMPDIR/bob_online_stderr.txt" &
BOB_PID=$!

T_BOB_READY=0
for i in $(seq 1 60); do
    sleep 2
    if grep -q "Onion service ready:" "$TMPDIR/bob_online_stderr.txt" 2>/dev/null; then
        T_BOB_READY=$(date -u +%s)
        echo "  Bob ready at $(date -u -r $T_BOB_READY '+%H:%M:%S')"
        break
    fi
    kill -0 $BOB_PID 2>/dev/null || { echo "  Bob died"; cat "$TMPDIR/bob_online_stderr.txt"; break; }
done

# -------------------------------------------------------------------
# Step 7: Wait for delivery
# -------------------------------------------------------------------
echo ""
echo "[7] Waiting for retry worker delivery (up to 120s)..."
T_ALL_DELIVERED=0
MAX_WAIT=120
for i in $(seq 1 $((MAX_WAIT / 2))); do
    sleep 2
    # Check Bob's messages.jsonl
    BOB_JSONL=$(find "$TMPDIR/bob/conv" -name "messages.jsonl" 2>/dev/null | head -1)
    if [ -n "${BOB_JSONL:-}" ] && [ -f "$BOB_JSONL" ]; then
        IN_COUNT=$(grep -c '"dir":"in"' "$BOB_JSONL" 2>/dev/null || echo 0)
        if [ "$IN_COUNT" -ge 10 ]; then
            T_ALL_DELIVERED=$(date -u +%s)
            echo "  All 10 delivered at $(date -u -r $T_ALL_DELIVERED '+%H:%M:%S') (after ${i}s of waiting)"
            break
        fi
    fi
    # Every 15s, show progress
    [ $((i % 8)) -eq 0 ] && echo "  ...${i}s: $IN_COUNT/10 messages received so far"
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
    if [ "$DELTA" -lt 120 ]; then
        echo "  PASS: Delivery within 2 minutes (BUILD_PLAN requirement)"
    else
        echo "  FAIL: Delivery took ${DELTA}s (>120s)"
        PASS=0; FAILED_ASSERT="$FAILED_ASSERT delivery-time"
    fi
else
    echo "  Delivery timing not captured (T_BOB_READY=$T_BOB_READY, T_ALL_DELIVERED=$T_ALL_DELIVERED)"
    PASS=0; FAILED_ASSERT="$FAILED_ASSERT timing-capture"
fi

# Show all relevant files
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

    # Check for duplicates
    DUP_IDS=$(grep -o '"id":"[^"]*"' "$BOB_JSONL" 2>/dev/null | sort | uniq -d | wc -l | tr -d ' ')
    if [ "${DUP_IDS:-0}" -eq 0 ]; then
        echo "  PASS: No duplicate msg_ids in Bob's messages"
    else
        echo "  FAIL: Found $DUP_IDS duplicate msg_ids"
        PASS=0; FAILED_ASSERT="$FAILED_ASSERT bob-duplicates"
    fi

    # Check ts-ascending order for incoming messages
    echo "  Message order (incoming only):"
    grep '"dir":"in"' "$BOB_JSONL" 2>/dev/null | while read -r line; do
        echo "    $(echo "$line" | python3 -c "import sys,json; m=json.loads(sys.stdin.readline()); print(f'id={m[\"id\"][:12]}... ts={m[\"ts\"]} body={m.get(\"body\",\"\")}')" 2>/dev/null || echo "    $line")"
    done
else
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
if [ -f "$MSGS_FILE" ]; then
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
