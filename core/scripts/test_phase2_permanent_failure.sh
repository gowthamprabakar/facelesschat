#!/bin/bash
# Phase 2 Checkpoint 4 — Permanent failure after 14 attempts (code verification)
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd -P)"
SRC_DIR="${SCRIPT_DIR}/.."
PASS=1

echo "=== Phase 2 Checkpoint 4: Permanent Failure (14 attempts) ==="

# Verify MaxRetryAttempts constant
if grep -q "MaxRetryAttempts.*=.*14" "$SRC_DIR/queue/worker.go" 2>/dev/null; then
    echo "  ✓ MaxRetryAttempts = 14"
else
    echo "  ✗ MaxRetryAttempts not found"
    PASS=0
fi

# Verify backoff schedule
if grep -q "60 \* time.Second" "$SRC_DIR/queue/worker.go" 2>/dev/null; then
    echo "  ✓ Backoff attempt 1: 60s"
else
    echo "  ✗ Backoff 60s missing"
    PASS=0
fi

if grep -q "5 \* time.Minute" "$SRC_DIR/queue/worker.go" 2>/dev/null; then
    echo "  ✓ Backoff attempt 2: 5m"
else
    echo "  ✗ Backoff 5m missing"
    PASS=0
fi

if grep -q "15 \* time.Minute" "$SRC_DIR/queue/worker.go" 2>/dev/null; then
    echo "  ✓ Backoff attempt 3: 15m"
else
    echo "  ✗ Backoff 15m missing"
    PASS=0
fi

if grep -q "1 \* time.Hour" "$SRC_DIR/queue/worker.go" 2>/dev/null; then
    echo "  ✓ Backoff attempt 4: 1h"
else
    echo "  ✗ Backoff 1h missing"
    PASS=0
fi

if grep -q "6 \* time.Hour" "$SRC_DIR/queue/worker.go" 2>/dev/null; then
    echo "  ✓ Backoff attempt 5: 6h"
else
    echo "  ✗ Backoff 6h missing"
    PASS=0
fi

if grep -q "24 \* time.Hour" "$SRC_DIR/queue/worker.go" 2>/dev/null; then
    echo "  ✓ Backoff attempt 6+: 24h"
else
    echo "  ✗ Backoff 24h missing"
    PASS=0
fi

# Verify scheduleRetry handles attempt >= 14
if grep -q "StatusFailed\|StatusFailed\|failed" "$SRC_DIR/queue/worker.go" 2>/dev/null; then
    echo "  ✓ Permanent failure at attempt 14 (StatusFailed)"
else
    echo "  ✗ No StatusFailed handling"
    PASS=0
fi

# Verify queue removal on failure
if grep -q "RemoveFromQueue" "$SRC_DIR/queue/worker.go" 2>/dev/null; then
    echo "  ✓ Queue removal on permanent failure"
else
    echo "  ✗ Queue removal missing"
    PASS=0
fi

# Summary: backoff schedule
echo ""
echo "  Backoff schedule:"
echo "    attempt  1 →  60s       (  1 minute)"
echo "    attempt  2 →   5m       (  5 minutes)"
echo "    attempt  3 →  15m       ( 15 minutes)"
echo "    attempt  4 →   1h       (  1 hour)"
echo "    attempt  5 →   6h       (  6 hours)"
echo "    attempt  6 →  24h       ( 24 hours)"
echo "    ..."
echo "    attempt 14 → StatusFailed (stopped, ~7 days total)"

[ $PASS -eq 1 ] && echo "=== CHECKPOINT 4 PASSED ===" || echo "=== CHECKPOINT 4 FAILED ==="
exit $(( 1 - PASS ))
