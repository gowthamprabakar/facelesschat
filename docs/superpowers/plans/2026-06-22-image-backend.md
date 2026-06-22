# Image Backend (Phase 5) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Real 1:1 image send/receive over Tor — downscale to a single encrypted `IMAGE` frame, reusing the existing message/queue/crypto path, with inline thumbnails + a full-screen viewer.

**Architecture:** Image encode/downscale is Kotlin-side (Android `Bitmap` → WebP). The Go core stores the WebP, sends it as one AES-encrypted `IMAGE:<msgID>:<b64>` frame (live or via the retry worker for offline peers), receives + stores + ACKs it, and exposes `SendImage`/`ImagePath` to gomobile. The UI sends from `ImageAttach`, shows inline Coil thumbnails in `Chat`, and opens `ImageViewer` full-screen.

**Tech Stack:** Go 1.26 core (`storage`, `mobile`, `transport`, `queue`, `crypto`, `protocol`), gomobile AAR; Kotlin/Compose + Coil (already a dep); JUnit for Go-side... (Go uses `go test`).

## Global Constraints

- **No server/host; Tor only; reuse the existing 1:1 transport/crypto/storage/queue.** No new delivery mechanism.
- **Pure-Go aar:** no Go image libraries; encoding is Kotlin-side (Android `Bitmap`).
- **1:1 only** this phase (no group images).
- **Downscale + single frame:** max longest side **1280 px**, **WebP quality 80**, hard cap **2 MiB** encoded. Oversized → rejected.
- **Wire frame:** `IMAGE:<msgID>:<base64( AES-256-CBC( webp, 1:1_secret ) )>` (reuse `protocol.TypeImage` and `crypto.Encrypt`/`Decrypt`).
- **Encryption:** image bytes encrypted with the recipient's 1:1 shared secret (same as text).
- **At-rest:** image files stored plain in app-private storage (consistent with message bodies).
- **msgID** is assigned by the sender (like SYNC), receiver dedups by it and ACKs by it.

Go commands run from `core/`. Android build from `android/`. Go paths below are under `core/`; Kotlin under `android/app/src/main/java/com/terminalphone/chat/`.

---

### Task I1: Storage media-file helpers + mobile `SendImage`/`ImagePath`

**Files:**
- Modify: `core/storage/storage.go` (add `WriteMediaFile`, `ReadMediaFile`)
- Modify: `core/mobile/mobile.go` (add `SendImage`, `ImagePath`, `maxImageBytes`)
- Test: `core/storage/storage_test.go` (add a media-file round-trip test)

**Interfaces:**
- Consumes: `Store.FilePath(onion, msgID, fileType)`, `Store.ConvDir`, `crypto`, `storage.GenerateMsgID`, `storage.FileTypeImage`, `Store.SecretFor`, `Store.InitConv`, `Store.AppendMessage`, `Store.AppendQueue`, `dialer.Dial`, `tor.DialAddr`, `queue.SyncQueue`, globals `store`/`svc`/`dialer`/`svcCtx`.
- Produces:
  - `func (s *Store) WriteMediaFile(onion, msgID, fileType string, data []byte) (string, error)` — writes `data` to `FilePath(...)` (0600, fsync file+dir), returns the absolute path.
  - `func (s *Store) ReadMediaFile(onion, msgID, fileType string) ([]byte, error)`
  - `func SendImage(onion string, webp []byte) error`
  - `func ImagePath(onion, msgID string) string`

- [ ] **Step 1: Write the failing storage test**

Add to `core/storage/storage_test.go`:

```go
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
```

Ensure the test file imports `bytes` (add if missing).

- [ ] **Step 2: Run test to verify it fails**

Run: `cd core && go test ./storage/ -run TestWriteReadMediaFile -v`
Expected: FAIL — `s.WriteMediaFile undefined` / `s.ReadMediaFile undefined`.

- [ ] **Step 3: Implement the storage helpers**

In `core/storage/storage.go`, after `FilePath` (line ~473), add:

```go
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
```

(`os`, `filepath`, `fmt` are already imported in storage.go.)

- [ ] **Step 4: Run test to verify it passes**

Run: `cd core && go test ./storage/ -run TestWriteReadMediaFile -v`
Expected: PASS.

