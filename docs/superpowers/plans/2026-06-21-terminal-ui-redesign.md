# Terminal UI Redesign (Android) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Reskin the Android app as a terminal (black/green/monospace) with normal tap-driven chat behaviour, covering all working features plus UI shells for voice/images.

**Architecture:** Compose single-Activity app. A sealed `Screen` state + a back-stack list drives navigation (no nav library). Screens poll the existing gomobile `Mobile` API every 2s. Four small additive Go-core APIs back nicknames, conversation summaries, identity rotation, and conversation clearing. Voice/image screens are real UI but do not transmit (Phase 4/5).

**Tech Stack:** Go 1.26 core (gomobile `.aar`), Kotlin + Jetpack Compose (Material3), ZXing core for QR generation, embedded external Tor (Guardian binary).

## Global Constraints

- Go module: `go 1.26`; existing packages under `github.com/terminalphone-chat/core`.
- Android `minSdk = 24`, `targetSdk = 36`, `compileSdk = 36`.
- No navigation library — sealed `Screen` + `List<Screen>` back stack only.
- All UI text monospace (`FontFamily.Monospace`). Single theme: terminal-green.
- Palette: bg `#000000`, green `#33FF66`, dim `#1F8A4C`, amber `#FFB000`, red `#FF5555`.
- gomobile rebind command (run from `core/`):
  `ANDROID_NDK_HOME="$ANDROID_HOME/ndk/25.2.9519653" PATH="$PATH:$HOME/go/bin" gomobile bind -target=android/arm64 -androidapi 24 -o ../android/app/libs/tpcore.aar ./mobile/`
- Android build/run target: `emulator-5556` (the 4 KB-page AVD). Build: `JAVA_HOME="$(/usr/libexec/java_home -v 21)" ./gradlew :app:assembleDebug --console=plain` from `android/`. Install: `adb -s emulator-5556 install -r app/build/outputs/apk/debug/app-debug.apk`.
- Media (voice/image) screens MUST NOT attempt to transmit; they show a "Phase N" banner.
- Go core gomobile-exported funcs use only `string`/`int`/`bool`/`[]byte`/`error`.

## File Structure

**Go core (modified/created):**
- `core/storage/storage.go` — add `ConversationMeta.LastReadCount`; add `SetDisplayName`, `IncomingCount`, `SetLastRead`, `Unread`, `ClearMessages`, `LastMessage`, `ListConversationSummaries` + `ConvSummary` type.
- `core/storage/storage_test.go` — tests for the above.
- `core/mobile/mobile.go` — add `SetNickname`, `MarkRead`, `RotateIdentity`, `ClearConversation`; rewrite `Contacts()` to return summaries.

**Android (created unless noted):**
- `app/src/main/java/com/terminalphone/chat/ui/Theme.kt` — palette + shared composables.
- `.../ui/Nav.kt` — `Screen` sealed type + `Navigator` back stack.
- `.../ui/Boot.kt`, `Home.kt`, `Chat.kt`, `AddContact.kt`, `Identity.kt`, `About.kt`, `Settings.kt`
- `.../ui/VoiceRecord.kt`, `ImageAttach.kt`, `ImageViewer.kt`
- `.../ui/Model.kt` — JSON parsing (`Msg`, `Contact`) + a `Repo` wrapper over `Mobile`.
- `app/src/main/java/com/terminalphone/chat/MainActivity.kt` (modify) — host the navigator.
- `app/build.gradle.kts` (modify) — add ZXing dependency.

---

## Task 1: Storage — meta fields, nickname, unread, clear, summaries

**Files:**
- Modify: `core/storage/storage.go`
- Test: `core/storage/storage_test.go`

**Interfaces:**
- Produces:
  - `type ConvSummary struct { Onion, Nickname, LastBody, LastDir string; LastTS int64; Unread int }`
  - `(s *Store) SetDisplayName(onion, name string) error`
  - `(s *Store) IncomingCount(onion string) (int, error)`
  - `(s *Store) SetLastRead(onion string) error`  // sets LastReadCount = IncomingCount
  - `(s *Store) Unread(onion string) (int, error)` // max(0, IncomingCount - LastReadCount)
  - `(s *Store) ClearMessages(onion string) error` // truncates messages.jsonl + queue.jsonl
  - `(s *Store) LastMessage(onion string) (*Message, error)` // newest by ts, or nil
  - `(s *Store) ListConversationSummaries() ([]ConvSummary, error)`

- [ ] **Step 1: Write failing tests**

Append to `core/storage/storage_test.go`:
```go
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
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd core && go test ./storage/ -run TestNicknameUnreadClearSummary -v`
Expected: FAIL — `s.SetDisplayName undefined` (and the rest).

- [ ] **Step 3: Add the field + methods**

In `core/storage/storage.go`, add to `ConversationMeta`:
```go
	LastReadCount int `json:"last_read_count,omitempty"` // incoming msgs marked read
```

Append these methods (after `ReadMeta`):
```go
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
```

- [ ] **Step 4: Run test to verify it passes**

Run: `cd core && go test ./storage/ -run TestNicknameUnreadClearSummary -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add core/storage/storage.go core/storage/storage_test.go
git commit -m "storage: nickname, unread, clear, conversation summaries"
```

---

## Task 2: Mobile — nickname, mark-read, summaries in Contacts()

**Files:**
- Modify: `core/mobile/mobile.go`

