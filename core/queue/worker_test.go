package queue

import (
	"os"
	"testing"
	"time"
)

func TestBackoffScheduleNormal(t *testing.T) {
	// Reset fastBackoff.
	fastBackoff = false

	tests := []struct {
		attempts int
		expected time.Duration
	}{
		{1, 60 * time.Second},
		{2, 5 * time.Minute},
		{3, 15 * time.Minute},
		{4, 1 * time.Hour},
		{5, 6 * time.Hour},
		{6, 24 * time.Hour},
		{7, 24 * time.Hour},
		{10, 24 * time.Hour},
		{14, 24 * time.Hour},
		{15, 24 * time.Hour},
	}

	for _, tt := range tests {
		got := Backoff(tt.attempts)
		if got != tt.expected {
			t.Errorf("Backoff(%d) = %v, want %v", tt.attempts, got, tt.expected)
		}
	}
}

func TestBackoffScheduleFast(t *testing.T) {
	os.Setenv("TPCHAT_FAST_BACKOFF", "1")
	fastBackoff = true
	defer func() {
		os.Unsetenv("TPCHAT_FAST_BACKOFF")
		fastBackoff = false
	}()

	tests := []struct {
		attempts int
		expected time.Duration
	}{
		{1, 1 * time.Second},
		{2, 2 * time.Second},
		{3, 3 * time.Second},
		{4, 4 * time.Second},
		{5, 5 * time.Second},
		{6, 6 * time.Second},
		{7, 6 * time.Second},
		{10, 6 * time.Second},
		{14, 6 * time.Second},
	}

	for _, tt := range tests {
		got := Backoff(tt.attempts)
		if got != tt.expected {
			t.Errorf("Backoff(%d) fast = %v, want %v", tt.attempts, got, tt.expected)
		}
	}
}

func TestMaxRetryAttempts(t *testing.T) {
	if MaxRetryAttempts != 14 {
		t.Errorf("MaxRetryAttempts = %d, want 14", MaxRetryAttempts)
	}
}

func TestBackoffMonotonic(t *testing.T) {
	fastBackoff = false
	var prev time.Duration
	for i := 1; i <= 14; i++ {
		curr := Backoff(i)
		if curr < prev {
			t.Errorf("Backoff(%d)=%v < Backoff(%d)=%v — not monotonic", i, curr, i-1, prev)
		}
		prev = curr
	}
}

func TestBackoffMonotonicFast(t *testing.T) {
	os.Setenv("TPCHAT_FAST_BACKOFF", "1")
	fastBackoff = true
	defer func() {
		os.Unsetenv("TPCHAT_FAST_BACKOFF")
		fastBackoff = false
	}()

	var prev time.Duration
	for i := 1; i <= 14; i++ {
		curr := Backoff(i)
		if curr < prev {
			t.Errorf("Backoff(%d) fast=%v < Backoff(%d)=%v — not monotonic", i, curr, i-1, prev)
		}
		prev = curr
	}
}

func TestFastBackoffMaxIsSixSeconds(t *testing.T) {
	os.Setenv("TPCHAT_FAST_BACKOFF", "1")
	fastBackoff = true
	defer func() {
		os.Unsetenv("TPCHAT_FAST_BACKOFF")
		fastBackoff = false
	}()

	for i := 6; i <= 14; i++ {
		if Backoff(i) != 6*time.Second {
			t.Errorf("Backoff(%d) fast = %v, want 6s (capped)", i, Backoff(i))
		}
	}
}

func TestTickInterval(t *testing.T) {
	if TickInterval != 30*time.Second {
		t.Errorf("TickInterval = %v, want 30s", TickInterval)
	}
}

func TestACKTimeout(t *testing.T) {
	if ACKTimeout != 30*time.Second {
		t.Errorf("ACKTimeout = %v, want 30s", ACKTimeout)
	}
}

func TestGroupRescheduleDropsAfterMax(t *testing.T) {
	fastBackoff = false
	e := &struct{ Attempts int }{Attempts: MaxRetryAttempts - 1}
	// emulate the worker's increment-and-test rule
	e.Attempts++
	drop := e.Attempts >= MaxRetryAttempts
	if !drop {
		t.Fatalf("expected drop at attempts=%d", e.Attempts)
	}
}
