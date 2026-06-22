# TerminalPhone Chat — Image Backend (Phase 5)

**Date:** 2026-06-22
**Status:** Approved
**Author:** User + Claude
**Scope:** Real 1:1 image send/receive over Tor, wiring the existing image UI
shells to the Go core. Downscale + single encrypted frame, reusing the 1:1
message/queue/crypto path.

## Overview

The app has image scaffolding (protocol `IMAGE` type, `FileTypeImage`/`.webp`,
`FilePath`, `Message.File`, `files/` dir) and UI shells (`ImageAttach` gallery
picker with Coil preview, `ImageViewer` placeholder), but no transfer logic, no
mobile API, and no `IMAGE` handler. This phase makes images actually send and
receive between two contacts, 1:1, over the existing Tor session — with
aggressive downscaling so a photo is one small encrypted frame.

## Hard Rules (inherited)

1. **No server, no host.** Delivery is the existing peer-to-peer Tor path.
2. **No accounts.** Identity is the `.onion`.
3. **Tor only.**
4. **Reuse the existing 1:1 transport/crypto/storage/queue** — do not reinvent delivery.
5. **Pure-Go aar.** Image encoding is done Kotlin-side (Android `Bitmap`); Go adds
   no image libraries.

## Goals

- Pick a gallery image, downscale/encode it, and send it to a 1:1 contact.
- Receive an image, store it, and display it inline in the chat + full-screen.
- Deliver to an offline recipient via the existing store-and-forward retry.
- Encrypt image bytes in transit with the existing 1:1 shared secret.

## Non-Goals (this phase)

- No group images (1:1 only; group media follows later).
- No chunked/resumable transfer (single frame, hard size cap).
- No full-resolution send (always downscale).
- No image editing/markup/captions.
- No at-rest file encryption (stored plain in app-private storage, consistent
  with message bodies; only secrets are device-key encrypted).

## Architecture

Encode is Kotlin-side; transfer/crypto/storage/queue is Go, reusing the 1:1 path.

```
SEND (A → B):
  ImageAttach: pick URI → encodeWebp(uri) [Android Bitmap: downscale ≤1280px,
               WebP q80, ByteArray, cap 2 MB]
  → Mobile.SendImage(onion, webpBytes):
        msgID = GenerateMsgID; write file FilePath(onion, msgID, image);
        AppendMessage{type:"image", file, dir:"out", status:"pending"};
        enqueue; kick immediate send.
  Delivery (retry worker, reused): read file → AES-256-CBC encrypt with 1:1
        secret → base64 → send "IMAGE:<msgID>:<b64>" over session.
        ACK → status delivered; offline → retried like text.

RECEIVE (B, handler.go IMAGE case):
  parse msgID + b64 → decrypt with 1:1 secret → WebP bytes;
  dedup by msgID; write FilePath(peerOnion, msgID, image);
  AppendMessage{type:"image", file, dir:"in", status:"delivered"}; ACK.

DISPLAY:
  Chat renders type:"image" as an inline Coil thumbnail (from ImagePath),
  tap → ImageViewer(onion, msgID) full-screen.
```

## Wire Protocol

Reuses the reserved `IMAGE` type (`protocol.TypeImage`), format:

```
IMAGE:<msgID>:<base64( AES-256-CBC( webp_bytes, 1:1_secret ) )>
```

One `IMAGE` frame carries one whole image. The protocol line reader / handler
must accept `IMAGE` lines up to ~2.7 MB (base64 of the 2 MB raw cap). Text
`MSG`/`SYNC` keep their existing ~4 KB cap. An `IMAGE` frame exceeding the cap is
answered with `REJECT:size_exceeded` (existing REJECT type) and dropped.

Encryption uses the same `crypto.Encrypt(bytes, secretHex)` (OpenSSL-compatible
AES-256-CBC) already used for text, with the recipient's 1:1 shared secret.

## Mobile API (gomobile-exported)

- `SendImage(onion string, webp []byte) error` — validates `len(webp) <= 2 MB`
  (else error), generates `msgID`, writes the WebP via the media-file helper,
  appends the outgoing `Message{type:"image", file, dir:"out",
  status:"pending"}`, enqueues delivery, kicks immediate send. Returns only
  local/validation errors (delivery is async).
- `ImagePath(onion, msgID string) string` — absolute path to the stored WebP, or
  `""` if missing. Used by Coil for both thumbnail and full view.

## Storage

