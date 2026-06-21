// Package group builds and parses the GROUP wire frames and handles
// group-content encryption. Frame: GROUP:<group_id>:<epoch>:<subtype>:<b64>.
package group

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strconv"

	"github.com/terminalphone-chat/core/crypto"
)

const (
	SubMSG    = "MSG"
	SubInvite = "INVITE"
	SubLeave  = "LEAVE"
	SubAdd    = "ADD"
	SubRemove = "REMOVE"
	SubKey    = "KEY"
	SubReact  = "REACT"
	SubDigest = "DIGEST"
)

// NewKeyHex returns a fresh 32-byte group key as lowercase hex.
func NewKeyHex() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// BuildFrame encrypts plaintext with secretHex and formats the wire frame.
func BuildFrame(groupID string, epoch int, subtype string, plaintext []byte, secretHex string) (string, error) {
	enc, err := crypto.Encrypt(plaintext, secretHex)
	if err != nil {
		return "", fmt.Errorf("encrypt group payload: %w", err)
	}
	b64 := base64.StdEncoding.EncodeToString(enc)
	return fmt.Sprintf("GROUP:%s:%d:%s:%s", groupID, epoch, subtype, b64), nil
}

// ParsedFrame is a decomposed GROUP frame (payload still encrypted).
type ParsedFrame struct {
	GroupID string
	Epoch   int
	Subtype string
	B64     string
}

// ParseFrame interprets protocol.Message.Fields for a GROUP message:
// fields = [group_id, epoch, subtype, b64].
func ParseFrame(fields []string) (*ParsedFrame, error) {
	if len(fields) < 4 {
		return nil, fmt.Errorf("malformed GROUP frame: %d fields", len(fields))
	}
	epoch, err := strconv.Atoi(fields[1])
	if err != nil {
		return nil, fmt.Errorf("bad epoch %q: %w", fields[1], err)
	}
	return &ParsedFrame{GroupID: fields[0], Epoch: epoch, Subtype: fields[2], B64: fields[3]}, nil
}

// DecryptPayload base64-decodes and decrypts a frame payload with secretHex.
func DecryptPayload(b64, secretHex string) ([]byte, error) {
	enc, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, fmt.Errorf("group b64: %w", err)
	}
	return crypto.Decrypt(enc, secretHex)
}

// MsgPayload is the plaintext of a SubMSG frame (group-key encrypted on the wire).
type MsgPayload struct {
	Sender string `json:"sender"`
	MsgID  string `json:"msg_id"`
	Body   string `json:"body"`
	TS     int64  `json:"ts"`
}

// InvitePayload is the plaintext of a SubInvite frame (1:1-secret encrypted).
type InvitePayload struct {
	GroupID  string   `json:"group_id"`
	Name     string   `json:"name"`
	Epoch    int      `json:"epoch"`
	GroupKey string   `json:"group_key"`
	Members  []string `json:"members"`
	TS       int64    `json:"ts"`
}

// LeavePayload is the plaintext of a SubLeave frame (group-key encrypted).
type LeavePayload struct {
	Sender string `json:"sender"`
	TS     int64  `json:"ts"`
}

// AddPayload announces a new member (group-key encrypted).
type AddPayload struct {
	By     string `json:"by"`
	Member string `json:"member"`
	TS     int64  `json:"ts"`
}

// RemovePayload announces a removed member (group-key encrypted, old epoch).
type RemovePayload struct {
	By     string `json:"by"`
	Member string `json:"member"`
	TS     int64  `json:"ts"`
}

// ReactPayload is the plaintext of a SubReact frame (group-key encrypted).
// On=true adds the reaction; On=false removes it. Latest by TS per
// (sender,target,emoji) wins.
type ReactPayload struct {
	Sender      string `json:"sender"`
	TargetMsgID string `json:"target_msg_id"`
	Emoji       string `json:"emoji"`
	On          bool   `json:"on"`
	TS          int64  `json:"ts"`
}

// KeyPayload distributes a rotated group key to a remaining member
// (1:1-secret encrypted). Members is the post-rekey active set.
type KeyPayload struct {
	GroupID  string   `json:"group_id"`
	Epoch    int      `json:"epoch"`
	GroupKey string   `json:"group_key"`
	Members  []string `json:"members"`
	TS       int64    `json:"ts"`
}

// DigestReact is one reaction key advertised in a DigestPayload.
type DigestReact struct {
	Target string `json:"target"`
	Sender string `json:"sender"`
	Emoji  string `json:"emoji"`
	On     bool   `json:"on"`
	TS     int64  `json:"ts"`
}

// DigestMember is one member-list entry advertised in a DigestPayload.
type DigestMember struct {
	Onion    string `json:"onion"`
	Status   string `json:"status"`
	AddedBy  string `json:"added_by"`
	ChangeTS int64  `json:"change_ts"`
}

// DigestPayload is the plaintext of a SubDigest frame (1:1-secret encrypted).
// It advertises what the sender has so the receiver can enqueue what is missing.
type DigestPayload struct {
	GroupID   string         `json:"group_id"`
	Epoch     int            `json:"epoch"`
	MsgIDs    []string       `json:"msg_ids"`
	Reactions []DigestReact  `json:"reactions"`
	Members   []DigestMember `json:"members"`
}
