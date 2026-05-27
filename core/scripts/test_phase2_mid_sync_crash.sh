#!/bin/bash
# Phase 2 Checkpoint 2 — Mid-SYNC crash recovery
# Queue survives SIGKILL, messages redeliver on restart.
# Portable: works on macOS (zsh/bash) and Linux.
set -u

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd -P)"
TPCHAT="${SCRIPT_DIR}/../tpchat"
TMPDIR=$(mktemp -d /tmp/tp_p2t2.XXXXXX)
PASS=1

cleanup() { pkill -9 -f "tor.*$TMPDIR" 2>/dev/null; pkill -9 -f "tpchat.*$TMPDIR" 2>/dev/null; sleep 2; rm -rf "$TMPDIR"; }
trap cleanup EXIT

pkill -9 -f "tor -f /tmp/tp_p2t2" 2>/dev/null || true
pkill -9 -f "tpchat.*/tmp/tp_p2t2" 2>/dev/null || true
sleep 2

echo "=== Phase 2 Checkpoint 2: Crash Recovery ==="

ALICE_DIR="$TMPDIR/alice"
BOB_DIR="$TMPDIR/bob"
mkdir -p "$ALICE_DIR" "$BOB_DIR"

TEST_SECRET="phase2-test-secret"


ALICE_SOCKS=$((55000 + RANDOM % 5000))
ALICE_PORT=$((46000 + RANDOM % 5000))
BOB_SOCKS=$((56000 + RANDOM % 5000))
BOB_PORT=$((56100 + RANDOM % 5000))
ALICE_PROXY="127.0.0.1:$ALICE_SOCKS"

# -------------------------------------------------------------------
# Step 1: Start Alice daemon
# -------------------------------------------------------------------
echo "[1] Starting Alice daemon..."
"$TPCHAT" daemon --datadir "$ALICE_DIR" --socks=$ALICE_SOCKS --port=$ALICE_PORT > "$TMPDIR/alice1.log" 2>&1 &
ALICE_DPID=$!

ALICE_ONION=""
for i in $(seq 1 120); do
    sleep 2
    ALICE_ONION=$(grep "Daemon ready" "$TMPDIR/alice1.log" 2>/dev/null | head -1 | awk '{print $NF}' | sed 's/\.onion.*//')
    if [ -n "$ALICE_ONION" ]; then echo "  Alice: $ALICE_ONION"; break; fi
    kill -0 $ALICE_DPID 2>/dev/null || { echo "  FATAL: Alice died"; cat "$TMPDIR/alice1.log"; exit 1; }
done
[ -z "${ALICE_ONION:-}" ] && { echo "FATAL: Alice not ready"; cat "$TMPDIR/alice1.log"; exit 1; }

# ALICE_PROXY already defined above

# -------------------------------------------------------------------
# Step 2: Get Bob onion (brief online, then offline)
# -------------------------------------------------------------------
echo "[2] Getting Bob onion..."
BOB_ONION=""
{ echo "listen"; echo "quit"; } | "$TPCHAT" script --datadir "$BOB_DIR" --socks=$BOB_SOCKS --port=$BOB_PORT \
    > "$TMPDIR/bob_setup_stdout.txt" 2>"$TMPDIR/bob_setup_stderr.txt" &
BOB_SETUP_PID=$!

for i in $(seq 1 120); do
    sleep 2
    BOB_ONION=$(grep "Onion:" "$TMPDIR/bob_setup_stderr.txt" 2>/dev/null | tail -1 | awk '{print $2}' | sed 's/\.onion.*//' | sed 's/:.*//')
    if [ -n "$BOB_ONION" ]; then echo "  Bob: $BOB_ONION"; break; fi
    kill -0 $BOB_SETUP_PID 2>/dev/null || break
done
kill $BOB_SETUP_PID 2>/dev/null || true
wait $BOB_SETUP_PID 2>/dev/null || true
pkill -f "tor.*$BOB_DIR" 2>/dev/null || true
sleep 3
echo "add-contact no-tor-client $TEST_SECRET" | "$TPCHAT" script --datadir "$BOB_DIR" --no-tor --tor-socks="$ALICE_PROXY" >/dev/null 2>&1 || true
echo "add-contact $ALICE_ONION $TEST_SECRET" | "$TPCHAT" script --datadir "$BOB_DIR" --no-tor --tor-socks="$ALICE_PROXY" >/dev/null 2>&1 || true

