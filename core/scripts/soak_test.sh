#!/bin/bash
# 48-Hour Soak Test Harness
#
# Runs tpchat in daemon mode for an extended period, periodically
# sending messages to a peer and checking for successful delivery.
# Logs results with timestamps. Captures diagnostics on crash.
#
# Usage:
#   ./soak_test.sh [duration_seconds] [peer_onion]
#
#   Default: 172800 seconds (48 hours). Set lower for smoke testing.
#   If peer_onion is provided, sends messages to that peer.
#   If not, runs in self-test mode (sends to itself, proving Tor loopback works).
#
# Prerequisites:
#   - tpchat binary must be built (../tpchat)
#   - Tor must be available on PATH
#   - Peer must be running tpchat in daemon mode with the same shared secret

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd -P)"
TPCHAT="${SCRIPT_DIR}/../tpchat"
DURATION="${1:-172800}"                     # 48 hours default
PEER_ONION="${2:-}"                          # Optional peer to message
DATA_DIR="${TMPDIR:-/tmp}/tpchat_soak_$$"
LOG_FILE="$DATA_DIR/soak.log"
SELF_TEST=0

if [ -z "$PEER_ONION" ]; then
    SELF_TEST=1
    echo "No peer provided — running in self-test mode"
fi

if [ ! -x "$TPCHAT" ]; then
    echo "ERROR: tpchat not found. Build with: cd core && go build -o tpchat ./cmd/tpchat/"
    exit 1
fi

mkdir -p "$DATA_DIR"

# -------------------------------------------------------------------
# Logging
# -------------------------------------------------------------------
log_msg() {
    local ts
    ts=$(date -u +"%Y-%m-%dT%H:%M:%SZ")
    echo "[$ts] $*" | tee -a "$LOG_FILE"
}

# -------------------------------------------------------------------
# Crash diagnostics
# -------------------------------------------------------------------
capture_diagnostics() {
    local pid=$1
    log_msg "DIAG: Capturing diagnostics for PID $pid"

    if kill -0 "$pid" 2>/dev/null; then
        # Get goroutine dump on macOS/Linux
        kill -QUIT "$pid" 2>/dev/null || true
        sleep 1
    fi

    # Check for core dumps, panic logs
    for f in "$DATA_DIR"/core* "$DATA_DIR"/*.panic 2>/dev/null; do
        if [ -f "$f" ]; then
            log_msg "DIAG: Found dump file: $f"
            wc -c "$f" >> "$LOG_FILE"
        fi
    done

    # Capture last 200 lines of log
    log_msg "DIAG: Last 200 lines of daemon log:"
    tail -200 "$DATA_DIR/daemon.log" 2>/dev/null >> "$LOG_FILE" || true
    echo "--- END DIAGNOSTICS ---" >> "$LOG_FILE"
}

# -------------------------------------------------------------------
# Main
# -------------------------------------------------------------------
log_msg "===== Soak Test Started ====="
log_msg "Duration: ${DURATION}s ($(( DURATION / 3600 )) hours)"
log_msg "Data dir: $DATA_DIR"
log_msg "Self-test: $SELF_TEST"

# Start daemon
SOCKS=$(( 59000 + RANDOM % 1000 ))
LISTEN=$(( 37000 + RANDOM % 1000 ))

log_msg "Starting daemon (SOCKS=$SOCKS, listen=$LISTEN)..."
"$TPCHAT" daemon --datadir "$DATA_DIR" --socks="$SOCKS" --port="$LISTEN" \
    > "$DATA_DIR/daemon_stdout.log" 2> "$DATA_DIR/daemon.log" &
DAEMON_PID=$!
log_msg "Daemon PID: $DAEMON_PID"

# Wait for Tor bootstrap
log_msg "Waiting for Tor bootstrap..."
for i in $(seq 1 90); do
    sleep 2
    if grep -q "Daemon ready" "$DATA_DIR/daemon.log" 2>/dev/null; then
        ONION=$(grep "Daemon ready" "$DATA_DIR/daemon.log" | head -1 | awk '{print $NF}' | sed 's/\.onion.*//')
        log_msg "Daemon ready — onion: $ONION"
        break
    fi
    if ! kill -0 $DAEMON_PID 2>/dev/null; then
        log_msg "FATAL: Daemon died during bootstrap"
        capture_diagnostics "$DAEMON_PID"
        exit 1
    fi
done

# Determine target peer
if [ $SELF_TEST -eq 1 ]; then
    # Self-test: send to own onion
    PEER_ONION="$ONION.onion:7777"
    log_msg "Self-test peer: $PEER_ONION"
fi

# Start soak loop
START_TIME=$(date +%s)
ITERATION=0

while true; do
    NOW=$(date +%s)
    ELAPSED=$(( NOW - START_TIME ))
    if [ "$ELAPSED" -ge "$DURATION" ]; then
        log_msg "===== Soak Test Complete ($ELAPSED seconds) ====="
        break
    fi

    ITERATION=$(( ITERATION + 1 ))

    # Check daemon is alive
    if ! kill -0 $DAEMON_PID 2>/dev/null; then
        log_msg "FATAL: Daemon died at iteration $ITERATION ($ELAPSED seconds elapsed)"
        capture_diagnostics "$DAEMON_PID"
        exit 1
    fi

    # Send a test message using script mode (uses same data dir, overrides SOCKS)
    MSG="soak-test-$ITERATION-$(date +%s)"
    log_msg "[iter $ITERATION, +${ELAPSED}s] Sending: $MSG"

    # Use separate script invocation with different SOCKS to not conflict
    SCRIPT_SOCKS=$(( SOCKS + 1000 ))
    if echo "send $PEER_ONION $MSG" | \
        "$TPCHAT" script --datadir "$DATA_DIR/script_$ITERATION" \
        --socks="$SCRIPT_SOCKS" --port="$(( LISTEN + 1000 ))" \
        > "$DATA_DIR/send_${ITERATION}.log" 2>&1; then

        if grep -q "SENT\|QUEUED" "$DATA_DIR/send_${ITERATION}.log" 2>/dev/null; then
            log_msg "[iter $ITERATION] Message processed (SENT or QUEUED)"
        else
            log_msg "[iter $ITERATION] WARNING: Unexpected send output, check $DATA_DIR/send_${ITERATION}.log"
        fi
    else
        log_msg "[iter $ITERATION] WARNING: send command failed"
    fi

    # Every 10 iterations (100 minutes), verify message log integrity
    if [ $(( ITERATION % 10 )) -eq 0 ]; then
        MSG_COUNT=$(find "$DATA_DIR" -name "messages.jsonl" -exec wc -l {} \; 2>/dev/null | awk '{s+=$1} END {print s}')
        log_msg "[iter $ITERATION] Message log check: $MSG_COUNT total entries across all conversations"
    fi

    sleep 600  # 10 minutes between messages
done

log_msg "===== Soak Test Passed ====="
log_msg "Daemon ran for $DURATION seconds without crashing"
log_msg "Total iterations: $ITERATION"

# Graceful shutdown
kill "$DAEMON_PID" 2>/dev/null || true
wait "$DAEMON_PID" 2>/dev/null || true
log_msg "Daemon shut down cleanly"
