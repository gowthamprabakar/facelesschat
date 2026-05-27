#!/bin/bash
# Phase 2 Checkpoint 2 — Mid-SYNC crash recovery
# Queue survives SIGKILL, messages redeliver on restart
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd -P)"
TPCHAT="${SCRIPT_DIR}/../tpchat"
TMPDIR=$(mktemp -d /tmp/tp_p2c.XXXXXX)
PASS=1

cleanup() { pkill -9 -f "tor -f" 2>/dev/null; pkill -9 tpchat 2>/dev/null; sleep 2; rm -rf "$TMPDIR"; }
trap cleanup EXIT

echo "=== Phase 2 Checkpoint 2: Crash Recovery ==="

# Start Alice daemon
echo "[1] Starting Alice..."
"$TPCHAT" daemon --datadir "$TMPDIR/alice" --socks=62000 --port=42111 > "$TMPDIR/alice.log" 2>&1 &
for i in $(seq 1 60); do
    sleep 2
    ALICE_ONION=$(grep "Daemon ready" "$TMPDIR/alice.log" 2>/dev/null | head -1 | awk '{print $NF}' | sed 's/\.onion.*//')
    [ -n "$ALICE_ONION" ] && { echo "  Alice: $ALICE_ONION"; break; }
done

# Get Bob onion
echo "[2] Getting Bob onion..."
"$TPCHAT" script --datadir "$TMPDIR/bob" --socks=62001 --port=52111 > "$TMPDIR/bob_setup.txt" 2>"$TMPDIR/bob_setup_err.txt" &
BOB_SETUP=$!
for i in $(seq 1 60); do
    sleep 2
    BOB_ONION=$(grep "Onion:" "$TMPDIR/bob_setup_err.txt" 2>/dev/null | tail -1 | awk '{print $2}' | sed 's/\.onion.*//')
    [ -n "$BOB_ONION" ] && { echo "  Bob: $BOB_ONION"; break; }
done
kill $BOB_SETUP 2>/dev/null; wait $BOB_SETUP 2>/dev/null || true

# Queue 5 messages
echo "[3] Queuing 5 messages (Bob offline)..."
for i in 1 2 3 4 5; do
    echo "send $BOB_ONION crash-test-msg-$i" | "$TPCHAT" script --datadir "$TMPDIR/alice" --socks=62002 --port=42112 >/dev/null 2>&1 &
done
sleep 8

# Verify queue exists with entries
QUEUE="$TMPDIR/alice/conv/$BOB_ONION.onion/queue.jsonl"
QUEUE_BEFORE=$(wc -l < "$QUEUE" 2>/dev/null | tr -d ' ' || echo 0)
echo "  Queue before crash: $QUEUE_BEFORE entries"
[ "$QUEUE_BEFORE" -ge 3 ] && echo "  ✓ Queue populated" || { echo "  ✗ Not enough queued messages"; PASS=0; }

# SIGKILL Alice
echo "[4] SIGKILL Alice (simulating crash)..."
kill -9 $(cat "$TMPDIR/alice/tor/tor.pid" 2>/dev/null || echo 0) 2>/dev/null || true
kill -9 $(pgrep -f "tpchat daemon.*$TMPDIR/alice" 2>/dev/null || echo 0) 2>/dev/null || true
sleep 5

# Verify queue survived
QUEUE_AFTER=$(wc -l < "$QUEUE" 2>/dev/null | tr -d ' ' || echo 0)
echo "  Queue after crash: $QUEUE_AFTER entries"
[ "$QUEUE_AFTER" -ge "$QUEUE_BEFORE" ] && echo "  ✓ Queue survived SIGKILL" || { echo "  ✗ Queue lost entries"; PASS=0; }

# Restart Alice
echo "[5] Restarting Alice..."
"$TPCHAT" daemon --datadir "$TMPDIR/alice" --socks=62000 --port=42111 > "$TMPDIR/alice2.log" 2>&1 &
for i in $(seq 1 60); do
    sleep 2
    grep -q "Daemon ready" "$TMPDIR/alice2.log" 2>/dev/null && { echo "  Alice restarted"; break; }
done

# Start Bob online
echo "[6] Starting Bob..."
"$TPCHAT" script --datadir "$TMPDIR/bob" --socks=62001 --port=52111 > "$TMPDIR/bob_online.txt" 2>"$TMPDIR/bob_online_err.txt" &
for i in $(seq 1 60); do
    sleep 2
    grep -q "Onion:" "$TMPDIR/bob_online_err.txt" 2>/dev/null && { echo "  Bob online"; break; }
done

# Wait for delivery
echo "[7] Waiting for redelivery (120s)..."
sleep 120

# Trigger delivery
echo "send $BOB_ONION post-crash-msg" | "$TPCHAT" script --datadir "$TMPDIR/alice" --socks=62003 --port=42113 >/dev/null 2>&1
sleep 10

# Verify
BOB_JSONL=$(find "$TMPDIR/bob/conv" -name "messages.jsonl" 2>/dev/null | head -1)
if [ -f "$BOB_JSONL" ]; then
    IN_COUNT=$(grep -c '"dir":"in"' "$BOB_JSONL" 2>/dev/null || echo 0)
    echo "  Bob received: $IN_COUNT messages"
    [ "$IN_COUNT" -ge 3 ] && echo "  ✓ Messages delivered after crash recovery" || { echo "  ✗ Insufficient delivery ($IN_COUNT)"; PASS=0; }
fi

[ $PASS -eq 1 ] && echo "=== CHECKPOINT 2 PASSED ===" || echo "=== CHECKPOINT 2 FAILED ==="
exit $(( 1 - PASS ))