echo "  Contacts configured"


[ -z "${BOB_ONION:-}" ] && { echo "FATAL: Could not get Bob onion"; exit 1; }

# -------------------------------------------------------------------
sleep 10  # warm up Tor circuits

# Step 3: Queue 10 messages (Bob offline), using Alice's daemon Tor
# -------------------------------------------------------------------
echo "[3] Queuing 10 messages (Bob offline)..."
{
    echo "add-contact $BOB_ONION $TEST_SECRET"
    for i in $(seq 1 10); do
        echo "send $BOB_ONION crash-test-msg-$i"
    done
} | "$TPCHAT" script --datadir "$ALICE_DIR" --no-tor --tor-socks="$ALICE_PROXY" \
    > "$TMPDIR/send_output.txt" 2>/dev/null

QUEUE=$(find "$ALICE_DIR/conv" -name "queue.jsonl" 2>/dev/null | head -1)
QUEUE_BEFORE=$(wc -l < "$QUEUE" 2>/dev/null | tr -d ' ' || echo 0)
echo "  Queue before crash: $QUEUE_BEFORE entries"
[ "$QUEUE_BEFORE" -ge 5 ] && echo "  PASS: Queue populated ($QUEUE_BEFORE)" || { echo "  FAIL: Not enough queued messages ($QUEUE_BEFORE)"; PASS=0; }

# -------------------------------------------------------------------
# Step 4: SIGKILL Alice (simulate crash)
# -------------------------------------------------------------------
echo "[4] SIGKILL Alice (simulating crash)..."
ALICE_TOR_PID=$(ps aux | grep "tor.*$ALICE_DIR" | grep -v grep | awk '{print $2}' | head -1)
kill -9 $ALICE_DPID 2>/dev/null || true
kill -9 $ALICE_TOR_PID 2>/dev/null || true
sleep 3

# -------------------------------------------------------------------
# Step 5: Verify queue survived SIGKILL — validate JSON integrity
# -------------------------------------------------------------------
echo "[5] Verifying queue integrity on disk..."
QUEUE_FILE=$(find "$ALICE_DIR/conv" -name "queue.jsonl" 2>/dev/null | head -1)
if [ -n "${QUEUE_FILE:-}" ] && [ -f "$QUEUE_FILE" ]; then
    QUEUE_AFTER=$(wc -l < "$QUEUE_FILE" 2>/dev/null | tr -d ' ')
    echo "  Queue after crash: $QUEUE_AFTER entries"

    # JSON-validate every line
    CORRUPT=0
    LINE_NUM=0
    while IFS= read -r line; do
        LINE_NUM=$((LINE_NUM + 1))
        echo "$line" | python3 -c "import sys,json; json.loads(sys.stdin.readline())" 2>/dev/null || {
            echo "  CORRUPT LINE $LINE_NUM: $line"
            CORRUPT=1
        }
    done < "$QUEUE_FILE"
    echo "  Lines validated: $LINE_NUM"

    if [ "$QUEUE_AFTER" -ge "$QUEUE_BEFORE" ] && [ $CORRUPT -eq 0 ]; then
        echo "  PASS: Queue survived SIGKILL with $QUEUE_AFTER valid JSON lines"
    else
        echo "  FAIL: Queue corruption detected or entries lost"
        PASS=0
    fi
else
    echo "  FAIL: Queue file not found after crash"
    PASS=0
fi

# -------------------------------------------------------------------
# Step 6: Restart Alice daemon
# -------------------------------------------------------------------
echo "[6] Restarting Alice..."
"$TPCHAT" daemon --datadir "$ALICE_DIR" --socks=$ALICE_SOCKS --port=$ALICE_PORT > "$TMPDIR/alice2.log" 2>&1 &
ALICE_DPID2=$!

for i in $(seq 1 120); do
    sleep 2
    if grep -q "Daemon ready" "$TMPDIR/alice2.log" 2>/dev/null; then
        echo "  Alice restarted: $(grep 'Daemon ready' "$TMPDIR/alice2.log" | head -1 | awk '{print $NF}' | sed 's/\.onion.*//')"
        break
    fi
    kill -0 $ALICE_DPID2 2>/dev/null || { echo "  FATAL: Alice restart failed"; cat "$TMPDIR/alice2.log"; exit 1; }
done

