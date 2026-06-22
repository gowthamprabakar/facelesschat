// Package storage manages the append-only JSONL message log,
// queue files, and conversation metadata on disk.
//
// Layout:
//
//	conv/<peer_onion>/
//	  meta.json
//	  messages.jsonl
//	  messages.jsonl.lock  (flock target)
//	  queue.jsonl
//	  queue.jsonl.lock     (flock target)
//	  files/               (voice_<id>.opus, image_<id>.webp)
//
// Concurrency: every write to .jsonl files must hold an exclusive flock
// on the matching .lock file.
package storage

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Status values with precedence (higher = wins in conflict).
const (
	StatusPending   = "pending"
	StatusSent      = "sent"
	StatusDelivered = "delivered"
	StatusRead      = "read"
	StatusFailed    = "failed"
)

// statusPrecedence maps status strings to precedence values.
// Higher precedence wins when resolving conflicts.
var statusPrecedence = map[string]int{
	StatusPending:   0,
	StatusSent:      1,
	StatusDelivered: 2,
	StatusRead:      3,
	StatusFailed:    99,
}

// GenerateMsgID creates a unique message ID per the spec.
func GenerateMsgID(myOnion string) string {
	var randBytes [16]byte
	if _, err := rand.Read(randBytes[:]); err != nil {
		h := sha256.New()
		h.Write([]byte(myOnion))
		_ = binary.Write(h, binary.BigEndian, time.Now().UnixNano())
		sum := h.Sum(nil)
		return hex.EncodeToString(sum[:8])
	}
	h := sha256.New()
	h.Write([]byte(myOnion))
	_ = binary.Write(h, binary.BigEndian, time.Now().UnixNano())
	h.Write(randBytes[:])
	sum := h.Sum(nil)
	return hex.EncodeToString(sum[:8])
}

// File type constants.
const (
	FileTypeVoice = "voice"
	FileTypeImage = "image"
)

// Message represents a single message entry in the log.
type Message struct {
	ID       string `json:"id"`
	Dir      string `json:"dir"`            // "in" or "out"
	Type     string `json:"type"`           // "text", "voice", "image"
	Body     string `json:"body,omitempty"` // Text body
	File     string `json:"file,omitempty"` // Relative path to media file
	Duration int    `json:"duration,omitempty"`
	TS       int64  `json:"ts"` // Unix milliseconds
	Status   string `json:"status"`
	Attempts int    `json:"attempts,omitempty"`        // Retry counter
	NextTry  int64  `json:"next_attempt_ts,omitempty"` // Next retry time (unix ms)
}

// ConversationMeta stores per-conversation metadata.
type ConversationMeta struct {
	DisplayName   string `json:"display_name"`
	CreatedAt     int64  `json:"created_at"`
	SecretEnc     string `json:"shared_secret_encrypted"` // encrypted with master key (future)
	SecretPlain   string `json:"-"`                       // not persisted in meta.json
	LastReadCount int    `json:"last_read_count,omitempty"` // incoming msgs marked read
}

// Store manages message storage for all conversations.
type Store struct {
	mu          sync.Mutex
	root        string // $DATA_DIR/conv/
	identityDir string
	deviceKey   []byte
}

// NewStore creates a new Store. Generates device key on first launch.
func NewStore(dataDir string) (*Store, error) {
	root := filepath.Join(dataDir, "conv")
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, fmt.Errorf("create conv dir: %w", err)
	}
	identityDir := filepath.Join(dataDir, "identity")
	if err := os.MkdirAll(identityDir, 0700); err != nil {
		return nil, fmt.Errorf("create identity dir: %w", err)
	}
	keyPath := filepath.Join(identityDir, "device_key")
	key, err := os.ReadFile(keyPath)
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("read device key: %w", err)
		}
		key = make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, fmt.Errorf("generate device key: %w", err)
		}
		if err := os.WriteFile(keyPath, key, 0600); err != nil {
			return nil, fmt.Errorf("write device key: %w", err)
		}
	}
	return &Store{root: root, identityDir: identityDir, deviceKey: key}, nil
}

// ConvDir returns the directory for a conversation.
func (s *Store) ConvDir(onion string) string {
	return filepath.Join(s.root, sanitizeOnion(onion))
}

