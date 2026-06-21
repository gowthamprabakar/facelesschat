package mobile

import (
	"encoding/json"

	"github.com/terminalphone-chat/core/group"
)

// msgRef is a message id with its timestamp (for the no-backfill filter).
type msgRef struct {
	ID string
	TS int64
}

// pushPlan is what the receiver should enqueue back to the dialer after
// processing the dialer's digest.
type pushPlan struct {
	MsgIDs    []string
	Reactions []group.DigestReact
	SendKey   bool
}

// reactKey identifies a reaction independent of its on/off toggle and ts.
type reactKey struct{ target, sender, emoji string }

// digestPushPlan computes what the receiver (epoch myEpoch) should send back to
// the dialer, given the dialer's advertised digest. peerJoinTS is the dialer's
// active-member change_ts in the receiver's member list (no-backfill floor);
// peerActive is whether the dialer is active in the receiver's member list.
func digestPushPlan(myMsgs []msgRef, myReacts []group.DigestReact, peer group.DigestPayload, peerJoinTS int64, myEpoch int, peerActive bool) pushPlan {
	plan := pushPlan{SendKey: peerActive && peer.Epoch < myEpoch}

	have := make(map[string]bool, len(peer.MsgIDs))
	for _, id := range peer.MsgIDs {
		have[id] = true
	}
	for _, m := range myMsgs {
		if !have[m.ID] && m.TS >= peerJoinTS {
			plan.MsgIDs = append(plan.MsgIDs, m.ID)
		}
	}

	// Latest ts the peer holds per reaction key.
	peerReact := make(map[reactKey]int64, len(peer.Reactions))
	for _, r := range peer.Reactions {
		k := reactKey{r.Target, r.Sender, r.Emoji}
		if ts, ok := peerReact[k]; !ok || r.TS > ts {
			peerReact[k] = r.TS
		}
	}
	for _, r := range myReacts {
		if r.TS < peerJoinTS {
			continue
		}
		k := reactKey{r.Target, r.Sender, r.Emoji}
		if ts, ok := peerReact[k]; !ok || r.TS > ts {
			plan.Reactions = append(plan.Reactions, r)
		}
	}
	return plan
}

// ponytail: digestWindow=50 is the per-group reconciliation ceiling; raise it or
// loop over shared groups if completeness needs to grow.
const digestWindow = 50

// buildDigestFrame builds a DIGEST frame for targetOnion advertising the newest
// digestWindow messages of groupID, their reactions, and the member list. The
// frame is encrypted with the 1:1 secret shared with targetOnion.
func buildDigestFrame(groupID, targetOnion string) (string, error) {
	meta, err := store.ReadGroupMeta(groupID)
	if err != nil {
		return "", err
	}
	secret, err := store.SecretFor(targetOnion)
	if err != nil {
		return "", err
	}

	msgs, _ := store.ReadGroupMessages(groupID)
	start := 0
	if len(msgs) > digestWindow {
		start = len(msgs) - digestWindow
	}
	window := msgs[start:]
	ids := make([]string, 0, len(window))
	inWindow := make(map[string]bool, len(window))
	for _, m := range window {
		ids = append(ids, m.ID)
		inWindow[m.ID] = true
	}

	reacts, _ := store.ReadReactions(groupID)
	dr := make([]group.DigestReact, 0, len(reacts))
	for _, r := range reacts {
		if inWindow[r.Target] {
			dr = append(dr, group.DigestReact{Target: r.Target, Sender: r.Sender, Emoji: r.Emoji, On: r.On, TS: r.TS})
		}
	}

	dm := make([]group.DigestMember, 0, len(meta.Members))
	for _, m := range meta.Members {
		dm = append(dm, group.DigestMember{Onion: m.Onion, Status: m.Status, AddedBy: m.AddedBy, ChangeTS: m.ChangeTS})
	}

	payload := group.DigestPayload{GroupID: groupID, Epoch: meta.Epoch, MsgIDs: ids, Reactions: dr, Members: dm}
	pt, _ := json.Marshal(payload)
	return group.BuildFrame(groupID, meta.Epoch, group.SubDigest, pt, secret)
}