Reuses existing pieces:
- `FilePath(onion, msgID, FileTypeImage)` → `files/image_<msgID>.webp`.
- `Message.File` field; `AppendMessage`; dedup by `msgID` (as text does).
- `Messages(onion)` JSON gains the `file` field (already on the struct) so the UI
  can detect images; the UI may also call `ImagePath`.

New helper:
- `WriteMediaFile(onion, msgID, fileType string, data []byte) (path string, err error)`
  — writes bytes to `FilePath(...)` with `0600`, fsync, returns the path.

Files are stored plain in app-private storage (sandboxed), consistent with
message bodies being stored plain.

## Offline Queue

Reuses the existing per-conversation queue + retry worker. The queue entry is the
`Message` (carrying `type:"image"` + `file` path — **not** the bytes; queue.jsonl
stays small). The worker's drain branches on message type:

- text → `SYNC` frame (today's behavior, unchanged),
- image → read the file, encrypt, send an `IMAGE` frame.

Same ACK/REJECT handling and backoff. An image to an offline peer delivers on
reconnect, exactly like text.

## UI (terminal style, reuses the design system)

- **`ImageAttach`** (rewrite shell): `ScreenHeader(nav, "send image")`; `[pick
  from gallery]` → Coil preview of the picked URI; `[send]` shows `sending…`
  while busy → runs `encodeWebp(uri)` off-main → `Mobile.SendImage(onion,
  bytes)` → on success `nav.back()`; size/encode errors shown inline (red).
- **`Chat`** image rows: inline Coil thumbnail (~160 dp) loaded from
  `Repo.imagePath(onion, msgID)`, within the existing sender-group +
  status-marker layout; tap → `Screen.ImageViewer(onion, msgID)`. Missing file →
  dim `[image unavailable]`.
- **`ImageViewer`** (rewrite shell): `ScreenHeader(nav, "image")` + full-width
  Coil image from the path.
- **`Nav`**: `ImageViewer` gains an `onion` field → `ImageViewer(onion, msgID)`;
  update the two call sites (the `Chat` tap and the existing `ImageViewer` route).

Kotlin helper:
- `encodeWebp(context, uri): ByteArray` — decode the URI (with `inSampleSize`
  downscale), scale longest side to ≤1280 px, compress
  `Bitmap.CompressFormat.WEBP_LOSSY` quality 80. Runs off the main thread.

## Error Handling

- Oversized image (encoded > 2 MB): `SendImage` returns an error → inline red in
  `ImageAttach`; the user can pick a smaller image.
- Decrypt/parse failure on receive: frame dropped + logged; sender's retry covers
  transient cases.
- Missing/corrupt file on display: `ImagePath` returns `""` → UI shows
  `[image unavailable]`.
- Decode failure in `encodeWebp` (unsupported/corrupt URI): inline error, nothing
  sent.

## Testing

- **Go unit:** `IMAGE` frame parse (exists); receive handler writes file +
  `Message` + dedups by `msgID`; AES encrypt→decrypt round-trip of image bytes;
  `SendImage` size-cap rejection + that it stores the file and a queue entry;
  worker emits an `IMAGE` frame for an image-type queue entry.
- **Kotlin:** `encodeWebp` needs Android `Bitmap` (instrumented) — verified via
  the manual smoke rather than a unit test, consistent with project practice.
- **Manual (2-device emulator):** pick a photo on A → send → B receives,
  thumbnail renders in chat, tap opens the full viewer; send while B offline →
  delivers on reconnect; oversized image → inline error.

## Phasing (one plan, built in order)

- **I1 — Go send side:** `SendImage` + `ImagePath` + `WriteMediaFile`; `file` in
  `Messages()` JSON. Go unit tests.
- **I2 — Go receive side:** `handler.go` `IMAGE` case + dedup + size cap /
  `REJECT`. Go unit tests.
- **I3 — Go queue:** worker drain branch for image entries → `IMAGE` frame. Go
  unit test.
- **I4 — Kotlin send:** rebind aar; `encodeWebp` helper + `ImageAttach` send
  wiring.
- **I5 — Kotlin display:** `Chat` inline thumbnails + `ImageViewer` full view +
  `Nav` `ImageViewer(onion, msgID)`.
- **I6 — Verify:** 2-device manual e2e (online + offline + oversized).

## Limitations (accepted)

1. **Downscaled only:** images are capped at ~1280 px / WebP q80; no originals.
2. **Single frame, 2 MB cap:** images that encode larger are rejected (pick a
   smaller one); no chunking/resume.
3. **1:1 only:** no group images this phase.
4. **At-rest plain:** image files are not separately encrypted on disk (same as
   message bodies).
5. **16 KB-page Tor caveat** unchanged.