**Interfaces:**
- Consumes: `storage.ListConversationSummaries`, `storage.SetDisplayName`, `storage.SetLastRead` (Task 1).
- Produces (gomobile-exported):
  - `Mobile.SetNickname(onion, name string) error`
  - `Mobile.MarkRead(onion string) error`
  - `Mobile.Contacts() string` — JSON array of `ConvSummary` (was: array of onion strings)

- [ ] **Step 1: Replace `Contacts()` and add the two functions**

In `core/mobile/mobile.go`, replace the existing `Contacts()` with:
```go
// Contacts returns conversation summaries as a JSON array of ConvSummary.
func Contacts() string {
	if store == nil {
		return "[]"
	}
	sums, _ := store.ListConversationSummaries()
	b, _ := json.Marshal(sums)
	return string(b)
}

// SetNickname sets a contact's display name.
func SetNickname(onion, name string) error {
	if store == nil {
		return fmt.Errorf("not initialised")
	}
	return store.SetDisplayName(onion, name)
}

// MarkRead marks a conversation's incoming messages as read.
func MarkRead(onion string) error {
	if store == nil {
		return fmt.Errorf("not initialised")
	}
	return store.SetLastRead(onion)
}
```

- [ ] **Step 2: Verify host build + vet**

Run: `cd core && go build ./... && go vet ./...`
Expected: no output (success). (No mobile unit tests; storage logic is covered by Task 1.)

- [ ] **Step 3: Commit**

```bash
git add core/mobile/mobile.go
git commit -m "mobile: nickname, mark-read, Contacts() returns summaries"
```

---

## Task 3: Mobile — rotate identity + clear conversation

**Files:**
- Modify: `core/mobile/mobile.go`

**Interfaces:**
- Consumes: `storage.ClearMessages` (Task 1), existing `Stop()`, `StartTor()`.
- Produces:
  - `Mobile.ClearConversation(onion string) error`
  - `Mobile.RotateIdentity() error` // stops Tor, deletes identity+tor dirs, restarts → new onion

- [ ] **Step 1: Add the functions**

In `core/mobile/mobile.go` (uses `os` — already imported):
```go
// ClearConversation deletes a conversation's messages and queue (keeps contact).
func ClearConversation(onion string) error {
	if store == nil {
		return fmt.Errorf("not initialised")
	}
	return store.ClearMessages(onion)
}

// RotateIdentity destroys the current onion identity and starts a new one.
// The peer must be re-informed of the new address out-of-band.
func RotateIdentity() error {
	if dataDir == "" {
		return fmt.Errorf("not initialised")
	}
	_ = Stop()
	if err := os.RemoveAll(dataDir + "/identity"); err != nil {
		return fmt.Errorf("remove identity: %w", err)
	}
	if err := os.RemoveAll(dataDir + "/tor"); err != nil {
		return fmt.Errorf("remove tor data: %w", err)
	}
	return StartTor()
}
```

- [ ] **Step 2: Verify host build + vet**

Run: `cd core && go build ./... && go vet ./...`
Expected: success.

- [ ] **Step 3: Commit**

```bash
git add core/mobile/mobile.go
git commit -m "mobile: RotateIdentity + ClearConversation"
```

---

## Task 4: Rebind the gomobile .aar

**Files:**
- Regenerate: `android/app/libs/tpcore.aar` (gitignored build artifact)

- [ ] **Step 1: Rebind**

Run from `core/`:
```bash
ANDROID_NDK_HOME="$ANDROID_HOME/ndk/25.2.9519653" PATH="$PATH:$HOME/go/bin" \
  gomobile bind -target=android/arm64 -androidapi 24 -o ../android/app/libs/tpcore.aar ./mobile/
```
Expected: exit 0, `tpcore.aar` mtime updated.

- [ ] **Step 2: Verify new methods are exported**

Run:
```bash
rm -rf /tmp/aarv && mkdir /tmp/aarv && cd /tmp/aarv && \
unzip -oq /Users/prabakarannagarajan/Facelessmen/terminalphone-chat/android/app/libs/tpcore.aar && \
unzip -oq classes.jar && javap -p $(find . -name 'Mobile.class'|head -1) | \
grep -iE "setNickname|markRead|rotateIdentity|clearConversation|contacts"
```
Expected: all five methods listed.

- [ ] **Step 3: Commit (no-op for git since .aar is ignored)**

The `.aar` is a build artifact (gitignored). No commit needed; later UI tasks depend on this regenerated file being present locally.

---

## Task 5: Theme + shared terminal composables

**Files:**
- Create: `app/src/main/java/com/terminalphone/chat/ui/Theme.kt`

**Interfaces:**
- Produces:
  - `object Term { val bg, green, dim, amber, red: Color }`
  - `@Composable TermScaffold(content: @Composable ColumnScope.() -> Unit)`
  - `@Composable SectionHeader(text: String)`
  - `@Composable TermText(text: String, color: Color = Term.green, modifier: Modifier = Modifier)`
  - `@Composable TermDivider()`
  - `@Composable TermButton(label: String, onClick: () -> Unit, modifier: Modifier = Modifier)`
  - `@Composable TermField(value: String, onValueChange: (String)->Unit, placeholder: String, modifier: Modifier = Modifier, singleLine: Boolean = true)`

- [ ] **Step 1: Create Theme.kt**

