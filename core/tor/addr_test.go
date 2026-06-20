package tor

import "testing"

func TestDialAddr(t *testing.T) {
	want := "abc.onion:7777"
	for _, in := range []string{
		"abc",
		"abc.onion",
		"abc.onion:7777",
		"http://abc.onion",
		"https://abc.onion:7777",
		"abc.onion.onion", // accidental double suffix
	} {
		if got := DialAddr(in); got != want {
			t.Errorf("DialAddr(%q) = %q, want %q", in, got, want)
		}
	}
}
