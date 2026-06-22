package storage

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func tempStore(t *testing.T) (*Store, string) {
	t.Helper()
	dir, err := os.MkdirTemp("", "storage-test-")
	if err != nil {
		t.Fatalf("create temp dir: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	store, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	return store, dir
}

func makeMsg(id, dir, body, status string, ts int64) *Message {
	return &Message{ID: id, Dir: dir, Type: "text", Body: body, TS: ts, Status: status}
}

func TestAppendThenReadRoundTrip(t *testing.T) {
	store, _ := tempStore(t)
	onion := "testpeer"

	for i := 0; i < 5; i++ {
		msg := makeMsg(fmt.Sprintf("msg-%d", i), "out", fmt.Sprintf("body-%d", i), StatusPending, int64(1000+i))
		if err := store.AppendMessage(onion, msg); err != nil {
			t.Fatalf("AppendMessage %d: %v", i, err)
		}
	}

	msgs, err := store.ReadMessages(onion)
	if err != nil {
		t.Fatalf("ReadMessages: %v", err)
	}
	if len(msgs) != 5 {
		t.Fatalf("expected 5 messages, got %d", len(msgs))
	}
	for i, m := range msgs {
		if m.ID != fmt.Sprintf("msg-%d", i) {
			t.Errorf("message %d: ID = %q", i, m.ID)
		}
	}
}

func TestStatusPrecedenceDedup(t *testing.T) {
	store, _ := tempStore(t)
	onion := "testpeer"

	// Write same msg_id with different statuses.
	store.AppendMessage(onion, makeMsg("dup-1", "out", "body", StatusPending, 1000))
	store.AppendMessage(onion, makeMsg("dup-1", "out", "body", StatusSent, 2000))
	store.AppendMessage(onion, makeMsg("dup-1", "out", "body", StatusDelivered, 3000))

	msgs, _ := store.ReadMessages(onion)
	if len(msgs) != 1 {
		t.Fatalf("dedup failed: expected 1 message, got %d", len(msgs))
	}
	if msgs[0].Status != StatusDelivered {
		t.Errorf("expected delivered, got %s", msgs[0].Status)
	}
}

func TestFailedStatusWinsEverything(t *testing.T) {
	store, _ := tempStore(t)
	onion := "testpeer"

	store.AppendMessage(onion, makeMsg("f-1", "out", "body", StatusDelivered, 1000))
	store.AppendMessage(onion, makeMsg("f-1", "out", "body", StatusFailed, 2000))

	msgs, _ := store.ReadMessages(onion)
	if len(msgs) != 1 {
		t.Fatalf("expected 1 message, got %d", len(msgs))
	}
	if msgs[0].Status != StatusFailed {
		t.Errorf("failed should win over delivered, got %s", msgs[0].Status)
	}

	// Read should still win over failed.
	store.AppendMessage(onion, makeMsg("f-1", "out", "body", StatusRead, 3000))
	msgs, _ = store.ReadMessages(onion)
	if msgs[0].Status != StatusFailed {
		t.Errorf("failed should win over read, got %s", msgs[0].Status)
	}
}

func TestEmptyFileRead(t *testing.T) {
	store, _ := tempStore(t)
	msgs, err := store.ReadMessages("nonexistent")
	if err != nil {
		t.Fatalf("ReadMessages on nonexistent: %v", err)
	}
	if len(msgs) != 0 {
		t.Errorf("expected empty result, got %d messages", len(msgs))
	}
}

func TestCorruptedLineSkipped(t *testing.T) {
	// Write one malformed line directly to the JSONL file.
	dir := filepath.Join(t.TempDir(), "conv")
	os.MkdirAll(dir, 0700)
	logPath := filepath.Join(dir, "testpeer.onion", "messages.jsonl")
	os.MkdirAll(filepath.Dir(logPath), 0700)

	valid := `{"id":"m1","dir":"out","type":"text","body":"hello","ts":1000,"status":"pending"}`
	corrupt := `{this is not json`
	valid2 := `{"id":"m2","dir":"out","type":"text","body":"world","ts":2000,"status":"pending"}`

	data := valid + "\n" + corrupt + "\n" + valid2 + "\n"
	os.WriteFile(logPath, []byte(data), 0600)

	// Read via readJSONL directly.
	msgs, err := readJSONL(logPath)
	if err != nil {
		t.Fatalf("readJSONL: %v", err)
	}
	if len(msgs) != 2 {
		t.Errorf("expected 2 valid messages (corrupt line skipped), got %d", len(msgs))
		for _, m := range msgs {
			t.Logf("  id=%s body=%s", m.ID, m.Body)
		}
	}
}

func TestSortByTS(t *testing.T) {
	store, _ := tempStore(t)
	onion := "testpeer"

	// Insert in non-ascending order.
	store.AppendMessage(onion, makeMsg("a", "out", "third", StatusPending, 3000))
	store.AppendMessage(onion, makeMsg("b", "out", "first", StatusPending, 1000))
	store.AppendMessage(onion, makeMsg("c", "out", "second", StatusPending, 2000))

	msgs, _ := store.ReadMessages(onion)
	if len(msgs) != 3 {
		t.Fatalf("expected 3 messages, got %d", len(msgs))
	}
	for i := 1; i < len(msgs); i++ {
		if msgs[i].TS < msgs[i-1].TS {
			t.Errorf("messages not sorted by TS: %d < %d at index %d", msgs[i].TS, msgs[i-1].TS, i)
		}
	}
}

func TestGenerateMsgID(t *testing.T) {
	id1 := GenerateMsgID("onion1")
	id2 := GenerateMsgID("onion1")
	id3 := GenerateMsgID("onion2")

	if len(id1) != 16 {
		t.Errorf("msg ID length: got %d, want 16", len(id1))
	}
	if id1 == id2 {
		t.Errorf("two IDs from same onion should differ (different timestamps/random)")
	}
	if id1 == id3 {
		t.Errorf("IDs from different onions should differ")
	}
	// All hex chars.
	for _, c := range id1 {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			t.Errorf("non-hex char in msg ID: %c", c)
		}
	}
}

func TestListConvs(t *testing.T) {
	store, _ := tempStore(t)
	store.InitConv("peer1", nil)
	store.InitConv("peer2", nil)
	store.InitConv("peer3", nil)

	convs, err := store.ListConvs()
	if err != nil {
		t.Fatalf("ListConvs: %v", err)
	}
	if len(convs) != 3 {
		t.Errorf("expected 3 convs, got %d: %v", len(convs), convs)
	}
}

func TestReadQueue(t *testing.T) {
	store, _ := tempStore(t)
	onion := "testpeer"
	store.InitConv(onion, nil)

	for i := 0; i < 3; i++ {
		msg := makeMsg(fmt.Sprintf("q-%d", i), "out", fmt.Sprintf("queued-%d", i), StatusPending, int64(1000+i))
		store.AppendQueue(onion, msg)
	}

	queue, err := store.ReadQueue(onion)
	if err != nil {
		t.Fatalf("ReadQueue: %v", err)
	}
	if len(queue) != 3 {
		t.Errorf("expected 3 queued messages, got %d", len(queue))
	}
}

func TestRemoveFromQueue(t *testing.T) {
	store, _ := tempStore(t)
	onion := "testpeer"
	store.InitConv(onion, nil)

	store.AppendQueue(onion, makeMsg("remove-me", "out", "body", StatusPending, 1000))
	store.AppendQueue(onion, makeMsg("keep-me", "out", "body", StatusPending, 2000))

	if err := store.RemoveFromQueue(onion, "remove-me"); err != nil {
		t.Fatalf("RemoveFromQueue: %v", err)
	}

	queue, _ := store.ReadQueue(onion)
	if len(queue) != 1 {
		t.Fatalf("expected 1 remaining, got %d", len(queue))
	}
	if queue[0].ID != "keep-me" {
		t.Errorf("wrong message kept: %s", queue[0].ID)
	}

	// Idempotent — removing again is a no-op.
	if err := store.RemoveFromQueue(onion, "remove-me"); err != nil {
		t.Fatalf("second RemoveFromQueue should be no-op, got: %v", err)
	}
}

func TestSecretEncryptDecrypt(t *testing.T) {
	store, _ := tempStore(t)
	onion := "testpeer"

	if err := store.InitConv(onion, nil); err != nil {
		t.Fatalf("InitConv: %v", err)
	}

	if err := store.SetSecret(onion, "my-secret-key-123"); err != nil {
		t.Fatalf("SetSecret: %v", err)
	}

	secret, err := store.SecretFor(onion)
	if err != nil {
		t.Fatalf("SecretFor: %v", err)
	}
	if secret != "my-secret-key-123" {
		t.Errorf("secret mismatch: got %q, want my-secret-key-123", secret)
	}
}

func TestSecretNotFound(t *testing.T) {
	store, _ := tempStore(t)
	_, err := store.SecretFor("nonexistent")
	if err == nil {
		t.Fatal("expected error for missing secret")
	}
}

func TestFileJSONIntegrity(t *testing.T) {
	store, _ := tempStore(t)

	msg := makeMsg("json-test", "in", "hello\nworld\t\"quoted\"", StatusDelivered, time.Now().UnixMilli())
	store.AppendMessage("peer", msg)

	// Read back raw file.
	logPath := filepath.Join(store.ConvDir("peer"), "messages.jsonl")
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read file: %v", err)
	}

	// Parse the JSON line.
	var parsed Message
	if err := json.Unmarshal(data[:len(data)-1], &parsed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if parsed.Body != msg.Body {
		t.Errorf("body mismatch after JSON round-trip: got %q", parsed.Body)
	}
}

func TestConcurrentAppends(t *testing.T) {
	store, _ := tempStore(t)
	onion := "concurrent"
	store.InitConv(onion, nil)

	var wg sync.WaitGroup
	n := 50

	for g := 0; g < 2; g++ {
		wg.Add(1)
		go func(gid int) {
			defer wg.Done()
			for i := 0; i < n; i++ {
				msg := makeMsg(fmt.Sprintf("c-%d-%d", gid, i), "out", fmt.Sprintf("body-%d-%d", gid, i), StatusPending, int64(1000+i))
				store.AppendMessage(onion, msg)
			}
		}(g)
	}
	wg.Wait()

	msgs, err := store.ReadMessages(onion)
	if err != nil {
		t.Fatalf("ReadMessages after concurrent appends: %v", err)
	}
	if len(msgs) != n*2 {
		t.Errorf("expected %d messages, got %d", n*2, len(msgs))
	}

	// Verify each is valid JSON in the raw file.
	logPath := filepath.Join(store.ConvDir(onion), "messages.jsonl")
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read file: %v", err)
	}
	lines := 0
	for _, line := range splitLines(string(data)) {
		if line == "" {
			continue
		}
		var m Message
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Errorf("invalid JSON line: %q (%v)", line, err)
		}
		lines++
	}
	if lines != n*2 {
		t.Errorf("expected %d valid JSON lines, got %d", n*2, lines)
	}
}