```kotlin
package com.terminalphone.chat.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp

object Term {
    val bg = Color(0xFF000000)
    val green = Color(0xFF33FF66)
    val dim = Color(0xFF1F8A4C)
    val amber = Color(0xFFFFB000)
    val red = Color(0xFFFF5555)
    val mono = TextStyle(fontFamily = FontFamily.Monospace, fontSize = 14.sp, color = green)
}

@Composable
fun TermScaffold(content: @Composable ColumnScope.() -> Unit) {
    Column(
        modifier = Modifier.fillMaxSize().background(Term.bg).padding(16.dp),
        content = content
    )
}

@Composable
fun TermText(text: String, color: Color = Term.green, modifier: Modifier = Modifier) {
    Text(text = text, color = color, style = Term.mono, modifier = modifier)
}

@Composable
fun SectionHeader(text: String) {
    Text(
        text = text.uppercase(),
        color = Term.dim,
        style = Term.mono,
        modifier = Modifier.padding(top = 12.dp, bottom = 4.dp)
    )
}

@Composable
fun TermDivider() {
    Text("──────────────────────────────", color = Term.dim, style = Term.mono)
}

@Composable
fun TermButton(label: String, onClick: () -> Unit, modifier: Modifier = Modifier) {
    Text(
        text = "[$label]",
        color = Term.green,
        style = Term.mono,
        modifier = modifier
            .border(1.dp, Term.dim)
            .clickable { onClick() }
            .padding(horizontal = 12.dp, vertical = 8.dp)
    )
}

@Composable
fun TermField(
    value: String,
    onValueChange: (String) -> Unit,
    placeholder: String,
    modifier: Modifier = Modifier,
    singleLine: Boolean = true,
) {
    Box(modifier.border(1.dp, Term.dim).padding(horizontal = 8.dp, vertical = 8.dp)) {
        if (value.isEmpty()) TermText(placeholder, color = Term.dim)
        BasicTextField(
            value = value,
            onValueChange = onValueChange,
            singleLine = singleLine,
            textStyle = Term.mono,
            cursorBrush = SolidColor(Term.green),
        )
    }
}
```

- [ ] **Step 2: Verify it compiles**

Run from `android/`: `JAVA_HOME="$(/usr/libexec/java_home -v 21)" ./gradlew :app:compileDebugKotlin --console=plain`
Expected: BUILD SUCCESSFUL.

- [ ] **Step 3: Commit**

```bash
git add app/src/main/java/com/terminalphone/chat/ui/Theme.kt
git commit -m "ui: terminal theme tokens + shared composables"
```

---

## Task 6: Model (JSON parsing + Repo) and Navigation scaffold

**Files:**
- Create: `app/src/main/java/com/terminalphone/chat/ui/Model.kt`
- Create: `app/src/main/java/com/terminalphone/chat/ui/Nav.kt`
- Modify: `app/src/main/java/com/terminalphone/chat/MainActivity.kt`

**Interfaces:**
- Produces:
  - `data class Contact(onion, nickname, lastBody, lastDir: String, lastTs: Long, unread: Int)`
  - `data class Msg(id, dir, type, body, status: String, ts: Long)`
  - `object Repo { fun contacts(): List<Contact>; fun messages(o): List<Msg>; fun status(): String; fun onion(): String }`
  - `sealed class Screen { object Boot; object Home; data class Chat(val onion: String); object AddContact; object Identity; object About; object Settings; object VoiceRecord; data class ImageAttach(val onion:String); data class ImageViewer(val msgId:String) }`
  - `class Navigator { val current: Screen; fun go(s: Screen); fun back(): Boolean }`

- [ ] **Step 1: Create Model.kt**

```kotlin
package com.terminalphone.chat.ui

import mobile.Mobile
import org.json.JSONArray

data class Contact(
    val onion: String, val nickname: String, val lastBody: String,
    val lastDir: String, val lastTs: Long, val unread: Int,
) { val label get() = nickname.ifEmpty { onion.take(16) + "…" } }

data class Msg(
    val id: String, val dir: String, val type: String,
    val body: String, val status: String, val ts: Long,
)

object Repo {
    fun status(): String = runCatching { Mobile.status() }.getOrDefault("")
    fun onion(): String = runCatching { Mobile.myOnion() }.getOrDefault("")

    fun contacts(): List<Contact> {
        val out = ArrayList<Contact>()
        runCatching {
            val a = JSONArray(Mobile.contacts())
            for (i in 0 until a.length()) {
                val o = a.getJSONObject(i)
                out.add(Contact(
                    o.optString("onion"), o.optString("nickname"),
                    o.optString("last_body"), o.optString("last_dir"),
                    o.optLong("last_ts"), o.optInt("unread"),
                ))
            }
        }
        return out
    }

    fun messages(onion: String): List<Msg> {
        val out = ArrayList<Msg>()
        runCatching {
            val a = JSONArray(Mobile.messages(onion))
            for (i in 0 until a.length()) {
                val o = a.getJSONObject(i)
                out.add(Msg(
                    o.optString("id"), o.optString("dir"), o.optString("type", "text"),
                    o.optString("body"), o.optString("status"), o.optLong("ts"),
                ))
            }
        }
        return out
    }
}
```

- [ ] **Step 2: Create Nav.kt**

```kotlin
package com.terminalphone.chat.ui

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue

sealed class Screen {
    data object Boot : Screen()
    data object Home : Screen()
    data class Chat(val onion: String) : Screen()
    data object AddContact : Screen()
    data object Identity : Screen()
    data object About : Screen()
    data object Settings : Screen()
    data object VoiceRecord : Screen()
    data class ImageAttach(val onion: String) : Screen()
    data class ImageViewer(val msgId: String) : Screen()
}

class Navigator(start: Screen) {
    private val stack = mutableListOf(start)
    var current by mutableStateOf<Screen>(start)
        private set

    fun go(s: Screen) { stack.add(s); current = s }
    fun replace(s: Screen) { stack[stack.lastIndex] = s; current = s }
    fun back(): Boolean {
        if (stack.size <= 1) return false
        stack.removeAt(stack.lastIndex)
        current = stack.last()
        return true
    }
}
```