- [ ] **Step 5: Add the mobile API**

In `core/mobile/mobile.go`, after `Send(...)` (around line 217), add:

```go
// maxImageBytes is the encoded-image size cap (spec: 2 MiB WebP).
const maxImageBytes = 2 << 20

// SendImage stores an already-encoded WebP image and queues it for 1:1 delivery
// as an encrypted IMAGE frame. Returns only local/validation errors.
func SendImage(onion string, webp []byte) error {
	if store == nil || svc == nil {
		return fmt.Errorf("not started")
	}
	if len(webp) == 0 {
		return fmt.Errorf("empty image")
	}
	if len(webp) > maxImageBytes {
		return fmt.Errorf("image too large (%d > %d bytes)", len(webp), maxImageBytes)
	}
	secret, err := store.SecretFor(onion)
	if err != nil {
		return fmt.Errorf("no shared secret for %s — add the contact first", onion)
	}
	msgID := storage.GenerateMsgID(svc.OnionID())
	path, err := store.WriteMediaFile(onion, msgID, storage.FileTypeImage, webp)
	if err != nil {
		return fmt.Errorf("store image: %w", err)
	}
	msg := &storage.Message{
		ID: msgID, Dir: "out", Type: "image", File: path,
		TS: time.Now().UnixMilli(), Status: storage.StatusPending,
	}
	store.InitConv(onion, nil)
	store.AppendMessage(onion, msg)
	store.AppendQueue(onion, msg)

	// Best-effort immediate delivery; the retry worker covers offline peers.
	go func() {
		session, derr := dialer.Dial(svcCtx, tor.DialAddr(onion), secret)
		if derr != nil {
			return
		}
		defer session.Close()
		queue.SyncQueue(session, store, onion)
	}()
	return nil
}

// ImagePath returns the absolute path to a stored image for a message, or "" if
// it does not exist (so the UI can show a placeholder). Used by Coil.
func ImagePath(onion, msgID string) string {
	if store == nil {
		return ""
	}
	p := store.FilePath(onion, msgID, storage.FileTypeImage)
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
}
```

(`os`, `fmt`, `time`, `storage`, `tor`, `queue`, `dialer`, `svcCtx`, `svc` are all already present in mobile.go.)

- [ ] **Step 6: Build the core (mobile funcs have no unit test — verified by I6 e2e)**

Run: `cd core && go build ./... && go test ./storage/`
Expected: build OK; storage tests PASS.

- [ ] **Step 7: Commit**

```bash
git add core/storage/storage.go core/storage/storage_test.go core/mobile/mobile.go
git commit -m "image: storage media-file helpers + mobile SendImage/ImagePath"
```

---

### Task I2: Receive `IMAGE` frames (`handler.go`)

**Files:**
- Modify: `core/transport/handler.go` (add `IMAGE` case + size consts)
- Test: `core/transport/handler_test.go` (add an image receive test)

**Interfaces:**
- Consumes: `protocol.TypeImage`, `decode(b64, secret)`, `isDup`, `Store.WriteMediaFile` (I1), `Store.AppendMessage`, `session.SendAck`, `notify`, `storage.FileTypeImage`.
- Produces: `const MaxImageBytes = 2 << 20`, `const MaxImageB64 = 3_000_000`; a `case protocol.TypeImage:` in `HandleMessages`.

- [ ] **Step 1: Write the failing test**

Add to `core/transport/handler_test.go` (it already has helpers to set up a loopback session pair + a temp store; model this on the existing `TestHandleMessagesSyncDedupAndReject` — reuse its setup pattern for `srv`/`cli` sessions, `store`, `secret`, and `peerOnion`). Use the same secret the harness uses:

```go
func TestHandleMessagesImage(t *testing.T) {
	srv, cli, store, secret, peerOnion := newLoopbackHandler(t) // same helper the SYNC test uses
	go HandleMessages(srv, store, secret, time.Minute, nil)

	// Build IMAGE:<id>:<b64( enc(webp) )>
	webp := []byte("FAKEWEBPDATA")
	enc, err := crypto.Encrypt(webp, secret)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	b64 := base64.StdEncoding.EncodeToString(enc)
	if err := cli.WriteMessage(protocol.NewMessage(protocol.TypeImage, "img1:"+b64)); err != nil {
		t.Fatalf("send: %v", err)
	}

	// Expect an ACK for img1.
	cli.SetReadDeadline(time.Now().Add(5 * time.Second))
	ack, err := cli.Recv()
	if err != nil || ack == nil || ack.Type != protocol.TypeACK || ack.Payload != "img1" {
		t.Fatalf("want ACK img1, got %+v err %v", ack, err)
	}

	// File stored + message recorded.
	got, err := store.ReadMediaFile(peerOnion, "img1", storage.FileTypeImage)
	if err != nil || string(got) != "FAKEWEBPDATA" {
		t.Fatalf("stored image mismatch: %q err %v", got, err)
	}
	msgs, _ := store.ReadMessages(peerOnion)
	found := false
	for _, m := range msgs {
		if m.ID == "img1" && m.Type == "image" && m.Dir == "in" {
			found = true
		}
	}
	if !found {
		t.Fatalf("image message not stored: %+v", msgs)
	}
}
```

If the SYNC test does its loopback setup inline rather than via a shared helper, extract that setup into a small `newLoopbackHandler(t)` helper returning `(srv, cli *Session, store *storage.Store, secret, peerOnion string)` and have both tests use it. Add imports `encoding/base64`, `github.com/terminalphone-chat/core/crypto`, `github.com/terminalphone-chat/core/storage` if missing.

- [ ] **Step 2: Run test to verify it fails**

Run: `cd core && go test ./transport/ -run TestHandleMessagesImage -v`
Expected: FAIL — no `IMAGE` case, so no ACK (timeout) / no file stored.

- [ ] **Step 3: Implement the IMAGE case**

In `core/transport/handler.go`, add the size consts after `MaxTextB64` (line ~23):

```go
// MaxImageBytes is the raw image size cap (spec: 2 MiB). MaxImageB64 bounds the
// base64-encoded IMAGE payload (base64 ~1.34x + OpenSSL salt header).
const MaxImageBytes = 2 << 20
const MaxImageB64 = 3_000_000
```

Add a case inside the `switch msg.Type` (e.g. after the `TypeSync` case, before `TypeACK`):

```go
		case protocol.TypeImage:
			// IMAGE:<msgID>:<b64> — sender-assigned id, deduped by id.
			f := msg.Fields
			if len(f) < 2 {
				continue
			}
			imgID := f[0]
			if len(f[1]) > MaxImageB64 {
				session.WriteMessage(protocol.NewMessage(protocol.TypeReject,
					fmt.Sprintf("%s:%s", imgID, "size_exceeded")))
				continue
			}
			if isDup(store, peerOnion, imgID) {
				session.SendAck(imgID)
				continue
			}
			plain, ok := decode(f[1], secret)
			if !ok {
				continue
			}
			path, werr := store.WriteMediaFile(peerOnion, imgID, storage.FileTypeImage, plain)
			if werr != nil {
				continue
			}
			stored := &storage.Message{
				ID: imgID, Dir: "in", Type: "image", File: path,
				TS: time.Now().UnixMilli(), Status: storage.StatusDelivered,
			}
			store.AppendMessage(peerOnion, stored)
			session.SendAck(imgID)
			notify(onRecv, stored)
```

(`storage` is already imported in handler.go.)

- [ ] **Step 4: Run test to verify it passes**

Run: `cd core && go test ./transport/ -run TestHandleMessagesImage -v`
Expected: PASS.

- [ ] **Step 5: Run the transport suite (no regressions)**

