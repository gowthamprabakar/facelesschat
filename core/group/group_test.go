package group

import (
	"testing"
)

func TestFrameRoundTrip(t *testing.T) {
	key, err := NewKeyHex()
	if err != nil || len(key) != 64 {
		t.Fatalf("key=%q err=%v", key, err)
	}
	gid := "abc123abc123abc123abc123abc12300"
	frame, err := BuildFrame(gid, 2, SubMSG, []byte("hello group"), key)
	if err != nil {
		t.Fatal(err)
	}
	// frame begins with GROUP:<id>:2:MSG:
	if got := frame[:len("GROUP:"+gid+":2:MSG:")]; got != "GROUP:"+gid+":2:MSG:" {
		t.Fatalf("frame prefix = %q", got)
	}
	// parse the part after "GROUP:" the way protocol.Parse splits Fields
	// Fields = split(payloadAfterFirstColon, ":") => [id, epoch, subtype, b64]
	payload := frame[len("GROUP:"):]
	fields := splitColon(payload)
	pf, err := ParseFrame(fields)
	if err != nil {
		t.Fatal(err)
	}
	if pf.GroupID != gid || pf.Epoch != 2 || pf.Subtype != SubMSG {
		t.Fatalf("parsed = %+v", pf)
	}
	plain, err := DecryptPayload(pf.B64, key)
	if err != nil || string(plain) != "hello group" {
		t.Fatalf("decrypt = %q err=%v", plain, err)
	}
	// wrong key fails
	other, _ := NewKeyHex()
	if _, err := DecryptPayload(pf.B64, other); err == nil {
		t.Fatal("decrypt with wrong key should fail")
	}
}

func splitColon(s string) []string {
	out := []string{}
	cur := ""
	for _, c := range s {
		if c == ':' {
			out = append(out, cur)
			cur = ""
		} else {
			cur += string(c)
		}
	}
	return append(out, cur)
}