- [ ] **Step 3: Rewrite MainActivity.kt to host the navigator**

Replace the whole file `app/src/main/java/com/terminalphone/chat/MainActivity.kt`:
```kotlin
package com.terminalphone.chat

import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.BackHandler
import androidx.activity.compose.setContent
import androidx.compose.runtime.remember
import com.terminalphone.chat.ui.*

class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        TorService.start(this) // Tor + listener + worker in the background
        setContent {
            val nav = remember { Navigator(Screen.Boot) }
            BackHandler(enabled = true) { if (!nav.back()) finish() }
            when (val s = nav.current) {
                is Screen.Boot -> BootScreen(nav)
                is Screen.Home -> HomeScreen(nav)
                is Screen.Chat -> ChatScreen(nav, s.onion)
                is Screen.AddContact -> AddContactScreen(nav)
                is Screen.Identity -> IdentityScreen(nav)
                is Screen.About -> AboutScreen(nav)
                is Screen.Settings -> SettingsScreen(nav)
                is Screen.VoiceRecord -> VoiceRecordScreen(nav)
                is Screen.ImageAttach -> ImageAttachScreen(nav, s.onion)
                is Screen.ImageViewer -> ImageViewerScreen(nav, s.msgId)
            }
        }
    }
}
```

> NOTE: This references composables created in Tasks 7-15. To compile Task 6 alone, temporarily stub each screen as `@Composable fun XScreen(nav: Navigator) {}` in a scratch file, OR implement Tasks 7-15 before first build. For subagent execution, treat Task 6 as compiling only after Task 7's BootScreen exists; run the build check at the end of Task 7.

- [ ] **Step 4: Commit**

```bash
git add app/src/main/java/com/terminalphone/chat/ui/Model.kt \
        app/src/main/java/com/terminalphone/chat/ui/Nav.kt \
        app/src/main/java/com/terminalphone/chat/MainActivity.kt
git commit -m "ui: model/repo + navigation scaffold"
```

---

## Task 7: Boot screen

**Files:**
- Create: `app/src/main/java/com/terminalphone/chat/ui/Boot.kt`

**Interfaces:**
- Consumes: `Repo.status()`, `Repo.onion()`, `Navigator.replace`, `Term*` composables.
- Produces: `@Composable BootScreen(nav: Navigator)`

- [ ] **Step 1: Create Boot.kt**

```kotlin
package com.terminalphone.chat.ui

import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.height
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.delay

@Composable
fun BootScreen(nav: Navigator) {
    var lines by remember { mutableStateOf(listOf("[ok] identity loaded", "[..] starting tor")) }
    var onion by remember { mutableStateOf("") }

    LaunchedEffect(Unit) {
        while (true) {
            val s = Repo.status()
            val o = Repo.onion()
            if (s.contains("100") && lines.none { it.contains("bootstrapped") }) {
                lines = lines.dropLast(1) + "[ok] bootstrapped 100%"
            }
            if (o.isNotEmpty()) {
                onion = o
                lines = lines + "[ok] onion published"
                delay(700)
                nav.replace(Screen.Home)
                return@LaunchedEffect
            }
            delay(1000)
        }
    }

    TermScaffold {
        TermText("terminalphone*")
        TermText("secure chat over tor", color = Term.dim)
        Spacer(Modifier.height(24.dp))
        lines.forEach { TermText(it) }
        if (onion.isNotEmpty()) {
            Spacer(Modifier.height(12.dp))
            TermText("> $onion")
            TermText("  ready", color = Term.dim)
        }
    }
}
```

- [ ] **Step 2: Build the app (first full build)**

Run from `android/`: `JAVA_HOME="$(/usr/libexec/java_home -v 21)" ./gradlew :app:assembleDebug --console=plain`
Expected: BUILD SUCCESSFUL. (If unresolved-reference errors for later screens, add minimal stubs per Task 6 NOTE, then rebuild.)

- [ ] **Step 3: Install + verify boot → home transition**

```bash
adb -s emulator-5556 install -r app/build/outputs/apk/debug/app-debug.apk
adb -s emulator-5556 shell am start -n com.terminalphone.chat/.MainActivity
sleep 25
adb -s emulator-5556 exec-out screencap -p > /tmp/boot.png
```
Verify `/tmp/boot.png` shows the green-on-black boot log and then Home. (Tor identity already exists from prior runs, so this is fast.)

- [ ] **Step 4: Commit**

```bash
git add app/src/main/java/com/terminalphone/chat/ui/Boot.kt
git commit -m "ui: terminal boot screen"
```

---

## Task 8: Home / conversations screen (+ command line)

**Files:**
- Create: `app/src/main/java/com/terminalphone/chat/ui/Home.kt`

**Interfaces:**
- Consumes: `Repo.contacts/status/onion`, `Mobile.addContact`, `Navigator`, `Term*`.
- Produces: `@Composable HomeScreen(nav: Navigator)`

- [ ] **Step 1: Create Home.kt**