// InitConv creates a new conversation directory and meta file.
// Does NOT overwrite an existing meta.json — if one already exists, leaves it intact.
func (s *Store) InitConv(onion string, meta *ConversationMeta) error {
	dir := s.ConvDir(onion)
	if err := os.MkdirAll(filepath.Join(dir, "files"), 0700); err != nil {
		return err
	}

	metaPath := filepath.Join(dir, "meta.json")
	if _, err := os.Stat(metaPath); err == nil {
		// Meta already exists — don't overwrite.
		return nil
	}

	if meta == nil {
		meta = &ConversationMeta{
			CreatedAt: time.Now().UnixMilli(),
		}
	}

	return s.WriteMeta(onion, meta)
}

// WriteMeta writes conversation metadata to disk.
func (s *Store) WriteMeta(onion string, meta *ConversationMeta) error {
	metaPath := filepath.Join(s.ConvDir(onion), "meta.json")
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(metaPath, data, 0600)
}

// ReadMeta reads conversation metadata from disk.
func (s *Store) ReadMeta(onion string) (*ConversationMeta, error) {
	metaPath := filepath.Join(s.ConvDir(onion), "meta.json")
	data, err := os.ReadFile(metaPath)
	if err != nil {
		return nil, err
	}
	meta := &ConversationMeta{}
	if err := json.Unmarshal(data, meta); err != nil {
		return nil, err
	}
	return meta, nil
}

// SetDisplayName sets the conversation nickname (meta.DisplayName).
func (s *Store) SetDisplayName(onion, name string) error {
	meta, err := s.ReadMeta(onion)
	if err != nil {
		meta = &ConversationMeta{CreatedAt: time.Now().UnixMilli()}
	}
	meta.DisplayName = name
	return s.WriteMeta(onion, meta)
}

// IncomingCount returns the number of stored incoming messages.
func (s *Store) IncomingCount(onion string) (int, error) {
	msgs, err := s.ReadMessages(onion)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, m := range msgs {
		if m.Dir == "in" {
			n++
		}
	}
	return n, nil
}

// SetLastRead marks all current incoming messages as read.
func (s *Store) SetLastRead(onion string) error {
	n, err := s.IncomingCount(onion)
	if err != nil {
		return err
	}
	meta, err := s.ReadMeta(onion)
	if err != nil {
		meta = &ConversationMeta{CreatedAt: time.Now().UnixMilli()}
	}
	meta.LastReadCount = n
	return s.WriteMeta(onion, meta)
}

// Unread returns incoming messages not yet marked read.
func (s *Store) Unread(onion string) (int, error) {
	n, err := s.IncomingCount(onion)
	if err != nil {
		return 0, err
	}
	meta, err := s.ReadMeta(onion)
	if err != nil {
		return n, nil
	}
	u := n - meta.LastReadCount
	if u < 0 {
		u = 0
	}
	return u, nil
}

// LastMessage returns the newest message (by ts), or nil if none.
func (s *Store) LastMessage(onion string) (*Message, error) {
	msgs, err := s.ReadMessages(onion)
	if err != nil || len(msgs) == 0 {
		return nil, err
	}
	return msgs[len(msgs)-1], nil
}