Run: `cd core && go test ./transport/`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add core/transport/handler.go core/transport/handler_test.go
git commit -m "image: receive IMAGE frames (decrypt, store, dedup, ACK, size cap)"
```

---

### Task I3: Send queued images as `IMAGE` frames (`SyncQueue`)

**Files:**
- Modify: `core/queue/worker.go` (flesh out the `image` branch in `SyncQueue`)
- Test: `core/queue/worker_test.go` (add an image-send test; create the file if absent)

**Interfaces:**
- Consumes: `Store.ReadMediaFile` (I1), `crypto.Encrypt`, `protocol.TypeImage`, `storage.FileTypeImage`, the existing ACK/REJECT wait in `SyncQueue`.
- Produces: `SyncQueue` sends an `IMAGE:<id>:<b64>` frame for `type:"image"` queue entries (replacing the current `continue` placeholder).

- [ ] **Step 1: Refactor `SyncQueue` to build a frame per type**

In `core/queue/worker.go`, replace the per-message encode block (the `var b64Payload string` switch through the `syncMsg := ...` construction, lines ~101–122) with a per-type frame build:

```go
		// Build the wire frame for this queued message by type.
		var frame *protocol.Message
		switch msg.Type {
		case "text":
			enc, err := crypto.Encrypt([]byte(msg.Body), secret)
			if err != nil {
				log.Printf("SYNC encrypt error for %s: %v", msg.ID, err)
				continue
			}
			b64 := base64.StdEncoding.EncodeToString(enc)
			frame = protocol.NewMessage(protocol.TypeSync,
				fmt.Sprintf("%s:%s:%d:%s", msg.ID, msg.Type, msg.TS, b64))
		case "image":
			data, err := store.ReadMediaFile(peerOnion, msg.ID, storage.FileTypeImage)
			if err != nil {
				log.Printf("image read error for %s: %v", msg.ID, err)
				continue
			}
			enc, err := crypto.Encrypt(data, secret)
			if err != nil {
				log.Printf("image encrypt error for %s: %v", msg.ID, err)
				continue
			}
			b64 := base64.StdEncoding.EncodeToString(enc)
			frame = protocol.NewMessage(protocol.TypeImage,
				fmt.Sprintf("%s:%s", msg.ID, b64))
		default:
			continue
		}

		if err := session.WriteMessage(frame); err != nil {
			log.Printf("send error for %s: %v", msg.ID, err)
			result.Failed++
			continue
		}
```

Leave the existing ACK/REJECT wait block (from `session.SetReadDeadline(...)` down to the end of the loop) unchanged — it keys on `msg.ID` and works for both frame types. Ensure `storage` is imported in worker.go (it already is).

- [ ] **Step 2: Write the test**

Create `core/queue/worker_test.go` (or add to it if present). Model the loopback session setup on `transport/handler_test.go`. The test queues an image, runs `SyncQueue` with a server that ACKs:

```go
package queue

import (
	"encoding/base64"
	"testing"
	"time"

	"github.com/terminalphone-chat/core/crypto"
	"github.com/terminalphone-chat/core/protocol"
	"github.com/terminalphone-chat/core/storage"
	"github.com/terminalphone-chat/core/transport"
)

func TestSyncQueueSendsImage(t *testing.T) {
	cli, srv := transport.NewLoopbackPair(t, "secrethex") // pair helper (see note)
	dir := t.TempDir()
	store, _ := storage.NewStore(dir)
	peer := "peer.onion"
	store.InitConv(peer, &storage.ConversationMeta{})
	store.SetSecret(peer, "secrethex")

	// Queue an image message + write its file.
	webp := []byte("IMGDATA")
	store.WriteMediaFile(peer, "i1", storage.FileTypeImage, webp)
	store.AppendQueue(peer, &storage.Message{ID: "i1", Dir: "out", Type: "image", TS: 123, Status: storage.StatusPending})

	// Server side: read one frame, assert it's IMAGE i1 decrypting to webp, ACK it.
	done := make(chan struct{})
	go func() {
		defer close(done)
		srv.SetReadDeadline(time.Now().Add(5 * time.Second))
		m, err := srv.Recv()
		if err != nil || m == nil || m.Type != protocol.TypeImage || m.Fields[0] != "i1" {
			t.Errorf("want IMAGE i1, got %+v err %v", m, err)
			return
		}
		enc, _ := base64.StdEncoding.DecodeString(m.Fields[1])
		plain, derr := crypto.Decrypt(enc, "secrethex")
		if derr != nil || string(plain) != "IMGDATA" {
			t.Errorf("decrypt mismatch: %q err %v", plain, derr)
		}
		srv.SendAck("i1")
	}()

	res, err := SyncQueue(cli, store, peer)
	if err != nil {
		t.Fatalf("syncqueue: %v", err)
	}
	<-done
	if res.Delivered != 1 {
		t.Fatalf("want 1 delivered, got %+v", res)
	}
	if q, _ := store.ReadQueue(peer); len(q) != 0 {
		t.Fatalf("queue not drained: %+v", q)
	}
}
```

Note on `transport.NewLoopbackPair`: if `transport` has no exported helper to build a connected `*Session` pair with a shared secret, add one to `transport` (a small exported test helper using `net.Pipe()` + the handshake, mirroring whatever `handler_test.go` does internally), or build the pair inline in this test using `net.Pipe()` and `transport`'s session constructor. Use the same secret on both ends. `SyncQueue` uses `session.Secret`, so the client session must be constructed with `Secret: "secrethex"`.

- [ ] **Step 3: Run the test to verify it fails, then passes**

Run: `cd core && go test ./queue/ -run TestSyncQueueSendsImage -v`
Expected: initially FAIL (before Step 1 refactor / helper), then PASS after the refactor + helper are in.

- [ ] **Step 4: Run the queue + transport suites**

Run: `cd core && go test ./queue/ ./transport/`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add core/queue/worker.go core/queue/worker_test.go core/transport/
git commit -m "image: SyncQueue sends queued images as IMAGE frames"
```