```kotlin
package com.terminalphone.chat.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.delay
import mobile.Mobile

@Composable
fun HomeScreen(nav: Navigator) {
    var status by remember { mutableStateOf("") }
    var onion by remember { mutableStateOf("") }
    var contacts by remember { mutableStateOf(listOf<Contact>()) }
    var cmd by remember { mutableStateOf("") }
    var err by remember { mutableStateOf("") }

    LaunchedEffect(Unit) {
        while (true) {
            status = Repo.status(); onion = Repo.onion(); contacts = Repo.contacts()
            delay(2000)
        }
    }

    fun runCommand() {
        val parts = cmd.trim().split(" ")
        when (parts.getOrNull(0)) {
            "/add" -> if (parts.size >= 3) { runCatching { Mobile.addContact(parts[1], parts[2]) }; err = "" } else err = "usage: /add <onion> <secret>"
            "/msg" -> if (parts.size >= 2) nav.go(Screen.Chat(parts[1])) else err = "usage: /msg <onion>"
            "/id" -> nav.go(Screen.Identity)
            "/list" -> {} // list already shown
            else -> err = "unknown command: ${parts.getOrNull(0)}"
        }
        cmd = ""
    }

    TermScaffold {
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
            TermText("terminalphone*")
            TermText("[≡]", modifier = Modifier.clickable { nav.go(Screen.Settings) })
        }
        TermText("${onion.take(16)}… · ${status.ifEmpty { "…" }}", color = Term.dim)
        SectionHeader("conversations")
        LazyColumn(Modifier.weight(1f)) {
            items(contacts) { c ->
                Column(Modifier.fillMaxWidth().clickable { nav.go(Screen.Chat(c.onion)) }.padding(vertical = 6.dp)) {
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                        TermText("> ${c.label}")
                        if (c.unread > 0) TermText("·${c.unread}", color = Term.amber)
                    }
                    val prefix = if (c.lastDir == "out") "  → " else "  ← "
                    if (c.lastBody.isNotEmpty()) TermText(prefix + c.lastBody, color = Term.dim)
                }
            }
        }
        TermDivider()
        Row(Modifier.fillMaxWidth(), verticalAlignment = androidx.compose.ui.Alignment.CenterVertically) {
            TermButton("+ contact", { nav.go(Screen.AddContact) })
            Spacer(Modifier.width(8.dp))
            TermField(cmd, { cmd = it }, "/add /msg /id", Modifier.weight(1f))
            TermButton("run", { runCommand() })
        }
        if (err.isNotEmpty()) TermText(err, color = Term.red)
    }
}
```

- [ ] **Step 2: Build + install + verify**

```bash
cd android && JAVA_HOME="$(/usr/libexec/java_home -v 21)" ./gradlew :app:assembleDebug --console=plain
adb -s emulator-5556 install -r app/build/outputs/apk/debug/app-debug.apk
adb -s emulator-5556 shell am start -n com.terminalphone.chat/.MainActivity
sleep 8 && adb -s emulator-5556 exec-out screencap -p > /tmp/home.png
```
Verify `/tmp/home.png`: header, dim onion+status, `CONVERSATIONS`, existing contacts with previews, `[+ contact]` + command line.

- [ ] **Step 3: Commit**

```bash
git add app/src/main/java/com/terminalphone/chat/ui/Home.kt
git commit -m "ui: terminal home/conversations + command line"
```

---

## Task 9: Chat screen

**Files:**
- Create: `app/src/main/java/com/terminalphone/chat/ui/Chat.kt`

**Interfaces:**
- Consumes: `Repo.messages`, `Mobile.send`, `Mobile.markRead`, `Navigator`, `Term*`.
- Produces: `@Composable ChatScreen(nav: Navigator, onion: String)`

- [ ] **Step 1: Create Chat.kt**

```kotlin
package com.terminalphone.chat.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.delay
import mobile.Mobile
import java.text.SimpleDateFormat
import java.util.*

private fun hhmm(ts: Long): String =
    if (ts <= 0) "--:--" else SimpleDateFormat("HH:mm", Locale.US).format(Date(ts))

private fun marker(status: String): Pair<String, Color> = when (status) {
    "delivered", "read" -> "✓" to Term.green
    "sent" -> "·sent" to Term.dim
    "failed" -> "✗" to Term.red
    else -> "·queued" to Term.amber
}

@Composable
fun ChatScreen(nav: Navigator, onion: String) {
    var msgs by remember { mutableStateOf(listOf<Msg>()) }
    var input by remember { mutableStateOf("") }
    var err by remember { mutableStateOf("") }

    LaunchedEffect(onion) {
        while (true) {
            msgs = Repo.messages(onion)
            runCatching { Mobile.markRead(onion) }
            delay(2000)
        }
    }

    TermScaffold {
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
            TermText("< back", modifier = Modifier.clickable { nav.back() })
            TermText(onion.take(16) + "…", color = Term.dim)
        }
        TermDivider()
        Column(Modifier.weight(1f).verticalScroll(rememberScrollState())) {
            for (m in msgs) {
                when (m.type) {
                    "voice" -> TermText("[${hhmm(m.ts)}] ${if (m.dir=="out") "→" else "←"} ▶ voice note", color = Term.dim)
                    "image" -> TermText("[${hhmm(m.ts)}] ${if (m.dir=="out") "→" else "←"} [image]", color = Term.dim)
                    else -> if (m.dir == "out") {
                        val (mk, c) = marker(m.status)
                        Row { TermText("[${hhmm(m.ts)}] → ${m.body}  "); TermText(mk, color = c) }
                    } else {
                        TermText("[${hhmm(m.ts)}] ← ${m.body}")
                    }
                }
            }
        }
        TermDivider()
        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
            TermText("🎤", modifier = Modifier.clickable { nav.go(Screen.VoiceRecord) }.padding(end = 8.dp))
            TermText("📎", modifier = Modifier.clickable { nav.go(Screen.ImageAttach(onion)) }.padding(end = 8.dp))
            TermField(input, { input = it }, "message…", Modifier.weight(1f))
            TermButton("send", {
                val t = input.trim()
                if (t.isNotEmpty()) {
                    val e = runCatching { Mobile.send(onion, t) }.exceptionOrNull()
                    if (e != null) err = e.message ?: "send failed" else { input = ""; err = "" }
                }
            })
        }
        if (err.isNotEmpty()) TermText(err, color = Term.red)
    }
}
```

