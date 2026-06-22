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
    val now = remember { mutableStateOf(System.currentTimeMillis()) }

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