---

### Task I4: Rebind aar + Kotlin encode + `ImageAttach` send

**Files:**
- Rebind: `android/app/libs/tpcore.aar` (gomobile bind — exposes `Mobile.sendImage`, `Mobile.imagePath`)
- Create: `android/app/src/main/java/com/terminalphone/chat/ui/ImageCodec.kt` (`encodeWebp`)
- Modify: `android/app/src/main/java/com/terminalphone/chat/ui/ImageAttach.kt` (wire send)
- Modify: `android/app/src/main/java/com/terminalphone/chat/ui/Model.kt` (add `Repo.sendImage`, `Repo.imagePath`)

**Interfaces:**
- Consumes: `Mobile.sendImage(onion, ByteArray)`, `Mobile.imagePath(onion, msgID)` (gomobile lowercases the Go `SendImage`/`ImagePath`); `ScreenHeader`, `Space`, `TermButton`, `TermText`, `Term`; Coil `rememberAsyncImagePainter`.
- Produces: `fun encodeWebp(context: Context, uri: Uri): ByteArray` (throws on failure); `suspend fun Repo.sendImage(onion, ByteArray): String?` (returns error message or null); `suspend fun Repo.imagePath(onion, msgID): String`.

- [ ] **Step 1: Rebind the aar**

Run (from repo root; same toolchain used previously — NDK 25, androidapi 24):

```bash
cd core && PATH="$PATH:$HOME/go/bin" ANDROID_NDK_HOME="$HOME/Library/Android/sdk/ndk/25.2.9519653" \
  gomobile bind -target=android -androidapi 24 -o ../android/app/libs/tpcore.aar github.com/terminalphone-chat/core/mobile
```
Expected: `tpcore.aar` rebuilt, no error. Confirm `Mobile.sendImage` / `Mobile.imagePath` exist (they will after I1).

- [ ] **Step 2: Add the WebP encoder**

Create `android/app/src/main/java/com/terminalphone/chat/ui/ImageCodec.kt`:

```kotlin
package com.terminalphone.chat.ui

import android.content.Context
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.net.Uri
import java.io.ByteArrayOutputStream
import kotlin.math.max
import kotlin.math.roundToInt

/** Decode a gallery URI, downscale to <=1280px longest side, encode WebP q80. */
fun encodeWebp(context: Context, uri: Uri): ByteArray {
    val resolver = context.contentResolver
    // First pass: bounds only, to compute a sampling factor.
    val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
    resolver.openInputStream(uri)?.use { BitmapFactory.decodeStream(it, null, bounds) }
        ?: throw IllegalStateException("cannot open image")
    val maxDim = 1280
    var sample = 1
    val longest = max(bounds.outWidth, bounds.outHeight)
    while (longest / sample > maxDim * 2) sample *= 2
    val opts = BitmapFactory.Options().apply { inSampleSize = sample }
    val decoded = resolver.openInputStream(uri)?.use { BitmapFactory.decodeStream(it, null, opts) }
        ?: throw IllegalStateException("cannot decode image")
    // Scale precisely to <=maxDim longest side.
    val w = decoded.width
    val h = decoded.height
    val scale = if (max(w, h) > maxDim) maxDim.toFloat() / max(w, h) else 1f
    val scaled = if (scale < 1f)
        Bitmap.createScaledBitmap(decoded, (w * scale).roundToInt(), (h * scale).roundToInt(), true)
    else decoded
    val out = ByteArrayOutputStream()
    @Suppress("DEPRECATION")
    scaled.compress(Bitmap.CompressFormat.WEBP, 80, out)
    return out.toByteArray()
}
```

