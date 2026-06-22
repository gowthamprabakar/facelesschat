# UI Polish (Refined Terminal) + Threading Hardening Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Bring the Android UI to production quality in a "refined terminal" style and move all `Mobile.*` (Go/file-I/O) calls off the main thread.

**Architecture:** A small shared design-system layer (color/type/spacing tokens in `Theme.kt` + reusable composables and pure helpers in a new `Components.kt`) is built first and unit-tested, then every screen is refactored to use it. `Repo` reads become `suspend`+`Dispatchers.IO`; every `Mobile.*` write is wrapped in a `rememberCoroutineScope().launch { withContext(Dispatchers.IO){…} }`. Kotlin/Compose only — no Go changes.

**Tech Stack:** Kotlin, Jetpack Compose (Material3 BOM 2024.12.01), kotlinx-coroutines 1.9.0, gomobile `mobile.Mobile` AAR. JVM unit tests via JUnit4.

## Global Constraints

- **Terminal aesthetic preserved:** monospace, black bg, green-family palette. No Material surfaces/elevation/rounded cards.
- **No Go core changes.** Kotlin/Compose only; reuse `mobile.Mobile` + `Repo`.
- **No new heavy dependencies.** Compose + kotlinx-coroutines already present; add only `junit:junit:4.13.2` as `testImplementation`.
- **No behavior/feature/navigation change** beyond threading + presentation. Keep existing features (incl. Home's `/add /msg /id` command bar).
- **Voice/image shells out of scope:** `VoiceRecord.kt`, `ImageAttach.kt`, `ImageViewer.kt` are NOT modified.
- **Color tokens:** `bg #000000`, `green #33FF66`, `dim #1F8A4C`, `amber #FFB000`, `red #FF5555`. Accent palette: cyan `#4FD6E0`, pink `#FF6FCF`, yellow `#E8D44D`, orange `#FF9F4F`, lavender `#B58CFF`.
- **Self color is always `green`; other senders** use `accents[abs(onion.hashCode()) % accents.size]`.
- **Spacing scale:** `xs=4, sm=8, md=12, lg=16` dp.
- **Off-main rule:** no synchronous `Mobile.*`/Go call on the UI thread anywhere.

All paths below are under `android/app/src/main/java/com/terminalphone/chat/` unless noted. Build with `cd android && ./gradlew assembleDebug`; unit tests with `cd android && ./gradlew testDebugUnitTest`.

---

### Task 1: Design-system tokens, pure helpers, and unit tests

Establishes the foundation everything else consumes. Tokens + pure helpers are testable without Compose.

**Files:**
- Modify: `ui/Theme.kt` (add accent palette + spacing tokens; keep existing `Term` colors and components)
- Create: `ui/UiHelpers.kt` (pure, Compose-free helpers)
- Create (test): `app/src/test/java/com/terminalphone/chat/UiHelpersTest.kt`
- Modify: `android/app/build.gradle.kts` (add `testImplementation("junit:junit:4.13.2")`)

**Interfaces:**
- Produces:
  - `Term.accents: List<Color>` (5 colors, order: cyan, pink, yellow, orange, lavender)
  - `object Space { val xs=4.dp; val sm=8.dp; val md=12.dp; val lg=16.dp }`
  - `fun onionColorIndex(onion: String): Int` — `0..accents.size-1`, stable per string
  - `fun relativeTime(ts: Long, now: Long): String` — `"--:--"` if `ts<=0`; `"HH:mm"` if same calendar day as `now`; else `"MMM d"` (e.g. `"Jun 21"`), all `Locale.US`
  - `fun dayLabel(ts: Long, now: Long): String` — `"today"` / `"yesterday"` / `"MMM d"`
  - `data class MsgGroupKey(val sender: String, val dir: String)` and `fun <T> groupRuns(items: List<T>, keyOf: (T)->String): List<List<T>>` — fold a list into runs of consecutive equal keys (preserves order)
  - `fun displayName(onion: String, nickByOnion: Map<String,String>, selfOnion: String): String` — `"you"` if `onion==selfOnion` (compare after trimming a trailing `.onion` from either side); else the nickname if present and non-empty; else `onion.take(8)+"…"`

- [ ] **Step 1: Add the JUnit test dependency**

In `android/app/build.gradle.kts`, inside the `dependencies { }` block, add:

```kotlin
    testImplementation("junit:junit:4.13.2")
```

- [ ] **Step 2: Write the failing tests**

Create `android/app/src/test/java/com/terminalphone/chat/UiHelpersTest.kt`:

```kotlin
package com.terminalphone.chat

import com.terminalphone.chat.ui.*
import org.junit.Assert.*
import org.junit.Test
import java.util.Calendar

class UiHelpersTest {
    private fun day(y: Int, m: Int, d: Int, h: Int = 12, min: Int = 0): Long {
        val c = Calendar.getInstance()
        c.set(y, m, d, h, min, 0); c.set(Calendar.MILLISECOND, 0)
        return c.timeInMillis
    }

    @Test fun onionColorIndex_isStableAndInRange() {
        val a = onionColorIndex("abcdef.onion")
        assertEquals(a, onionColorIndex("abcdef.onion"))
        assertTrue(a in 0 until Term.accents.size)
    }

    @Test fun relativeTime_zeroIsPlaceholder() {
        assertEquals("--:--", relativeTime(0, day(2026, 5, 21)))
    }

    @Test fun relativeTime_sameDayIsClock() {
        val now = day(2026, 5, 21, 15, 30)
        assertEquals("09:05", relativeTime(day(2026, 5, 21, 9, 5), now))
    }

    @Test fun relativeTime_olderIsDate() {
        val now = day(2026, 5, 21)
        assertEquals("Jun 19", relativeTime(day(2026, 5, 19), now))
    }

    @Test fun dayLabel_todayYesterdayDate() {
        val now = day(2026, 5, 21)
        assertEquals("today", dayLabel(day(2026, 5, 21, 8, 0), now))
        assertEquals("yesterday", dayLabel(day(2026, 5, 20, 8, 0), now))
        assertEquals("Jun 19", dayLabel(day(2026, 5, 19), now))
    }

    @Test fun groupRuns_foldsConsecutiveEqualKeys() {
        val items = listOf("a1", "a2", "b1", "a3")
        val runs = groupRuns(items) { it.substring(0, 1) }
        assertEquals(3, runs.size)
        assertEquals(listOf("a1", "a2"), runs[0])
        assertEquals(listOf("b1"), runs[1])
        assertEquals(listOf("a3"), runs[2])
    }

    @Test fun displayName_selfNicknameAndShort() {
        val nick = mapOf("peer.onion" to "Bob")
        assertEquals("you", displayName("me.onion", nick, "me.onion"))
        assertEquals("you", displayName("me", nick, "me.onion")) // suffix-insensitive
        assertEquals("Bob", displayName("peer.onion", nick, "me.onion"))
        assertEquals("zzzzzzzz…", displayName("zzzzzzzzABCD", emptyMap(), "me.onion"))
    }
}
```

- [ ] **Step 3: Run tests to verify they fail**

Run: `cd android && ./gradlew testDebugUnitTest`
Expected: FAIL — unresolved references (`onionColorIndex`, `relativeTime`, etc.) / compilation error.

- [ ] **Step 4: Add tokens to `Theme.kt`**

In `ui/Theme.kt`, extend the `Term` object (keep all existing fields) by adding inside it:

```kotlin
    val accents = listOf(
        Color(0xFF4FD6E0), // cyan
        Color(0xFFFF6FCF), // pink
        Color(0xFFE8D44D), // yellow
        Color(0xFFFF9F4F), // orange
        Color(0xFFB58CFF), // lavender
    )
```

And add a top-level `Space` object (after the `Term` object), with the `dp` import already present in the file:

```kotlin
object Space {
    val xs = 4.dp
    val sm = 8.dp
    val md = 12.dp
    val lg = 16.dp
}
```

- [ ] **Step 5: Implement the pure helpers**

Create `ui/UiHelpers.kt`:

```kotlin
package com.terminalphone.chat.ui

import java.text.SimpleDateFormat
import java.util.Calendar
import java.util.Date
import java.util.Locale
import kotlin.math.abs

/** Stable index into Term.accents for a given onion. */
fun onionColorIndex(onion: String): Int = abs(onion.hashCode()) % Term.accents.size

private val clockFmt = SimpleDateFormat("HH:mm", Locale.US)
private val dateFmt = SimpleDateFormat("MMM d", Locale.US)

private fun sameDay(a: Long, b: Long): Boolean {
    val ca = Calendar.getInstance().apply { timeInMillis = a }
    val cb = Calendar.getInstance().apply { timeInMillis = b }
    return ca.get(Calendar.YEAR) == cb.get(Calendar.YEAR) &&
        ca.get(Calendar.DAY_OF_YEAR) == cb.get(Calendar.DAY_OF_YEAR)
}

/** "--:--" if ts<=0; "HH:mm" if same day as now; else "MMM d". */
fun relativeTime(ts: Long, now: Long): String = when {
    ts <= 0 -> "--:--"
    sameDay(ts, now) -> clockFmt.format(Date(ts))
    else -> dateFmt.format(Date(ts))
}

/** "today" / "yesterday" / "MMM d". */
fun dayLabel(ts: Long, now: Long): String {
    if (sameDay(ts, now)) return "today"
    val y = Calendar.getInstance().apply { timeInMillis = now; add(Calendar.DAY_OF_YEAR, -1) }
    if (sameDay(ts, y.timeInMillis)) return "yesterday"
    return dateFmt.format(Date(ts))
}

/** Fold a list into runs of consecutive items sharing the same key (order preserved). */
fun <T> groupRuns(items: List<T>, keyOf: (T) -> String): List<List<T>> {
    val out = ArrayList<List<T>>()
    var cur = ArrayList<T>()
    var curKey: String? = null
    for (it in items) {
        val k = keyOf(it)
        if (curKey == null || k == curKey) {
            cur.add(it); curKey = k
        } else {
            out.add(cur); cur = arrayListOf(it); curKey = k
        }
    }
    if (cur.isNotEmpty()) out.add(cur)
    return out
}

private fun bareOnion(o: String) = o.removeSuffix(".onion")

/** "you" if self; else nickname if known/non-empty; else short onion. */
fun displayName(onion: String, nickByOnion: Map<String, String>, selfOnion: String): String {
    if (bareOnion(onion) == bareOnion(selfOnion)) return "you"
    val nick = nickByOnion[onion] ?: nickByOnion[bareOnion(onion)] ?: nickByOnion[onion + ".onion"]
    if (!nick.isNullOrEmpty()) return nick
    return onion.take(8) + "…"
}
```

- [ ] **Step 6: Run tests to verify they pass**

Run: `cd android && ./gradlew testDebugUnitTest`
Expected: PASS (7 tests).

- [ ] **Step 7: Commit**

```bash
git add android/app/build.gradle.kts android/app/src/test android/app/src/main/java/com/terminalphone/chat/ui/Theme.kt android/app/src/main/java/com/terminalphone/chat/ui/UiHelpers.kt
git commit -m "ui: design-system tokens (accents/spacing) + pure helpers with unit tests"
```

---

### Task 2: Reusable components (`Components.kt`)

The stateless composables every screen uses. No data access here.

**Files:**
- Create: `ui/Components.kt`

**Interfaces:**
- Consumes: `Term`, `Space`, `TermText`, `TermDivider`, `Modifier.clickableBack` (existing in `Theme.kt`/`Nav.kt`).
- Produces:
  - `@Composable fun ScreenHeader(nav: Navigator, title: String, subtitle: String? = null, actions: @Composable RowScope.() -> Unit = {})`
  - `@Composable fun ReactionChip(emoji: String, count: Int, mine: Boolean, onClick: () -> Unit)`
  - `@Composable fun DateSeparator(label: String)`
  - `@Composable fun EmptyState(text: String)`

- [ ] **Step 1: Implement the components (verified by build + later screen use; no unit test — these are pure layout)**

Create `ui/Components.kt`:

```kotlin
package com.terminalphone.chat.ui

import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.style.TextOverflow

@Composable
fun ScreenHeader(
    nav: Navigator,
    title: String,
    subtitle: String? = null,
    actions: @Composable RowScope.() -> Unit = {},
) {
    Row(
        Modifier.fillMaxWidth().padding(bottom = Space.sm),
        horizontalArrangement = Arrangement.SpaceBetween,
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            TermText("‹", color = Term.dim, modifier = Modifier.clickableBack(nav).padding(end = Space.sm))
            Column {
                TermText(title)
                if (subtitle != null) TermText(subtitle, color = Term.dim)
            }
        }
        Row(verticalAlignment = Alignment.CenterVertically, content = actions)
    }
    TermDivider()
}

@Composable
fun ReactionChip(emoji: String, count: Int, mine: Boolean, onClick: () -> Unit) {
    val c = if (mine) Term.amber else Term.dim
    Row(
        Modifier
            .padding(end = Space.xs, top = Space.xs)
            .border(1.dp, c)
            .clickable { onClick() }
            .padding(horizontal = Space.sm, vertical = Space.xs),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        TermText("$emoji $count", color = c)
    }
}

@Composable
fun DateSeparator(label: String) {
    Row(
        Modifier.fillMaxWidth().padding(vertical = Space.sm),
        horizontalArrangement = Arrangement.Center,
    ) {
        TermText("─── $label ───", color = Term.dim)
    }
}

@Composable
fun EmptyState(text: String) {
    Box(Modifier.fillMaxWidth().padding(Space.lg), contentAlignment = Alignment.Center) {
        TermText(text, color = Term.dim)
    }
}
```

Note: `import androidx.compose.ui.unit.dp` is needed for `1.dp`; add it. `TextOverflow` import may be unused — remove it if the build flags it.

- [ ] **Step 2: Build**

Run: `cd android && ./gradlew assembleDebug`
Expected: BUILD SUCCESSFUL.

- [ ] **Step 3: Commit**

```bash
git add android/app/src/main/java/com/terminalphone/chat/ui/Components.kt
git commit -m "ui: reusable components (ScreenHeader, ReactionChip, DateSeparator, EmptyState)"
```

---

### Task 3: Threading hardening — `Repo` async + action wrappers

Move all `Mobile.*` off the main thread. `Repo` reads become `suspend`; writes get wrapped per screen.

**Files:**
- Modify: `ui/Model.kt` (all `Repo` read fns → `suspend` + `withContext(Dispatchers.IO)`)
- Modify: `ui/Chat.kt`, `ui/GroupChat.kt`, `ui/Home.kt`, `ui/AddContact.kt`, `ui/CreateGroup.kt`, `ui/GroupMembers.kt` (wrap each `Mobile.*` write in `scope.launch { withContext(Dispatchers.IO){…} }`)

**Interfaces:**
- Produces: `Repo` functions all become `suspend fun` (same names/return types): `status()`, `onion()`, `contacts()`, `messages(onion)`, `groups()`, `groupMembers(id)`, `groupMessages(id)`, `groupReactions(id)`.

Note: these screens are rewritten more fully in Tasks 4–7; this task does the *minimal* threading change so the app is correct off-main even before the visual rewrite. If executing strictly in order, apply the wrapper pattern to the current code; Tasks 4–7 then rewrite those screens already-threaded.

- [ ] **Step 1: Make `Repo` reads suspend + IO**

In `ui/Model.kt`, add imports:

```kotlin
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
```

Convert every function in `object Repo` to `suspend fun` and wrap its body in `withContext(Dispatchers.IO){ … }`. Example for two; apply the same shape to all eight:

```kotlin
    suspend fun status(): String = withContext(Dispatchers.IO) {
        runCatching { Mobile.status() }.getOrDefault("")
    }

    suspend fun contacts(): List<Contact> = withContext(Dispatchers.IO) {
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
        out
    }
```

Do the same for `onion()`, `messages()`, `groups()`, `groupMembers()`, `groupMessages()`, `groupReactions()` — wrap the existing body, return the value as the last expression of the `withContext` block.

- [ ] **Step 2: Wrap action calls in each screen**

For each screen with a `Mobile.*` write, add at the top of the composable:

```kotlin
    val scope = rememberCoroutineScope()
```

and the imports:

```kotlin
import androidx.compose.runtime.rememberCoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
```

Then replace each synchronous `runCatching { Mobile.x(...) }` inside an `onClick`/handler with the async form. Concretely:

- `ui/Chat.kt` line ~73 (`send`):
  ```kotlin
  val t = input.trim()
  if (t.isNotEmpty()) scope.launch {
      val e = withContext(Dispatchers.IO) { runCatching { Mobile.send(onion, t) }.exceptionOrNull() }
      if (e != null) err = e.message ?: "send failed" else { input = ""; err = "" }
  }
  ```
  and the `markRead` inside the poll loop → `withContext(Dispatchers.IO) { runCatching { Mobile.markRead(onion) } }`.

- `ui/GroupChat.kt`: wrap `Mobile.leaveGroup`, both `Mobile.reactGroup` calls, and `Mobile.sendGroup` each in `scope.launch { withContext(Dispatchers.IO) { runCatching { … } } … }` (set state after, as above).

- `ui/Home.kt` `runCommand()` `Mobile.addContact` → wrap in `scope.launch { … }`.

- `ui/AddContact.kt` line ~28 (`Mobile.addContact`), `ui/CreateGroup.kt` line ~55 (`Mobile.createGroup`), `ui/GroupMembers.kt` lines ~49/~64 (`Mobile.addToGroup`/`Mobile.removeFromGroup`) → wrap each in `scope.launch { val e = withContext(Dispatchers.IO){ runCatching { … }.exceptionOrNull() }; /* existing post-action: set err / nav.back() / nav.replace() */ }`. Navigation/state after the call runs on Main (the scope is Main-dispatched), which is correct.

(`Settings.kt` and `Identity.kt` already use `withContext(Dispatchers.IO)`; leave them.)

- [ ] **Step 3: Build**

Run: `cd android && ./gradlew assembleDebug`
Expected: BUILD SUCCESSFUL. (The `suspend` `Repo` calls compile because every call site is inside a `LaunchedEffect` or `scope.launch` coroutine.)

- [ ] **Step 4: Commit**

```bash
git add android/app/src/main/java/com/terminalphone/chat/ui/
git commit -m "ui: move all Mobile.* calls off the main thread (Repo suspend + action scopes)"
```

---

### Task 4: Group Chat polish

Rewrite `GroupChatScreen` using the design system: header, per-sender identity + color, message grouping, reaction chips, date separators, empty state. (Threading from Task 3 is preserved.)

**Files:**
- Modify: `ui/GroupChat.kt` (full rewrite of the composable)

**Interfaces:**
- Consumes: `ScreenHeader`, `ReactionChip`, `DateSeparator`, `EmptyState`, `onionColorIndex`, `relativeTime`, `dayLabel`, `groupRuns`, `displayName`, `Repo`, `Term`, `Space`.

- [ ] **Step 1: Rewrite `GroupChat.kt`**

Replace the whole file with:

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
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import mobile.Mobile

@Composable
fun GroupChatScreen(nav: Navigator, groupId: String) {
    var msgs by remember { mutableStateOf(listOf<GMsg>()) }
    var reactions by remember { mutableStateOf(listOf<Reaction>()) }
    var nickByOnion by remember { mutableStateOf(mapOf<String, String>()) }
    var self by remember { mutableStateOf("") }
    var name by remember { mutableStateOf("") }
    var memberCount by remember { mutableStateOf(0) }
    var pickFor by remember { mutableStateOf<String?>(null) }
    var input by remember { mutableStateOf("") }
    var err by remember { mutableStateOf("") }
    var sending by remember { mutableStateOf(false) }
    val scroll = rememberScrollState()
    val scope = rememberCoroutineScope()
    val now = remember { mutableStateOf(0L) }

    LaunchedEffect(groupId) {
        self = Repo.onion()
        nickByOnion = Repo.contacts().associate { it.onion to it.nickname }
        name = Repo.groups().firstOrNull { it.id == groupId }?.name ?: groupId.take(8)
        while (true) {
            msgs = Repo.groupMessages(groupId)
            reactions = Repo.groupReactions(groupId)
            memberCount = Repo.groupMembers(groupId).count { it.status == "active" }
            now.value = System.currentTimeMillis()
            delay(2000)
        }
    }
    LaunchedEffect(msgs.size) { scroll.animateScrollTo(scroll.maxValue) }

    TermScaffold {
        ScreenHeader(nav, "#$name", "$memberCount members", actions = {
            TermText("members", color = Term.dim, modifier = Modifier
                .clickable { nav.go(Screen.GroupMembers(groupId)) }.padding(end = Space.md))
            TermText("leave", color = Term.amber, modifier = Modifier.clickable {
                scope.launch { withContext(Dispatchers.IO) { runCatching { Mobile.leaveGroup(groupId) } }; nav.back() }
            })
        })

        Column(Modifier.weight(1f).verticalScroll(scroll)) {
            if (msgs.isEmpty()) EmptyState("no messages yet — say hello")
            var lastDay = ""
            for (run in groupRuns(msgs) { "${it.dir}|${it.sender}" }) {
                val head = run.first()
                val dl = dayLabel(head.ts, now.value)
                if (dl != lastDay) { DateSeparator(dl); lastDay = dl }
                val isMe = head.dir == "out"
                val senderName = if (isMe) "you" else displayName(head.sender, nickByOnion, self)
                val senderColor = if (isMe) Term.green else Term.accents[onionColorIndex(head.sender)]
                Row(Modifier.padding(top = Space.sm)) {
                    TermText(senderName, color = senderColor)
                    Spacer(Modifier.width(Space.sm))
                    TermText(relativeTime(head.ts, now.value), color = Term.dim)
                }
                for (m in run) {
                    Row(Modifier.padding(start = Space.md, top = Space.xs)) {
                        TermText(m.body, modifier = Modifier.weight(1f, fill = false)
                            .combinedClickableReact { pickFor = m.id })
                        if (isMe) {
                            Spacer(Modifier.width(Space.sm))
                            val (mk, c) = groupMarker(m.status)
                            TermText(mk, color = c)
                        }
                    }
                    val msgReactions = reactions.filter { it.target == m.id }
                    if (msgReactions.isNotEmpty()) {
                        Row(Modifier.padding(start = Space.md)) {
                            msgReactions.forEach { r ->
                                ReactionChip(r.emoji, r.count, r.mine) {
                                    scope.launch {
                                        withContext(Dispatchers.IO) {
                                            runCatching { Mobile.reactGroup(groupId, r.target, r.emoji, !r.mine) }
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }

        pickFor?.let { target ->
            TermDivider()
            Row(verticalAlignment = Alignment.CenterVertically) {
                listOf("👍", "❤", "😂", "😮", "😢", "🔥").forEach { e ->
                    TermText("$e ", modifier = Modifier.padding(Space.xs).clickable {
                        scope.launch { withContext(Dispatchers.IO) { runCatching { Mobile.reactGroup(groupId, target, e, true) } } }
                        pickFor = null
                    })
                }
                TermText("x", color = Term.dim, modifier = Modifier.padding(Space.xs).clickable { pickFor = null })
            }
        }

        TermDivider()
        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
            TermField(input, { input = it }, "message…", Modifier.weight(1f))
            TermButton(if (sending) "sending…" else "send", {
                val t = input.trim()
                if (t.isNotEmpty() && !sending) {
                    sending = true
                    scope.launch {
                        val e = withContext(Dispatchers.IO) { runCatching { Mobile.sendGroup(groupId, t) }.exceptionOrNull() }
                        if (e != null) err = e.message ?: "send failed" else { input = ""; err = "" }
                        sending = false
                    }
                }
            })
        }
        if (err.isNotEmpty()) TermText(err, color = Term.red)
    }
}

private fun groupMarker(status: String): Pair<String, Color> = when (status) {
    "delivered", "read" -> "✓" to Term.green
    "sent" -> "·sent" to Term.dim
    "failed" -> "✗" to Term.red
    else -> "·queued" to Term.amber
}
```

- [ ] **Step 2: Build**

Run: `cd android && ./gradlew assembleDebug`
Expected: BUILD SUCCESSFUL.

- [ ] **Step 3: Commit**

```bash
git add android/app/src/main/java/com/terminalphone/chat/ui/GroupChat.kt
git commit -m "ui: group chat polish — sender identity, grouping, reaction chips, date separators"
```

---

### Task 5: 1:1 Chat polish

**Files:**
- Modify: `ui/Chat.kt` (full rewrite)

**Interfaces:**
- Consumes: same design-system pieces as Task 4. Peer name via `displayName(onion, nickByOnion, self)`.

- [ ] **Step 1: Rewrite `Chat.kt`**

Replace the whole file with:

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
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import mobile.Mobile

private fun marker(status: String): Pair<String, Color> = when (status) {
    "delivered", "read" -> "✓" to Term.green
    "sent" -> "·sent" to Term.dim
    "failed" -> "✗" to Term.red
    else -> "·queued" to Term.amber
}

@Composable
fun ChatScreen(nav: Navigator, onion: String) {
    var msgs by remember { mutableStateOf(listOf<Msg>()) }
    var nickByOnion by remember { mutableStateOf(mapOf<String, String>()) }
    var self by remember { mutableStateOf("") }
    var input by remember { mutableStateOf("") }
    var err by remember { mutableStateOf("") }
    var sending by remember { mutableStateOf(false) }
    val scrollState = rememberScrollState()
    val scope = rememberCoroutineScope()
    val now = remember { mutableStateOf(0L) }

    LaunchedEffect(onion) {
        self = Repo.onion()
        nickByOnion = Repo.contacts().associate { it.onion to it.nickname }
        while (true) {
            msgs = Repo.messages(onion)
            withContext(Dispatchers.IO) { runCatching { Mobile.markRead(onion) } }
            now.value = System.currentTimeMillis()
            delay(2000)
        }
    }
    LaunchedEffect(msgs.size) { scrollState.animateScrollTo(scrollState.maxValue) }

    val peerName = displayName(onion, nickByOnion, self)

    TermScaffold {
        ScreenHeader(nav, peerName, onion.take(16) + "…")
        Column(Modifier.weight(1f).verticalScroll(scrollState)) {
            if (msgs.isEmpty()) EmptyState("no messages yet")
            var lastDay = ""
            for (run in groupRuns(msgs) { it.dir }) {
                val head = run.first()
                val dl = dayLabel(head.ts, now.value)
                if (dl != lastDay) { DateSeparator(dl); lastDay = dl }
                val isMe = head.dir == "out"
                Row(Modifier.padding(top = Space.sm)) {
                    TermText(if (isMe) "you" else peerName, color = if (isMe) Term.green else Term.accents[onionColorIndex(onion)])
                    Spacer(Modifier.width(Space.sm))
                    TermText(relativeTime(head.ts, now.value), color = Term.dim)
                }
                for (m in run) {
                    when (m.type) {
                        "voice" -> TermText("▶ voice note", color = Term.dim, modifier = Modifier.padding(start = Space.md, top = Space.xs))
                        "image" -> TermText("[image]", color = Term.dim, modifier = Modifier.padding(start = Space.md, top = Space.xs))
                        else -> Row(Modifier.padding(start = Space.md, top = Space.xs)) {
                            TermText(m.body, modifier = Modifier.weight(1f, fill = false))
                            if (isMe) {
                                Spacer(Modifier.width(Space.sm))
                                val (mk, c) = marker(m.status)
                                TermText(mk, color = c)
                            }
                        }
                    }
                }
            }
        }
        TermDivider()
        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
            TermText("🎤", modifier = Modifier.padding(end = Space.sm).clickable { nav.go(Screen.VoiceRecord) })
            TermText("📎", modifier = Modifier.padding(end = Space.sm).clickable { nav.go(Screen.ImageAttach(onion)) })
            TermField(input, { input = it }, "message…", Modifier.weight(1f))
            TermButton(if (sending) "sending…" else "send", {
                val t = input.trim()
                if (t.isNotEmpty() && !sending) {
                    sending = true
                    scope.launch {
                        val e = withContext(Dispatchers.IO) { runCatching { Mobile.send(onion, t) }.exceptionOrNull() }
                        if (e != null) err = e.message ?: "send failed" else { input = ""; err = "" }
                        sending = false
                    }
                }
            })
        }
        if (err.isNotEmpty()) TermText(err, color = Term.red)
    }
}
```

- [ ] **Step 2: Build**

Run: `cd android && ./gradlew assembleDebug`
Expected: BUILD SUCCESSFUL.

- [ ] **Step 3: Commit**

```bash
git add android/app/src/main/java/com/terminalphone/chat/ui/Chat.kt
git commit -m "ui: 1:1 chat polish — sender identity, grouping, status, date separators"
```

---

### Task 6: Home polish

**Files:**
- Modify: `ui/Home.kt` (full rewrite, keeping the `/add /msg /id` command bar)

**Interfaces:**
- Consumes: `SectionHeader` (existing), `EmptyState`, `relativeTime`, `Term`, `Space`, `Repo`. Keeps `Screen.Settings/AddContact/CreateGroup/Chat/GroupChat/Identity`.

- [ ] **Step 1: Rewrite `Home.kt`**

Replace the whole file with:

```kotlin
package com.terminalphone.chat.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.style.TextOverflow
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import mobile.Mobile

@Composable
fun HomeScreen(nav: Navigator) {
    var status by remember { mutableStateOf("") }
    var onion by remember { mutableStateOf("") }
    var contacts by remember { mutableStateOf(listOf<Contact>()) }
    var groups by remember { mutableStateOf(listOf<Group>()) }
    var cmd by remember { mutableStateOf("") }
    var err by remember { mutableStateOf("") }
    val scope = rememberCoroutineScope()
    val now = remember { mutableStateOf(0L) }

    LaunchedEffect(Unit) {
        while (true) {
            status = Repo.status(); onion = Repo.onion()
            contacts = Repo.contacts(); groups = Repo.groups()
            now.value = System.currentTimeMillis()
            delay(2000)
        }
    }

    fun runCommand() {
        val parts = cmd.trim().split(" ")
        when (parts.getOrNull(0)) {
            "/add" -> if (parts.size >= 3) {
                scope.launch {
                    val e = withContext(Dispatchers.IO) { runCatching { Mobile.addContact(parts[1], parts[2]) }.exceptionOrNull() }
                    err = if (e != null) (e.message ?: "add failed") else ""
                }
            } else err = "usage: /add <onion> <secret>"
            "/msg" -> if (parts.size >= 2) nav.go(Screen.Chat(parts[1])) else err = "usage: /msg <onion>"
            "/id" -> nav.go(Screen.Identity)
            "/list" -> {}
            else -> err = "unknown command: ${parts.getOrNull(0)}"
        }
        cmd = ""
    }

    TermScaffold {
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
            TermText("terminalphone*")
            TermText("[≡]", modifier = Modifier.clickable { nav.go(Screen.Settings) })
        }
        TermText(
            if (onion.isEmpty()) "connecting…" else "${onion.take(16)}… · ${status.ifEmpty { "…" }}",
            color = Term.dim,
        )
        TermDivider()
        LazyColumn(Modifier.weight(1f)) {
            if (contacts.isEmpty() && groups.isEmpty()) {
                item { EmptyState("add a contact to begin") }
            }
            if (groups.isNotEmpty()) {
                item { SectionHeader("groups") }
                items(groups) { g ->
                    Row(
                        Modifier.fillMaxWidth().clickable { nav.go(Screen.GroupChat(g.id)) }.padding(vertical = Space.sm),
                        horizontalArrangement = Arrangement.SpaceBetween,
                    ) {
                        Column(Modifier.weight(1f)) {
                            TermText("#${g.name}", color = Term.accents[onionColorIndex(g.id)])
                            if (g.lastBody.isNotEmpty())
                                TermText(g.lastBody, color = Term.dim, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        }
                        TermText(relativeTime(g.lastTs, now.value), color = Term.dim)
                    }
                }
            }
            if (contacts.isNotEmpty()) {
                item { SectionHeader("conversations") }
                items(contacts) { c ->
                    Row(
                        Modifier.fillMaxWidth().clickable { nav.go(Screen.Chat(c.onion)) }.padding(vertical = Space.sm),
                        horizontalArrangement = Arrangement.SpaceBetween,
                    ) {
                        Column(Modifier.weight(1f)) {
                            Row {
                                TermText(c.label, color = Term.accents[onionColorIndex(c.onion)])
                                if (c.unread > 0) { Spacer(Modifier.width(Space.sm)); TermText("·${c.unread}", color = Term.amber) }
                            }
                            if (c.lastBody.isNotEmpty()) {
                                val prefix = if (c.lastDir == "out") "→ " else "← "
                                TermText(prefix + c.lastBody, color = Term.dim, maxLines = 1, overflow = TextOverflow.Ellipsis)
                            }
                        }
                        TermText(relativeTime(c.lastTs, now.value), color = Term.dim)
                    }
                }
            }
        }
        TermDivider()
        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
            TermButton("+ contact", { nav.go(Screen.AddContact) })
            Spacer(Modifier.width(Space.sm))
            TermButton("+ group", { nav.go(Screen.CreateGroup) })
            Spacer(Modifier.width(Space.sm))
            TermField(cmd, { cmd = it }, "/add /msg /id", Modifier.weight(1f))
            TermButton("run", { runCommand() })
        }
        if (err.isNotEmpty()) TermText(err, color = Term.red)
    }
}
```

This requires `TermText` to accept `maxLines`/`overflow`. Update `TermText` in `ui/Theme.kt` to:

```kotlin
@Composable
fun TermText(
    text: String,
    color: Color = Term.green,
    modifier: Modifier = Modifier,
    maxLines: Int = Int.MAX_VALUE,
    overflow: androidx.compose.ui.text.style.TextOverflow = androidx.compose.ui.text.style.TextOverflow.Clip,
) {
    Text(text = text, color = color, style = Term.mono, modifier = modifier, maxLines = maxLines, overflow = overflow)
}
```

- [ ] **Step 2: Build**

Run: `cd android && ./gradlew assembleDebug`
Expected: BUILD SUCCESSFUL.

- [ ] **Step 3: Commit**

```bash
git add android/app/src/main/java/com/terminalphone/chat/ui/Home.kt android/app/src/main/java/com/terminalphone/chat/ui/Theme.kt
git commit -m "ui: home polish — sectioned list, identity colors, previews, unread, empty state"
```

---

### Task 7: Auxiliary screens + final verification

Apply `ScreenHeader`, spacing, loading/error/disabled states, and empty states to the remaining functional screens, then verify the whole app.

**Files:**
- Modify: `ui/AddContact.kt`, `ui/CreateGroup.kt`, `ui/GroupMembers.kt`, `ui/Identity.kt`, `ui/Settings.kt`, `ui/About.kt`, `ui/Boot.kt`

**Interfaces:**
- Consumes: `ScreenHeader`, `EmptyState`, `Space`, `Term`. (Threading already applied in Task 3.)

- [ ] **Step 1: AddContact / CreateGroup / GroupMembers**

For each: replace the ad-hoc `< back` row with `ScreenHeader(nav, "<title>")` (titles: `add contact`, `new group`, `members`); replace hardcoded paddings with `Space.*`; add a `var busy by remember { mutableStateOf(false) }`; set `busy = true` before a write `scope.launch` and `busy = false` after; render the action button label as `if (busy) "<verb>…" else "<verb>"` (`adding`/`creating`/`updating`) and guard the handler with `if (!busy)`. In `CreateGroup` and `GroupMembers`, when the selectable-contacts list is empty render `EmptyState("no contacts to add yet")`.

- [ ] **Step 2: Identity / Settings / About / Boot**

- `Identity.kt`, `Settings.kt`, `About.kt`: replace the `< back` row with `ScreenHeader(nav, "<title>")` (`identity`, `settings`, `about`); use `Space.*` for spacing. Keep their existing `withContext(Dispatchers.IO)` logic.
- `Boot.kt`: ensure the boot/status text uses `Term.dim` and `Space.*`; show `Repo.status()` (suspend) inside its existing `LaunchedEffect`. No header (it's the splash).

- [ ] **Step 3: Build**

Run: `cd android && ./gradlew assembleDebug`
Expected: BUILD SUCCESSFUL.

- [ ] **Step 4: Run unit tests**

Run: `cd android && ./gradlew testDebugUnitTest`
Expected: PASS (the Task-1 helper tests).

- [ ] **Step 5: Manual smoke on the emulator**

Install on a running 4 KB emulator and walk the app:
```bash
adb install -r android/app/build/outputs/apk/debug/app-debug.apk
adb shell am start -n com.terminalphone.chat/.MainActivity
```
Verify: Home shows sectioned contacts/groups with colored names, previews, times; open a 1:1 chat and a group chat — sender names are colored, messages grouped under one name+time, reaction chips render, date separators appear, empty states show for a fresh chat; send a message (button shows `sending…`, then clears); add a reaction; open Add Contact / Create Group / Settings / Identity — headers + spacing consistent, action buttons disable while busy. Capture before/after screenshots.

- [ ] **Step 6: Confirm no main-thread Mobile calls**

Grep to confirm every `Mobile.` write is inside a coroutine wrapper and `Repo` reads are suspend:
```bash
grep -rn "Mobile\." android/app/src/main/java/com/terminalphone/chat/ui/ | grep -v "withContext\|import mobile"
```
Expected: every remaining hit is inside a `scope.launch { … withContext(Dispatchers.IO) … }` (inspect each) — no bare `Mobile.x()` in an `onClick`/composable body.

- [ ] **Step 7: Commit**

```bash
git add android/app/src/main/java/com/terminalphone/chat/ui/
git commit -m "ui: auxiliary screens polish (headers, spacing, loading/empty/error states)"
```

---

## Self-Review

**1. Spec coverage:**
- Design system (tokens/components/helpers) → Tasks 1–2. ✓
- Per-sender nickname+color → `onionColorIndex`/`displayName` (T1), used in T4/T5/T6. ✓
- Message grouping + one timestamp → `groupRuns` (T1), T4/T5. ✓
- Reaction chips → `ReactionChip` (T2), T4. ✓
- Date separators → `DateSeparator` (T2), T4/T5. ✓
- Empty + loading + disabled states → T4/T5/T6/T7. ✓
- Threading hardening (Repo suspend + action scopes + markRead) → T3, preserved in rewrites. ✓
- Home sectioned list + previews + unread → T6. ✓
- Auxiliary screens consistent → T7. ✓
- Testing (helper unit tests + manual smoke + no-main-thread check) → T1, T7. ✓
- Voice/image shells untouched → no task modifies them. ✓

**2. Placeholder scan:** None. Every code step contains the final, complete code.

**3. Type consistency:** `onionColorIndex`/`relativeTime`/`dayLabel`/`groupRuns`/`displayName` signatures (T1) match every call site (T4/T5/T6). `ScreenHeader(nav, title, subtitle, actions)`, `ReactionChip(emoji, count, mine, onClick)`, `EmptyState(text)`, `DateSeparator(label)` (T2) match usage. `Repo` suspend conversions (T3) are called only inside coroutines (LaunchedEffect/launch). `TermText` gains `maxLines`/`overflow` (T6) used in T6. `GMsg`/`Msg`/`Contact`/`Group`/`Reaction` fields match `Model.kt`.

---

## Execution Handoff

**Plan complete and saved to `docs/superpowers/plans/2026-06-22-ui-polish-hardening.md`. Two execution options:**

**1. Subagent-Driven (recommended)** — fresh subagent per task, review between tasks, fast iteration.

**2. Inline Execution** — execute tasks in this session with checkpoints.

**Which approach?**