func splitLines(s string) []string {
	var result []string
	current := ""
	for _, c := range s {
		if c == '\n' {
			result = append(result, current)
			current = ""
		} else {
			current += string(c)
		}
	}
	if current != "" {
		result = append(result, current)
	}
	return result
}

func TestWriteReadMediaFile(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	onion := "peer.onion"
	if err := s.InitConv(onion, &ConversationMeta{}); err != nil {
		t.Fatalf("init conv: %v", err)
	}
	data := []byte{0x52, 0x49, 0x46, 0x46, 0x00, 0x01, 0x02} // fake webp bytes
	path, err := s.WriteMediaFile(onion, "abc123", FileTypeImage, data)
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	if path != s.FilePath(onion, "abc123", FileTypeImage) {
		t.Fatalf("path mismatch: %s", path)
	}
	got, err := s.ReadMediaFile(onion, "abc123", FileTypeImage)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !bytes.Equal(got, data) {
		t.Fatalf("round-trip mismatch: %v != %v", got, data)
	}
}

func TestNicknameUnreadClearSummary(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil { t.Fatal(err) }
	onion := "abc.onion"
	s.InitConv(onion, &ConversationMeta{CreatedAt: 1})

	// nickname
	if err := s.SetDisplayName(onion, "alice"); err != nil { t.Fatal(err) }
	m, _ := s.ReadMeta(onion)
	if m.DisplayName != "alice" { t.Fatalf("nickname = %q", m.DisplayName) }

	// two incoming, one outgoing
	s.AppendMessage(onion, &Message{ID: "i1", Dir: "in", Type: "text", Body: "hi", TS: 10, Status: StatusDelivered})
	s.AppendMessage(onion, &Message{ID: "o1", Dir: "out", Type: "text", Body: "yo", TS: 11, Status: StatusSent})
	s.AppendMessage(onion, &Message{ID: "i2", Dir: "in", Type: "text", Body: "there", TS: 12, Status: StatusDelivered})

	if n, _ := s.IncomingCount(onion); n != 2 { t.Fatalf("incoming = %d", n) }
	if u, _ := s.Unread(onion); u != 2 { t.Fatalf("unread = %d, want 2", u) }
	if err := s.SetLastRead(onion); err != nil { t.Fatal(err) }
	if u, _ := s.Unread(onion); u != 0 { t.Fatalf("unread after read = %d, want 0", u) }

	last, _ := s.LastMessage(onion)
	if last == nil || last.ID != "i2" { t.Fatalf("last = %+v", last) }

	sums, _ := s.ListConversationSummaries()
	if len(sums) != 1 { t.Fatalf("summaries = %d", len(sums)) }
	if sums[0].Nickname != "alice" || sums[0].LastBody != "there" || sums[0].LastDir != "in" {
		t.Fatalf("summary = %+v", sums[0])
	}

	if err := s.ClearMessages(onion); err != nil { t.Fatal(err) }
	if msgs, _ := s.ReadMessages(onion); len(msgs) != 0 { t.Fatalf("after clear = %d", len(msgs)) }

	// After clear, LastReadCount must reset so new incoming counts as unread.
	s.AppendMessage(onion, &Message{ID: "i3", Dir: "in", Type: "text", Body: "new", TS: 20, Status: StatusDelivered})
	if u, _ := s.Unread(onion); u != 1 {
		t.Fatalf("unread after clear+new incoming = %d, want 1", u)
	}
}
