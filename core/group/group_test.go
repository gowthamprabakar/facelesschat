package group

import (
	"encoding/json"
	"strings"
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

func TestG2Payloads(t *testing.T) {
	// ADD/REMOVE travel under the group key; KEY under the 1:1 secret.
	gkey, _ := NewKeyHex()
	addPt, _ := json.Marshal(AddPayload{By: "a.onion", Member: "c.onion", TS: 5})
	f, _ := BuildFrame("g", 1, SubAdd, addPt, gkey)
	pf, err := ParseFrame(splitColon(f[len("GROUP:"):]))
	if err != nil || pf.Subtype != SubAdd {
		t.Fatalf("add parse: %+v err=%v", pf, err)
	}
	pl, _ := DecryptPayload(pf.B64, gkey)
	var ap AddPayload
	if json.Unmarshal(pl, &ap) != nil || ap.Member != "c.onion" || ap.By != "a.onion" {
		t.Fatalf("add payload = %+v", ap)
	}

	secret := "one-to-one"
	kp := KeyPayload{GroupID: "g", Epoch: 2, GroupKey: "newkeyhex", Members: []string{"a.onion", "b.onion"}, TS: 9}
	kpt, _ := json.Marshal(kp)
	kf, _ := BuildFrame("g", 2, SubKey, kpt, secret)
	kpf, _ := ParseFrame(splitColon(kf[len("GROUP:"):]))
	kpl, err := DecryptPayload(kpf.B64, secret)
	if err != nil {
		t.Fatal(err)
	}
	var got KeyPayload
	if json.Unmarshal(kpl, &got) != nil || got.Epoch != 2 || got.GroupKey != "newkeyhex" || len(got.Members) != 2 {
		t.Fatalf("key payload = %+v", got)
	}
}

func TestReactPayloadRoundTrip(t *testing.T) {
	gkey, _ := NewKeyHex()
	rp := ReactPayload{Sender: "a.onion", TargetMsgID: "m1", Emoji: "👍", On: true, TS: 7}
	pt, _ := json.Marshal(rp)
	f, err := BuildFrame("g", 0, SubReact, pt, gkey)
	if err != nil {
		t.Fatal(err)
	}
	pf, err := ParseFrame(splitColon(f[len("GROUP:"):]))
	if err != nil || pf.Subtype != SubReact {
		t.Fatalf("parse: %+v err=%v", pf, err)
	}
	plain, err := DecryptPayload(pf.B64, gkey)
	if err != nil {
		t.Fatal(err)
	}
	var got ReactPayload
	if json.Unmarshal(plain, &got) != nil || got.Emoji != "👍" || !got.On || got.TargetMsgID != "m1" {
		t.Fatalf("react = %+v", got)
	}
}

func TestDigestFrameRoundTrip(t *testing.T) {
	secret := "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"
	in := DigestPayload{
		GroupID: "g1", Epoch: 3,
		MsgIDs:  []string{"m1", "m2"},
		Reactions: []DigestReact{{Target: "m1", Sender: "a.onion", Emoji: "👍", TS: 10}},
		Members:   []DigestMember{{Onion: "a.onion", Status: "active", AddedBy: "b.onion", ChangeTS: 5}},
	}
	pt, _ := json.Marshal(in)
	frame, err := BuildFrame(in.GroupID, in.Epoch, SubDigest, pt, secret)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	// frame = "GROUP:g1:3:DIGEST:<b64>"; parse the fields after "GROUP:".
	fields := strings.SplitN(strings.TrimPrefix(frame, "GROUP:"), ":", 4)
	pf, err := ParseFrame(fields)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if pf.Subtype != SubDigest || pf.GroupID != "g1" || pf.Epoch != 3 {
		t.Fatalf("bad parsed frame: %+v", pf)
	}
	plain, err := DecryptPayload(pf.B64, secret)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	var out DigestPayload
	if err := json.Unmarshal(plain, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(out.MsgIDs) != 2 || out.MsgIDs[1] != "m2" || len(out.Reactions) != 1 ||
		out.Reactions[0].Emoji != "👍" || len(out.Members) != 1 || out.Members[0].Status != "active" {
		t.Fatalf("round-trip mismatch: %+v", out)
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
