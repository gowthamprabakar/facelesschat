package mobile

import (
	"testing"

	"github.com/terminalphone-chat/core/group"
)

func ids(p pushPlan) map[string]bool {
	m := map[string]bool{}
	for _, id := range p.MsgIDs {
		m[id] = true
	}
	return m
}

func TestDigestPushPlan_MissingMessages(t *testing.T) {
	my := []msgRef{{ID: "m1", TS: 100}, {ID: "m2", TS: 200}, {ID: "m3", TS: 300}}
	peer := group.DigestPayload{MsgIDs: []string{"m2"}, Epoch: 1}
	p := digestPushPlan(my, nil, peer, 0, 1, true)
	got := ids(p)
	if !got["m1"] || !got["m3"] || got["m2"] || len(p.MsgIDs) != 2 {
		t.Fatalf("want m1,m3 pushed; got %+v", p.MsgIDs)
	}
}

func TestDigestPushPlan_NoBackfill(t *testing.T) {
	// peer joined at TS 250; m1 (100) and m2 (200) predate the join and must NOT be pushed.
	my := []msgRef{{ID: "m1", TS: 100}, {ID: "m2", TS: 200}, {ID: "m3", TS: 300}}
	peer := group.DigestPayload{MsgIDs: nil, Epoch: 1}
	p := digestPushPlan(my, nil, peer, 250, 1, true)
	got := ids(p)
	if got["m1"] || got["m2"] || !got["m3"] || len(p.MsgIDs) != 1 {
		t.Fatalf("want only m3 pushed (>= join 250); got %+v", p.MsgIDs)
	}
}

func TestDigestPushPlan_EpochGate(t *testing.T) {
	peer := group.DigestPayload{Epoch: 2}
	// peer behind (2 < 3) and active -> send key.
	if !digestPushPlan(nil, nil, peer, 0, 3, true).SendKey {
		t.Fatalf("active+behind peer should get a key")
	}
	// peer behind but removed -> no key.
	if digestPushPlan(nil, nil, peer, 0, 3, false).SendKey {
		t.Fatalf("removed peer must NOT get a key")
	}
	// peer current -> no key.
	if digestPushPlan(nil, nil, group.DigestPayload{Epoch: 3}, 0, 3, true).SendKey {
		t.Fatalf("up-to-date peer should not get a key")
	}
}

func TestDigestPushPlan_MissingReactions(t *testing.T) {
	myReacts := []group.DigestReact{
		{Target: "m1", Sender: "a.onion", Emoji: "👍", TS: 50}, // peer already has this exact one
		{Target: "m1", Sender: "b.onion", Emoji: "❤", TS: 60},  // peer lacks -> push
	}
	peer := group.DigestPayload{
		Reactions: []group.DigestReact{{Target: "m1", Sender: "a.onion", Emoji: "👍", TS: 50}},
		Epoch:     1,
	}
	p := digestPushPlan(nil, myReacts, peer, 0, 1, true)
	if len(p.Reactions) != 1 || p.Reactions[0].Sender != "b.onion" {
		t.Fatalf("want only b.onion ❤ pushed; got %+v", p.Reactions)
	}
}

func TestDigestPushPlan_StaleReactionNotPushed(t *testing.T) {
	// peer has a NEWER toggle (ts 70) than mine (ts 50) for the same key -> do not push mine.
	myReacts := []group.DigestReact{{Target: "m1", Sender: "a.onion", Emoji: "👍", TS: 50}}
	peer := group.DigestPayload{
		Reactions: []group.DigestReact{{Target: "m1", Sender: "a.onion", Emoji: "👍", TS: 70}},
		Epoch:     1,
	}
	if len(digestPushPlan(nil, myReacts, peer, 0, 1, true).Reactions) != 0 {
		t.Fatalf("stale reaction must not be pushed")
	}
}

func TestDigestPushPlan_ReactionNoBackfill(t *testing.T) {
	// reaction at ts 100 predates the peer's join at 250 -> must not be pushed,
	// even though the peer has no entry for it.
	myReacts := []group.DigestReact{{Target: "m1", Sender: "a.onion", Emoji: "👍", TS: 100}}
	peer := group.DigestPayload{Epoch: 1}
	if len(digestPushPlan(nil, myReacts, peer, 250, 1, true).Reactions) != 0 {
		t.Fatalf("reaction predating peer join must not be pushed")
	}
}

func TestDigestPushPlan_NewerOffEventPushed(t *testing.T) {
	// I (receiver) hold a newer un-react (off@70); peer has only on@50.
	myReacts := []group.DigestReact{{Target: "m1", Sender: "a.onion", Emoji: "👍", On: false, TS: 70}}
	peer := group.DigestPayload{
		Reactions: []group.DigestReact{{Target: "m1", Sender: "a.onion", Emoji: "👍", On: true, TS: 50}},
		Epoch:     1,
	}
	got := digestPushPlan(nil, myReacts, peer, 0, 1, true).Reactions
	if len(got) != 1 || got[0].On != false || got[0].TS != 70 {
		t.Fatalf("newer off-event must be pushed with On=false@70; got %+v", got)
	}
}
