package group

import (
	"encoding/json"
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

func TestInvitePayloadRoundTrip(t *testing.T) {
	secret := "one-to-one-secret"
	inv := InvitePayload{
		GroupID: "g1", Name: "crew", Epoch: 0, GroupKey: "deadbeef",
		Members: []string{"a.onion", "b.onion"}, TS: 99,
	}
	pt, _ := json.Marshal(inv)
	// INVITE travels over the 1:1 channel: encrypt with the peer secret
	frame, err := BuildFrame("g1", 0, SubInvite, pt, secret)
	if err != nil {
		t.Fatal(err)
	}
	fields := splitColon(frame[len("GROUP:"):])
	pf, _ := ParseFrame(fields)
	plain, err := DecryptPayload(pf.B64, secret)
	if err != nil {
		t.Fatal(err)
	}
	var got InvitePayload
	if json.Unmarshal(plain, &got) != nil || got.GroupKey != "deadbeef" || len(got.Members) != 2 || got.Name != "crew" {
		t.Fatalf("invite = %+v", got)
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