# -------------------------------------------------------------------
# Step 7: Start Bob online (daemon mode)
# -------------------------------------------------------------------
echo "[7] Starting Bob online..."
"$TPCHAT" daemon --datadir "$BOB_DIR" --socks=$BOB_SOCKS --port=$BOB_PORT > "$TMPDIR/bob_online.log" 2>&1 &
BOB_DPID=$!

for i in $(seq 1 120); do
    sleep 2
    if grep -q "Daemon ready" "$TMPDIR/bob_online.log" 2>/dev/null; then
        echo "  Bob online: $(grep 'Daemon ready' "$TMPDIR/bob_online.log" | head -1 | awk '{print $NF}' | sed 's/\.onion.*//')"
        break
    fi
    kill -0 $BOB_DPID 2>/dev/null || { echo "  FATAL: Bob failed"; exit 1; }
done

# -------------------------------------------------------------------
# Step 8: Wait for redelivery
# -------------------------------------------------------------------
echo "[8] Waiting for retry worker redelivery (up to 150s)..."
IN_COUNT=0
MAX_WAIT=150
for i in $(seq 1 $((MAX_WAIT / 2))); do
    sleep 2
    BOB_JSONL=$(find "$TMPDIR/bob/conv" -name "messages.jsonl" 2>/dev/null | head -1)
    if [ -n "${BOB_JSONL:-}" ] && [ -f "$BOB_JSONL" ]; then
        IN_COUNT=$(grep -c '"dir":"in"' "$BOB_JSONL" 2>/dev/null || echo 0)
        if [ "$IN_COUNT" -ge 10 ]; then
            echo "  All 10 messages delivered to Bob after crash recovery (waited ~$((i*2))s)"
            break
        fi
    fi
    [ $((i % 15)) -eq 0 ] && echo "  ...$((i*2))s: ${IN_COUNT:-0}/10 messages received"
done

# -------------------------------------------------------------------
# Step 9: Assertions
# -------------------------------------------------------------------
echo ""
echo "[9] Assertions"
echo "================"

# Queue integrity
QUEUE_FINAL=$(wc -l < "$QUEUE_FILE" 2>/dev/null | tr -d ' ' || echo 0)
echo "  Alice queue final: $QUEUE_FINAL entries"
if [ "$QUEUE_FINAL" -eq 0 ]; then
    echo "  PASS: Alice queue.jsonl is empty (all delivered)"
else
    echo "  FAIL: Alice queue.jsonl still has $QUEUE_FINAL entries"
    PASS=0
fi

# Bob received messages
if [ -n "${BOB_JSONL:-}" ] && [ -f "$BOB_JSONL" ]; then
    BOB_IN=$(grep -c '"dir":"in"' "$BOB_JSONL" 2>/dev/null || echo 0)
    cat "$BOB_JSONL" 2>/dev/null
    echo "  Bob received: $BOB_IN messages"
    if [ "$BOB_IN" -ge 10 ]; then
        echo "  PASS: All 10 messages delivered after crash recovery"
    else
        echo "  FAIL: Only $BOB_IN messages delivered"
        PASS=0
    fi

    # Duplicate check
    DUP_IDS=$(grep -o '"id":"[^"]*"' "$BOB_JSONL" 2>/dev/null | sort | uniq -d | wc -l | tr -d ' ')
    if [ "${DUP_IDS:-0}" -eq 0 ]; then
        echo "  PASS: No duplicate msg_ids"
    else
        echo "  FAIL: $DUP_IDS duplicate msg_ids found"
        PASS=0
    fi
else
    echo "  FAIL: Bob messages.jsonl not found"
    PASS=0
fi

# Alice messages.jsonl shows delivered
ALICE_MSGS=$(find "$ALICE_DIR/conv" -name "messages.jsonl" 2>/dev/null | head -1)
if [ -n "${ALICE_MSGS:-}" ] && [ -f "$ALICE_MSGS" ]; then
    DELIVERED=$(grep -c '"status":"delivered"' "$ALICE_MSGS" 2>/dev/null || echo 0)
    echo "  Alice delivered: $DELIVERED"
    if [ "$DELIVERED" -ge 10 ]; then
        echo "  PASS: Alice shows >=10 messages delivered"
    else
        echo "  FAIL: Alice shows only $DELIVERED delivered"
        PASS=0
    fi
fi

echo ""
[ $PASS -eq 1 ] && echo "=== TEST 2 PASSED ===" || echo "=== TEST 2 FAILED ==="
exit $(( 1 - PASS ))