(Note: `CompressFormat.WEBP` is deprecated on API 30+ in favor of `WEBP_LOSSY`, but `WEBP` works across minSdk 24+; the `@Suppress` keeps it warning-free. If the implementer prefers, use `if (Build.VERSION.SDK_INT >= 30) WEBP_LOSSY else WEBP`.)

- [ ] **Step 3: Add Repo methods**

In `ui/Model.kt`, inside `object Repo`, add:

```kotlin
    suspend fun sendImage(onion: String, webp: ByteArray): String? = withContext(Dispatchers.IO) {
        runCatching { Mobile.sendImage(onion, webp) }.exceptionOrNull()?.message
    }

    suspend fun imagePath(onion: String, msgID: String): String = withContext(Dispatchers.IO) {
        runCatching { Mobile.imagePath(onion, msgID) }.getOrDefault("")
    }
```

(`Dispatchers`/`withContext` are imported in Model.kt from the threading task.)

- [ ] **Step 4: Wire `ImageAttach` send**

Replace `ui/ImageAttach.kt` with:

```kotlin
package com.terminalphone.chat.ui

import android.net.Uri
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import coil.compose.rememberAsyncImagePainter
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

@Composable
fun ImageAttachScreen(nav: Navigator, onion: String) {
    var picked by remember { mutableStateOf<Uri?>(null) }
    var busy by remember { mutableStateOf(false) }
    var err by remember { mutableStateOf("") }
    val ctx = LocalContext.current
    val scope = rememberCoroutineScope()
    val picker = rememberLauncherForActivityResult(ActivityResultContracts.GetContent()) { picked = it }

    TermScaffold {
        ScreenHeader(nav, "send image")
        TermButton("pick from gallery", { picker.launch("image/*") })
        Spacer(Modifier.height(Space.md))
        picked?.let {
            Image(rememberAsyncImagePainter(it), contentDescription = "preview", modifier = Modifier.size(220.dp))
        }
        Spacer(Modifier.height(Space.md))
        Row {
            TermButton("cancel", { nav.back() })
            Spacer(Modifier.width(Space.sm))
            TermButton(if (busy) "sending…" else "send", {
                val uri = picked
                if (uri != null && !busy) {
                    busy = true; err = ""
                    scope.launch {
                        val e = try {
                            val bytes = withContext(Dispatchers.IO) { encodeWebp(ctx, uri) }
                            Repo.sendImage(onion, bytes)
                        } catch (t: Throwable) { t.message ?: "encode failed" }
                        busy = false
                        if (e != null) err = e else nav.back()
                    }
                }
            })
        }
        if (err.isNotEmpty()) { Spacer(Modifier.height(Space.sm)); TermText(err, color = Term.red) }
    }
}
```

- [ ] **Step 5: Build the APK**

Run: `cd android && ./gradlew assembleDebug`
Expected: BUILD SUCCESSFUL.

- [ ] **Step 6: Commit**

```bash
git add android/app/libs/tpcore.aar android/app/libs/tpcore-sources.jar core android/app/src/main/java/com/terminalphone/chat/ui/ImageCodec.kt android/app/src/main/java/com/terminalphone/chat/ui/ImageAttach.kt android/app/src/main/java/com/terminalphone/chat/ui/Model.kt
git commit -m "image: rebind aar; Kotlin WebP encode + ImageAttach send"
```

