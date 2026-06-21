package storage

import (
	"testing"
)

func TestReactionStore(t *testing.T) {
	s, _ := NewStore(t.TempDir())
	gid := "g1g1g1g1g1g1g1g1g1g1g1g1g1g1g100"
	s.CreateGroupMeta(&GroupMeta{ID: gid, Name: "x", CreatedAt: 1, KeysByEpoch: map[string]string{}})

	s.AppendReaction(gid, &ReactionEntry{Target: "m1", Sender: "a.onion", Emoji: "👍", On: true, TS: 10})
	s.AppendReaction(gid, &ReactionEntry{Target: "m1", Sender: "b.onion", Emoji: "👍", On: true, TS: 11})
	rs, err := s.ReadReactions(gid)
	if err != nil || len(rs) != 2 {
		t.Fatalf("reactions = %d err=%v", len(rs), err)
	}
	if rs[0].Emoji != "👍" || rs[0].Sender != "a.onion" {
		t.Fatalf("first = %+v", rs[0])
	}
}

func TestApplyMemberLWW(t *testing.T) {
	m := &GroupMeta{Members: []GroupMember{{Onion: "a.onion", Status: "active", ChangeTS: 10}}}

	// add a new member
	m.ApplyMember("b.onion", "active", "a.onion", 11)
	if len(m.Members) != 2 {
		t.Fatalf("len = %d", len(m.Members))
	}

	// newer change wins (remove a)
	m.ApplyMember("a.onion", "removed", "b.onion", 20)
	if m.Members[0].Status != "removed" || m.Members[0].ChangeTS != 20 {
		t.Fatalf("a = %+v", m.Members[0])
	}

	// older change is ignored (stale re-add of a at ts=15 < 20)
	m.ApplyMember("a.onion", "active", "x.onion", 15)
	if m.Members[0].Status != "removed" {
		t.Fatalf("stale change applied: %+v", m.Members[0])
	}

	// equal-or-newer re-add flips back
	m.ApplyMember("a.onion", "active", "x.onion", 21)
	if m.Members[0].Status != "active" || m.Members[0].ChangeTS != 21 {
		t.Fatalf("re-add = %+v", m.Members[0])
	}
}

func TestGroupStorage(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gid := "abc123abc123abc123abc123abc12300"
	meta := &GroupMeta{
		ID: gid, Name: "crew", CreatedAt: 1, Epoch: 0,
		KeysByEpoch: map[string]string{},
		Members: []GroupMember{
			{Onion: "me.onion", Status: "active", ChangeTS: 1},
			{Onion: "bob.onion", Status: "active", ChangeTS: 1},
		},
	}
	if err := s.CreateGroupMeta(meta); err != nil {
		t.Fatal(err)
	}

	// key round-trips through device-key encryption at rest
	if err := s.SetGroupKey(gid, 0, "deadbeef"); err != nil {
		t.Fatal(err)
	}
	got, err := s.GroupKey(gid, 0)
	if err != nil || got != "deadbeef" {
		t.Fatalf("GroupKey = %q, %v", got, err)
	}
	// stored value must be encrypted, not the raw key
	rm, _ := s.ReadGroupMeta(gid)
	if rm.KeysByEpoch["0"] == "deadbeef" {
		t.Fatal("group key stored in plaintext")
	}

	// messages: append + dedup by id + ts order
	s.AppendGroupMessage(gid, &GroupMessage{ID: "m2", Sender: "bob.onion", Dir: "in", Type: "text", Body: "two", TS: 20})
	s.AppendGroupMessage(gid, &GroupMessage{ID: "m1", Sender: "me.onion", Dir: "out", Type: "text", Body: "one", TS: 10})
	s.AppendGroupMessage(gid, &GroupMessage{ID: "m1", Sender: "me.onion", Dir: "out", Type: "text", Body: "one", TS: 10}) // dup
	msgs, _ := s.ReadGroupMessages(gid)
	if len(msgs) != 2 || msgs[0].ID != "m1" || msgs[1].ID != "m2" {
		t.Fatalf("messages = %+v", msgs)
	}

	// send queue: append two targets, remove one
	s.AppendGroupSend(gid, &GroupSendEntry{MsgID: "m1", Target: "bob.onion", Frame: "F"})
	s.AppendGroupSend(gid, &GroupSendEntry{MsgID: "m1", Target: "cara.onion", Frame: "F"})
	if q, _ := s.ReadGroupSends(gid); len(q) != 2 {
		t.Fatalf("queue = %d", len(q))
	}
	s.RemoveGroupSend(gid, "m1", "bob.onion")
	q, _ := s.ReadGroupSends(gid)
	if len(q) != 1 || q[0].Target != "cara.onion" {
		t.Fatalf("after remove = %+v", q)
	}

	if gs, _ := s.ListGroups(); len(gs) != 1 || gs[0] != gid {
		t.Fatalf("ListGroups = %v", gs)
	}
}
