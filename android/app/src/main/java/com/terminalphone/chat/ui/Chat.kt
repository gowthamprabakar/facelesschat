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
    val scope = rememberCoroutineScope()

    val scrollState = rememberScrollState()

    LaunchedEffect(onion) {
        while (true) {
            msgs = Repo.messages(onion)
            withContext(Dispatchers.IO) { runCatching { Mobile.markRead(onion) } }
            delay(2000)
        }
    }

    LaunchedEffect(msgs.size) { scrollState.animateScrollTo(scrollState.maxValue) }

    TermScaffold {
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
            TermText("< back", modifier = Modifier.clickable { nav.back() })
            TermText(onion.take(16) + "…", color = Term.dim)
        }
        TermDivider()
        Column(Modifier.weight(1f).verticalScroll(scrollState)) {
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
            TermText("🎤", modifier = Modifier.padding(end = 8.dp).clickable { nav.go(Screen.VoiceRecord) })
            TermText("📎", modifier = Modifier.padding(end = 8.dp).clickable { nav.go(Screen.ImageAttach(onion)) })
            TermField(input, { input = it }, "message…", Modifier.weight(1f))
            TermButton("send", {
                val t = input.trim()
                if (t.isNotEmpty()) scope.launch {
                    val e = withContext(Dispatchers.IO) { runCatching { Mobile.send(onion, t) }.exceptionOrNull() }
                    if (e != null) err = e.message ?: "send failed" else { input = ""; err = "" }
                }
            })
        }
        if (err.isNotEmpty()) TermText(err, color = Term.red)
    }
}