Note: if `tpcore.aar` is git-ignored, it won't be added — that's fine (it's a build artifact regenerated by `gomobile bind`); commit the rest.

---

### Task I5: Inline thumbnails in `Chat` + full-screen `ImageViewer`

**Files:**
- Modify: `android/app/src/main/java/com/terminalphone/chat/ui/Nav.kt` (`ImageViewer` gains `onion`)
- Modify: `android/app/src/main/java/com/terminalphone/chat/ui/Chat.kt` (inline image thumbnail)
- Modify: `android/app/src/main/java/com/terminalphone/chat/ui/ImageViewer.kt` (full view)
- Modify: `android/app/src/main/java/com/terminalphone/chat/MainActivity.kt` (route `ImageViewer(onion, msgId)` — update the `when` arm if it pattern-matches the screen)

**Interfaces:**
- Consumes: `Repo.imagePath(onion, msgID)` (I4), Coil `rememberAsyncImagePainter`, `ScreenHeader`, `EmptyState`, `Term`, `Space`. The `Msg` model has `id`/`type`.
- Produces: `Screen.ImageViewer(val onion: String, val msgId: String)`.

- [ ] **Step 1: Update Nav**

In `ui/Nav.kt`, change:

```kotlin
    data class ImageViewer(val msgId: String) : Screen()
```
to:
```kotlin
    data class ImageViewer(val onion: String, val msgId: String) : Screen()
```

- [ ] **Step 2: Route it in MainActivity**

In `MainActivity.kt`, find the `when (screen)` / `is Screen.ImageViewer ->` arm that calls `ImageViewerScreen(...)` and update it to pass both args, e.g.:

```kotlin
            is Screen.ImageViewer -> ImageViewerScreen(nav, screen.onion, screen.msgId)
```
(Read the file to match its exact dispatch style.)

- [ ] **Step 3: Inline thumbnail in Chat**

In `ui/Chat.kt`, the message render `when (m.type)` currently has:
```kotlin
                        "image" -> TermText("[image]", color = Term.dim, modifier = Modifier.padding(start = Space.md, top = Space.xs))
```
Replace that `"image" ->` branch with a Coil thumbnail loaded from the resolved path (resolve once per message via a keyed `produceState`), tapping into the viewer:

```kotlin
                        "image" -> {
                            val path by produceState("", m.id) { value = Repo.imagePath(onion, m.id) }
                            if (path.isNotEmpty()) {
                                coil.compose.AsyncImage(
                                    model = path,
                                    contentDescription = "image",
                                    modifier = Modifier
                                        .padding(start = Space.md, top = Space.xs)
                                        .size(160.dp)
                                        .clickable { nav.go(Screen.ImageViewer(onion, m.id)) },
                                )
                            } else {
                                TermText("[image unavailable]", color = Term.dim,
                                    modifier = Modifier.padding(start = Space.md, top = Space.xs))
                            }
                        }
```

Add imports to Chat.kt: `androidx.compose.runtime.produceState`, `androidx.compose.ui.unit.dp` (re-add if it was removed), and `coil.compose.AsyncImage` (or import it at top). Keep the existing `clickable` import.

- [ ] **Step 4: Full-screen viewer**

Replace `ui/ImageViewer.kt` with:

```kotlin
package com.terminalphone.chat.ui

import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import coil.compose.AsyncImage

@Composable
fun ImageViewerScreen(nav: Navigator, onion: String, msgId: String) {
    val path by produceState("", onion, msgId) { value = Repo.imagePath(onion, msgId) }
    TermScaffold {
        ScreenHeader(nav, "image")
        if (path.isNotEmpty()) {
            AsyncImage(model = path, contentDescription = "image", modifier = Modifier.fillMaxWidth())
        } else {
            EmptyState("image unavailable")
        }
    }
}
```

- [ ] **Step 5: Build**

Run: `cd android && ./gradlew assembleDebug`
Expected: BUILD SUCCESSFUL.

- [ ] **Step 6: Commit**

```bash
git add android/app/src/main/java/com/terminalphone/chat/ui/Nav.kt android/app/src/main/java/com/terminalphone/chat/ui/Chat.kt android/app/src/main/java/com/terminalphone/chat/ui/ImageViewer.kt android/app/src/main/java/com/terminalphone/chat/MainActivity.kt
git commit -m "image: inline thumbnails in chat + full-screen viewer"
```

---

### Task I6: Two-device manual e2e

**Files:** none (verification only).

- [ ] **Step 1: Install on two 4 KB emulators**

```bash
adb -s emulator-5556 install -r android/app/build/outputs/apk/debug/app-debug.apk
adb -s emulator-5558 install -r android/app/build/outputs/apk/debug/app-debug.apk
for D in emulator-5556 emulator-5558; do adb -s $D shell am start -n com.terminalphone.chat/.MainActivity; done
```
Wait for Tor ready on both. A and B are existing 1:1 contacts.

- [ ] **Step 2: Push a test image to A's gallery**

```bash
adb -s emulator-5556 push /path/to/a/small.jpg /sdcard/Download/test.jpg
adb -s emulator-5556 shell am broadcast -a android.intent.action.MEDIA_SCANNER_SCAN_FILE -d file:///sdcard/Download/test.jpg
```
(Or use any image already in the emulator gallery.)

- [ ] **Step 3: Send A → B (online)**

On A: open the chat with B → tap 📎 → pick the image → preview shows → `send` (shows `sending…`) → returns to chat showing the thumbnail with `·sent`/`✓`. On B (within the worker window): the chat shows the inbound thumbnail. Tap it on both → full-screen viewer renders.
Evidence: `adb -s emulator-5558 exec-out run-as com.terminalphone.chat ls files/conv/<A.onion>/files/` shows `image_<id>.webp`; `messages.jsonl` has a `type:"image"` entry. Screenshot both.

- [ ] **Step 4: Offline delivery**

Force-stop B (`adb -s emulator-5558 shell am force-stop com.terminalphone.chat`). On A send another image. Relaunch B; within the retry window B receives the image (file + thumbnail). Confirm via `ls`/`messages.jsonl`.

- [ ] **Step 5: Oversized rejection**

Attempt to send an image that encodes > 2 MB (a large/complex photo). Confirm `ImageAttach` shows the inline red "image too large" error and nothing is sent. (If downscaling keeps everything under 2 MB, verify the cap path instead by temporarily noting the size logged — optional.)

- [ ] **Step 6: Record results**

Write the e2e evidence (file listings, screenshots, pass/fail per step) into the task report.

---

## Self-Review

**1. Spec coverage:**
- Kotlin downscale/WebP encode → I4 (`encodeWebp`). ✓
- `SendImage`/`ImagePath` mobile API → I1. ✓
- Media file storage (`WriteMediaFile`/`ReadMediaFile`, `FilePath` reuse) → I1. ✓
- `IMAGE` wire frame + AES with 1:1 secret → I2 (receive) + I3 (send). ✓
- Offline delivery via existing queue/retry → I3 (`SyncQueue` image branch). ✓
- Size cap 2 MB + REJECT → I1 (`SendImage`), I2 (`MaxImageB64` → REJECT). ✓
- Inline thumbnail + tap-to-view + viewer + `ImageViewer(onion,msgId)` → I5. ✓
- 1:1 only; pure-Go aar (encode Kotlin-side) → respected throughout. ✓
- Testing: Go unit (storage round-trip I1, receive I2, queue send I3) + manual e2e I6. ✓

**2. Placeholder scan:** None. The one conditional is I2/I3's "extract a loopback helper if the existing test inlines it" — that's a concrete instruction with the shape specified, not a TODO. Each code step shows full code.

**3. Type consistency:** `WriteMediaFile(onion,msgID,fileType,data)→(string,error)` and `ReadMediaFile(onion,msgID,fileType)→([]byte,error)` used identically in I1/I2/I3. `SendImage(onion,[]byte)error`, `ImagePath(onion,msgID)string` (gomobile → `sendImage`/`imagePath`) consumed in I4. `Screen.ImageViewer(onion,msgId)` defined in I5 Step 1, used in I5 Steps 2–3. `Repo.sendImage`/`Repo.imagePath` (I4) used in I4/I5. Wire frame `IMAGE:<id>:<b64>` consistent across I2/I3. `MaxImageBytes`/`maxImageBytes` (handler vs mobile) are separate consts in separate packages — intentional, both = 2 MiB.

---

## Execution Handoff

**Plan complete and saved to `docs/superpowers/plans/2026-06-22-image-backend.md`. Two execution options:**

**1. Subagent-Driven (recommended)** — fresh subagent per task, review between tasks.

**2. Inline Execution** — execute here with checkpoints.

**Which approach?**