- [ ] **Step 2: Build + install + verify**

```bash
cd android && JAVA_HOME="$(/usr/libexec/java_home -v 21)" ./gradlew :app:assembleDebug --console=plain
adb -s emulator-5556 install -r app/build/outputs/apk/debug/app-debug.apk
```
Open a conversation in the app; verify log shows `[HH:MM] → / ←` lines with status markers, media icons present, send works.

- [ ] **Step 3: Commit**

```bash
git add app/src/main/java/com/terminalphone/chat/ui/Chat.kt
git commit -m "ui: terminal chat screen with status markers + media actions"
```

---

## Task 10: Add Contact screen

**Files:**
- Create: `app/src/main/java/com/terminalphone/chat/ui/AddContact.kt`

**Interfaces:**
- Consumes: `Mobile.addContact`, `Navigator`, `Term*`.
- Produces: `@Composable AddContactScreen(nav: Navigator)`

- [ ] **Step 1: Create AddContact.kt**

```kotlin
package com.terminalphone.chat.ui

import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import mobile.Mobile

@Composable
fun AddContactScreen(nav: Navigator) {
    var onion by remember { mutableStateOf("") }
    var secret by remember { mutableStateOf("") }
    var err by remember { mutableStateOf("") }

    TermScaffold {
        SectionHeader("add contact")
        TermText("onion", color = Term.dim)
        TermField(onion, { onion = it }, "<peer>.onion", Modifier.fillMaxWidth())
        Spacer(Modifier.height(12.dp))
        TermText("secret", color = Term.dim)
        TermField(secret, { secret = it }, "shared secret", Modifier.fillMaxWidth())
        Spacer(Modifier.height(16.dp))
        Row {
            TermButton("cancel", { nav.back() })
            Spacer(Modifier.width(12.dp))
            TermButton("add", {
                if (onion.isNotBlank() && secret.isNotBlank()) {
                    val e = runCatching { Mobile.addContact(onion.trim(), secret) }.exceptionOrNull()
                    if (e != null) err = e.message ?: "add failed" else nav.back()
                } else err = "onion and secret required"
            })
        }
        if (err.isNotEmpty()) TermText(err, color = Term.red)
    }
}
```

- [ ] **Step 2: Build + install + verify** (same build/install commands as Task 9 Step 2). In-app: tap `[+ contact]`, add a contact, confirm it appears on Home.

- [ ] **Step 3: Commit**

```bash
git add app/src/main/java/com/terminalphone/chat/ui/AddContact.kt
git commit -m "ui: terminal add-contact screen"
```

---

## Task 11: Identity / QR screen

**Files:**
- Modify: `app/build.gradle.kts` (add ZXing)
- Create: `app/src/main/java/com/terminalphone/chat/ui/Identity.kt`

**Interfaces:**
- Consumes: `Repo.onion`, `com.google.zxing`, `Navigator`, `Term*`.
- Produces: `@Composable IdentityScreen(nav: Navigator)`

- [ ] **Step 1: Add ZXing dependency**

In `app/build.gradle.kts` `dependencies { }`, add:
```kotlin
    implementation("com.google.zxing:core:3.5.3")
```

- [ ] **Step 2: Create Identity.kt**

```kotlin
package com.terminalphone.chat.ui

import android.graphics.Bitmap
import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.unit.dp
import com.google.zxing.BarcodeFormat
import com.google.zxing.qrcode.QRCodeWriter

private fun qrBitmap(text: String, size: Int = 512): Bitmap? = runCatching {
    val m = QRCodeWriter().encode(text, BarcodeFormat.QR_CODE, size, size)
    val bmp = Bitmap.createBitmap(size, size, Bitmap.Config.ARGB_8888)
    for (x in 0 until size) for (y in 0 until size)
        bmp.setPixel(x, y, if (m[x, y]) 0xFF33FF66.toInt() else 0xFF000000.toInt())
    bmp
}.getOrNull()

@Composable
fun IdentityScreen(nav: Navigator) {
    val clip = LocalClipboardManager.current
    var onion by remember { mutableStateOf(Repo.onion()) }
    LaunchedEffect(Unit) { if (onion.isEmpty()) onion = Repo.onion() }
    val bmp = remember(onion) { if (onion.isNotEmpty()) qrBitmap(onion) else null }

    TermScaffold {
        Row(Modifier.fillMaxWidth()) { TermText("< back", modifier = Modifier.clickableBack(nav)) }
        SectionHeader("your identity")
        bmp?.let { Image(it.asImageBitmap(), contentDescription = "onion QR", modifier = Modifier.size(220.dp)) }
        Spacer(Modifier.height(12.dp))
        TermText(onion)
        Spacer(Modifier.height(12.dp))
        TermButton("copy", { clip.setText(AnnotatedString(onion)) })
    }
}
```

