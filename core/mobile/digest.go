package mobile

import "github.com/terminalphone-chat/core/group"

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