// ClearMessages truncates the message log and queue for a conversation,
// keeping meta (contact + secret) intact.
func (s *Store) ClearMessages(onion string) error {
	dir := s.ConvDir(onion)
	for _, name := range []string{"messages.jsonl", "queue.jsonl"} {
		p := filepath.Join(dir, name)
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	// Reset read counter so a future incoming message isn't pre-counted as read.
	if meta, err := s.ReadMeta(onion); err == nil {
		meta.LastReadCount = 0
		if err := s.WriteMeta(onion, meta); err != nil {
			return err
		}
	}
	return nil
}

// ConvSummary is a one-line conversation summary for the Home list.
type ConvSummary struct {
	Onion    string `json:"onion"`
	Nickname string `json:"nickname"`
	LastBody string `json:"last_body"`
	LastDir  string `json:"last_dir"`
	LastTS   int64  `json:"last_ts"`
	Unread   int    `json:"unread"`
}

// ListConversationSummaries returns a summary per conversation.
func (s *Store) ListConversationSummaries() ([]ConvSummary, error) {
	convs, err := s.ListConvs()
	if err != nil {
		return nil, err
	}
	out := make([]ConvSummary, 0, len(convs))
	for _, onion := range convs {
		cs := ConvSummary{Onion: onion}
		if meta, err := s.ReadMeta(onion); err == nil {
			cs.Nickname = meta.DisplayName
		}
		if last, _ := s.LastMessage(onion); last != nil {
			cs.LastBody, cs.LastDir, cs.LastTS = last.Body, last.Dir, last.TS
		}
		cs.Unread, _ = s.Unread(onion)
		out = append(out, cs)
	}
	return out, nil
}

// SetSecret encrypts and stores a per-conversation shared secret.
func (s *Store) SetSecret(onion string, secret string) error {
	dir := s.ConvDir(onion)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	enc, err := s.encryptSecret(secret)
	if err != nil {
		return fmt.Errorf("encrypt secret: %w", err)
	}
	meta, err := s.ReadMeta(onion)
	if err != nil {
		meta = &ConversationMeta{CreatedAt: time.Now().UnixMilli()}
	}
	meta.SecretEnc = enc
	return s.WriteMeta(onion, meta)
}

// SecretFor loads and decrypts a per-conversation shared secret.
func (s *Store) SecretFor(onion string) (string, error) {
	meta, err := s.ReadMeta(onion)
	if err != nil {
		return "", fmt.Errorf("no meta for %s: %w", onion, err)
	}
	if meta.SecretEnc == "" {
		return "", fmt.Errorf("no shared secret for %s", onion)
	}
	return s.decryptSecret(meta.SecretEnc)
}

func (s *Store) encryptSecret(plaintext string) (string, error) {
	block, err := aes.NewCipher(s.deviceKey)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ciphertext := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(ciphertext), nil
}

func (s *Store) decryptSecret(encoded string) (string, error) {
	ciphertext, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(s.deviceKey)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonceSize := gcm.NonceSize()
	if len(ciphertext) < nonceSize {
		return "", fmt.Errorf("ciphertext too short")
	}
	nonce, ciphertext := ciphertext[:nonceSize], ciphertext[nonceSize:]
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", fmt.Errorf("decrypt secret: %w", err)
	}
	return string(plain), nil
}

// ListConvs returns all conversation onion addresses.
func (s *Store) ListConvs() ([]string, error) {
	entries, err := os.ReadDir(s.root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var convs []string
	for _, e := range entries {
		if e.IsDir() && strings.Contains(e.Name(), ".onion") {
			convs = append(convs, e.Name())
		}
	}
	sort.Strings(convs)
	return convs, nil
}

// AppendMessage appends a message line to messages.jsonl (flock-protected).
func (s *Store) AppendMessage(onion string, msg *Message) error {
	dir := s.ConvDir(onion)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	logPath := filepath.Join(dir, "messages.jsonl")
	lockPath := logPath + ".lock"
	return appendJSONL(logPath, lockPath, msg)
}

// AppendQueue appends an entry to queue.jsonl (flock-protected).
func (s *Store) AppendQueue(onion string, msg *Message) error {
	dir := s.ConvDir(onion)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	queuePath := filepath.Join(dir, "queue.jsonl")
	lockPath := queuePath + ".lock"
	return appendJSONL(queuePath, lockPath, msg)
}

// ReadMessages reads all messages for a conversation, resolving duplicates
// by keeping the highest-precedence status.
func (s *Store) ReadMessages(onion string) ([]*Message, error) {
	logPath := filepath.Join(s.ConvDir(onion), "messages.jsonl")
	return readJSONL(logPath)
}

// ReadQueue reads the current queue for a conversation.
func (s *Store) ReadQueue(onion string) ([]*Message, error) {
	queuePath := filepath.Join(s.ConvDir(onion), "queue.jsonl")
	return readJSONL(queuePath)
}

// RemoveFromQueue removes a specific message from the queue file.
// It reads the entire queue, filters out the msgID, and rewrites.
func (s *Store) RemoveFromQueue(onion string, msgID string) error {
	queuePath := filepath.Join(s.ConvDir(onion), "queue.jsonl")
	lockPath := queuePath + ".lock"

	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("flock queue lock: %w", err)
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)

	messages, err := readJSONL(queuePath)
	if err != nil {
		return err
	}

	// Filter out the removed message
	var filtered []*Message
	for _, m := range messages {
		if m.ID != msgID {
			filtered = append(filtered, m)
		}
	}

	return rewriteJSONL(queuePath, filtered)
}