Also append this small helper to `Theme.kt` (used by several screens):
```kotlin
import androidx.compose.foundation.clickable
fun Modifier.clickableBack(nav: Navigator): Modifier = this.clickable { nav.back() }
```
(If `clickable` is already imported in Theme.kt, do not duplicate the import.)

- [ ] **Step 3: Build + install + verify**: build/install (Task 9 commands), open `[≡]`/`/id`, confirm a green QR + onion + copy.

- [ ] **Step 4: Commit**

```bash
git add app/build.gradle.kts app/src/main/java/com/terminalphone/chat/ui/Identity.kt app/src/main/java/com/terminalphone/chat/ui/Theme.kt
git commit -m "ui: identity screen with QR (zxing)"
```

---

## Task 12: About screen

**Files:**
- Create: `app/src/main/java/com/terminalphone/chat/ui/About.kt`

**Interfaces:**
- Produces: `@Composable AboutScreen(nav: Navigator)`

- [ ] **Step 1: Create About.kt**

```kotlin
package com.terminalphone.chat.ui

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp

@Composable
fun AboutScreen(nav: Navigator) {
    TermScaffold {
        TermText("< back", modifier = Modifier.clickableBack(nav))
        Column(Modifier.verticalScroll(rememberScrollState())) {
            Spacer(Modifier.height(8.dp))
            TermText("terminalphone*")
            TermText("secure chat over tor", color = Term.dim)
            SectionHeader("features")
            feature("🔒 end-to-end encryption", "AES-256-CBC + PBKDF2")
            feature("🧅 tor onion routing", "no IP, no servers")
            feature("✉  store & forward", "offline messages auto-retry")
            feature("🔔 notifications", "heads-up on receive")
            SectionHeader("privacy")
            feature("👁 no tracking", "no servers, accounts, or data")
            feature("🧅 identity = .onion", "no phone number, no email")
        }
    }
}

@Composable
private fun feature(title: String, desc: String) {
    Spacer(Modifier.height(8.dp))
    TermText(title)
    TermText("   $desc", color = Term.dim)
}
```

- [ ] **Step 2: Build + install + verify** (Task 9 commands); open About via `[≡]`.

- [ ] **Step 3: Commit**

```bash
git add app/src/main/java/com/terminalphone/chat/ui/About.kt
git commit -m "ui: about/info screen"
```

---

## Task 13: Settings screen

**Files:**
- Create: `app/src/main/java/com/terminalphone/chat/ui/Settings.kt`

**Interfaces:**
- Consumes: `Mobile.rotateIdentity`, `Navigator`, `Term*`.
- Produces: `@Composable SettingsScreen(nav: Navigator)`

- [ ] **Step 1: Create Settings.kt**

```kotlin
package com.terminalphone.chat.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import mobile.Mobile

@Composable
fun SettingsScreen(nav: Navigator) {
    val scope = androidx.compose.runtime.rememberCoroutineScope()
    var confirm by remember { mutableStateOf(false) }
    var note by remember { mutableStateOf("") }

    TermScaffold {
        TermText("< back", modifier = Modifier.clickableBack(nav))
        SectionHeader("settings")
        TermText("> rotate identity", modifier = Modifier.clickable { confirm = true }.padding(vertical = 6.dp))
        TermText("> about", modifier = Modifier.clickable { nav.go(Screen.About) }.padding(vertical = 6.dp))
        Spacer(Modifier.height(8.dp))
        TermText("theme: terminal-green (fixed)", color = Term.dim)
        if (confirm) {
            Spacer(Modifier.height(12.dp))
            TermText("rotate identity? this destroys your current onion.", color = Term.amber)
            Row {
                TermButton("cancel", { confirm = false })
                Spacer(Modifier.width(12.dp))
                TermButton("confirm", {
                    confirm = false; note = "rotating…"
                    scope.launch {
                        val e = withContext(Dispatchers.IO) { runCatching { Mobile.rotateIdentity() }.exceptionOrNull() }
                        note = e?.message?.let { "error: $it" } ?: "rotated — new onion active"
                    }
                })
            }
        }
        if (note.isNotEmpty()) TermText(note, color = Term.dim)
    }
}
```

> NOTE: "clear conversation" lives in the chat screen scope in a later iteration; Settings exposes rotate + about per spec. `Mobile.clearConversation` exists for future use.

- [ ] **Step 2: Build + install + verify** (Task 9 commands); open Settings, confirm rotate shows confirm gate (do not actually rotate during this check unless you want a new onion).

- [ ] **Step 3: Commit**

```bash
git add app/src/main/java/com/terminalphone/chat/ui/Settings.kt
git commit -m "ui: settings screen (rotate identity, about)"
```

---

## Task 14: Voice record shell

**Files:**
- Create: `app/src/main/java/com/terminalphone/chat/ui/VoiceRecord.kt`

**Interfaces:**
- Produces: `@Composable VoiceRecordScreen(nav: Navigator)`

- [ ] **Step 1: Create VoiceRecord.kt**