// FilePath returns the path for a media file in a conversation.
func (s *Store) FilePath(onion, msgID, fileType string) string {
	dir := filepath.Join(s.ConvDir(onion), "files")
	ext := ".opus"
	if fileType == FileTypeImage {
		ext = ".webp"
	}
	return filepath.Join(dir, fmt.Sprintf("%s_%s%s", fileType, msgID, ext))
}

// WriteMediaFile writes media bytes to the conversation's files dir and returns
// the absolute path. Creates the files dir if missing; fsyncs file and dir.
func (s *Store) WriteMediaFile(onion, msgID, fileType string, data []byte) (string, error) {
	path := s.FilePath(onion, msgID, fileType)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return "", fmt.Errorf("mkdir files: %w", err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		return "", fmt.Errorf("write media: %w", err)
	}
	if f, err := os.Open(path); err == nil {
		f.Sync()
		f.Close()
	}
	if d, err := os.Open(filepath.Dir(path)); err == nil {
		d.Sync()
		d.Close()
	}
	return path, nil
}

// ReadMediaFile reads media bytes for a conversation message.
func (s *Store) ReadMediaFile(onion, msgID, fileType string) ([]byte, error) {
	return os.ReadFile(s.FilePath(onion, msgID, fileType))
}

// Helper: append a JSON-marshaled struct as a line in a file with flock.
func appendJSONL(filePath, lockPath string, v interface{}) error {
	// Ensure lock file exists
	lf, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return fmt.Errorf("open lock file: %w", err)
	}
	defer lf.Close()

	// Acquire exclusive lock
	if err := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("flock: %w", err)
	}
	defer syscall.Flock(int(lf.Fd()), syscall.LOCK_UN)

	// Open log file for append
	f, err := os.OpenFile(filePath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("open log: %w", err)
	}
	defer f.Close()

	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("marshal: %w", err)
	}

	if _, err := f.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("write: %w", err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("fsync file: %w", err)
	}
	dir, err := os.Open(filepath.Dir(filePath))
	if err != nil {
		return fmt.Errorf("open dir for sync: %w", err)
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil {
		return fmt.Errorf("fsync dir: %w", err)
	}
	return nil
}

// Read all JSONL entries from a file with deduplication.
func readJSONL(path string) ([]*Message, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	seen := make(map[string]*Message)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")

	for _, line := range lines {
		if line == "" {
			continue
		}
		m := &Message{}
		if err := json.Unmarshal([]byte(line), m); err != nil {
			continue // Skip corrupt lines
		}

		existing, ok := seen[m.ID]
		if !ok || statusPrecedence[m.Status] > statusPrecedence[existing.Status] {
			seen[m.ID] = m
		}
	}

	result := make([]*Message, 0, len(seen))
	for _, m := range seen {
		result = append(result, m)
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].TS < result[j].TS
	})

	return result, nil
}

// Rewrite a JSONL file (used after removing entries, must hold lock).
func rewriteJSONL(path string, messages []*Message) error {
	tmpPath := path + ".tmp"
	f, err := os.Create(tmpPath)
	if err != nil {
		return err
	}

	for _, m := range messages {
		data, err := json.Marshal(m)
		if err != nil {
			f.Close()
			os.Remove(tmpPath)
			return err
		}
		if _, err := f.Write(append(data, '\n')); err != nil {
			f.Close()
			os.Remove(tmpPath)
			return err
		}
	}

	f.Close()
	return os.Rename(tmpPath, path)
}

// sanitizeOnion removes protocol prefixes and trims the onion.
func sanitizeOnion(onion string) string {
	onion = strings.TrimPrefix(onion, "http://")
	onion = strings.TrimPrefix(onion, "https://")
	if !strings.HasSuffix(onion, ".onion") {
		onion += ".onion"
	}
	return onion
}