```kotlin
package com.terminalphone.chat.ui

import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.delay

@Composable
fun VoiceRecordScreen(nav: Navigator) {
    var secs by remember { mutableStateOf(0) }
    LaunchedEffect(Unit) { while (true) { delay(1000); secs++ } }
    TermScaffold {
        TermText("< back", modifier = Modifier.clickableBack(nav))
        SectionHeader("voice note")
        TermText("● recording   %d:%02d".format(secs / 60, secs % 60), color = Term.red)
        TermText("▁▃▅▇▅▃▁▃▅", color = Term.dim)
        Spacer(Modifier.height(16.dp))
        Row {
            TermButton("cancel", { nav.back() })
            Spacer(Modifier.width(12.dp))
            TermButton("send", { /* no transmit yet */ })
        }
        Spacer(Modifier.height(12.dp))
        TermText("voice notes — coming in Phase 4", color = Term.amber)
    }
}
```

- [ ] **Step 2: Build + install + verify** (Task 9 commands); open chat → `🎤`, confirm timer + Phase-4 banner.

- [ ] **Step 3: Commit**

```bash
git add app/src/main/java/com/terminalphone/chat/ui/VoiceRecord.kt
git commit -m "ui: voice record shell (Phase 4 placeholder)"
```

---

## Task 15: Image attach + viewer shells

**Files:**
- Create: `app/src/main/java/com/terminalphone/chat/ui/ImageAttach.kt`
- Create: `app/src/main/java/com/terminalphone/chat/ui/ImageViewer.kt`

**Interfaces:**
- Produces:
  - `@Composable ImageAttachScreen(nav: Navigator, onion: String)`
  - `@Composable ImageViewerScreen(nav: Navigator, msgId: String)`

- [ ] **Step 1: Create ImageAttach.kt**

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

@Composable
fun ImageAttachScreen(nav: Navigator, onion: String) {
    var picked by remember { mutableStateOf<Uri?>(null) }
    val picker = rememberLauncherForActivityResult(ActivityResultContracts.GetContent()) { picked = it }
    TermScaffold {
        TermText("< back", modifier = Modifier.clickableBack(nav))
        SectionHeader("image")
        TermButton("pick from gallery", { picker.launch("image/*") })
        Spacer(Modifier.height(12.dp))
        picked?.let {
            Image(rememberAsyncImagePainter(it), contentDescription = "preview", modifier = Modifier.size(220.dp))
        }
        Spacer(Modifier.height(12.dp))
        Row {
            TermButton("cancel", { nav.back() })
            Spacer(Modifier.width(12.dp))
            TermButton("send", { /* no transmit yet */ })
        }
        Spacer(Modifier.height(12.dp))
        TermText("images — coming in Phase 5", color = Term.amber)
    }
}
```

> NOTE: This uses Coil for image preview. Add to `app/build.gradle.kts` dependencies:
> `implementation("io.coil-kt:coil-compose:2.7.0")`

- [ ] **Step 2: Create ImageViewer.kt**

```kotlin
package com.terminalphone.chat.ui

import androidx.compose.foundation.layout.*
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp

@Composable
fun ImageViewerScreen(nav: Navigator, msgId: String) {
    TermScaffold {
        TermText("< back", modifier = Modifier.clickableBack(nav))
        SectionHeader("image")
        Spacer(Modifier.height(12.dp))
        TermText("image viewer — coming in Phase 5", color = Term.amber)
        TermText("msg: $msgId", color = Term.dim)
    }
}
```

- [ ] **Step 3: Build + install + verify**

Add the Coil dependency (Step 1 NOTE), then build/install (Task 9 commands). Open chat → `📎`, confirm gallery picker opens, preview renders, Phase-5 banner shows.

- [ ] **Step 4: Commit**

```bash
git add app/build.gradle.kts \
        app/src/main/java/com/terminalphone/chat/ui/ImageAttach.kt \
        app/src/main/java/com/terminalphone/chat/ui/ImageViewer.kt
git commit -m "ui: image attach + viewer shells (Phase 5 placeholder)"
```

---

## Task 16: End-to-end re-verification on the terminal UI

**Files:** none (verification only)

- [ ] **Step 1: Two-device messaging on the new UI**

With both 4 KB emulators running (recreate `tp_4k_b` / `emulator-5558` if needed), install the APK on both, provision contacts, and run the happy path through the terminal UI:
```bash
adb -s emulator-5556 install -r app/build/outputs/apk/debug/app-debug.apk
adb -s emulator-5558 install -r app/build/outputs/apk/debug/app-debug.apk
```
Send A→B, confirm B's terminal chat shows `← message` + notification; reply B→A, confirm A shows it. Screenshot both.

- [ ] **Step 2: Commit any fixes; tag the milestone**

```bash
git commit --allow-empty -m "verify: terminal UI two-device messaging end-to-end"
```

---

## Self-Review Notes

- **Spec coverage:** Boot(1)→Task7; Home(2)→8; Chat(3)→9; AddContact(4)→10; Identity/QR(5)→11; About(6)→12; Settings(7)→13; Voice(8/9)→14; Image(10/11)→15. Design system→Task5; nav→Task6; nickname/unread/rotate/clear core APIs→Tasks1-3; rebind→Task4; deferred work captured in spec.
- **Nicknames:** stored via `SetDisplayName`; surfaced in `Contact.label`. A dedicated "set nickname" UI control is a small follow-up (long-press a conversation) — `Mobile.SetNickname` exists; not blocking the happy path.
- **Type consistency:** `Contacts()` JSON keys (`onion,nickname,last_body,last_dir,last_ts,unread`) match `ConvSummary` json tags and `Repo.contacts()` parsing.
- **Placeholder scan:** media "coming in Phase N" banners are intended product copy, not plan placeholders.
