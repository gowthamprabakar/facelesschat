package com.terminalphone.chat.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import mobile.Mobile
import java.text.SimpleDateFormat
import java.util.*

private fun hm(ts: Long) = if (ts <= 0) "--:--" else SimpleDateFormat("HH:mm", Locale.US).format(Date(ts))
private fun who(onion: String) = if (onion.isEmpty()) "me" else onion.take(8)

@Composable
fun GroupChatScreen(nav: Navigator, groupId: String) {
    var msgs by remember { mutableStateOf(listOf<GMsg>()) }
    var reactions by remember { mutableStateOf(listOf<Reaction>()) }
    var pickFor by remember { mutableStateOf<String?>(null) }
    var input by remember { mutableStateOf("") }
    var err by remember { mutableStateOf("") }
    val scope = rememberCoroutineScope()
    val scroll = rememberScrollState()
    LaunchedEffect(groupId) {
        while (true) {
            msgs = Repo.groupMessages(groupId)
            reactions = Repo.groupReactions(groupId)
            delay(2000)
        }
    }
    LaunchedEffect(msgs.size) { scroll.animateScrollTo(scroll.maxValue) }

    TermScaffold {
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
            TermText("< back", modifier = Modifier.clickableBack(nav))
            Row {
                TermText("members", color = Term.dim, modifier = Modifier.clickable { nav.go(Screen.GroupMembers(groupId)) })
                Spacer(Modifier.width(12.dp))
                TermText("leave", color = Term.amber, modifier = Modifier.clickable {
                    scope.launch {
                        withContext(Dispatchers.IO) { runCatching { Mobile.leaveGroup(groupId) } }
                        nav.back()
                    }
                })
            }
        }
        TermDivider()
        Column(Modifier.weight(1f).verticalScroll(scroll)) {
            for (m in msgs) {
                val line = if (m.dir == "out") "[${hm(m.ts)}] me → ${m.body}"
                           else "[${hm(m.ts)}] ${who(m.sender)} ← ${m.body}"
                TermText(line, color = Term.green,
                    modifier = Modifier.combinedClickableReact { pickFor = m.id })
                val msgReactions = reactions.filter { it.target == m.id }
                if (msgReactions.isNotEmpty()) {
                    Row {
                        msgReactions.forEach { r ->
                            TermText("  ${r.emoji}${r.count} ",
                                color = if (r.mine) Term.amber else Term.dim,
                                modifier = Modifier.clickable {
                                    scope.launch {
                                        withContext(Dispatchers.IO) { runCatching { Mobile.reactGroup(groupId, r.target, r.emoji, !r.mine) } }
                                    }
                                })
                        }
                    }
                }
            }
        }
        pickFor?.let { target ->
            TermDivider()
            Row {
                listOf("👍", "❤", "😂", "😮", "😢", "🔥").forEach { e ->
                    TermText("$e ", modifier = Modifier.clickable {
                        scope.launch {
                            withContext(Dispatchers.IO) { runCatching { Mobile.reactGroup(groupId, target, e, true) } }
                            pickFor = null
                        }
                    }.padding(4.dp))
                }
                TermText("x", color = Term.dim, modifier = Modifier.clickable { pickFor = null }.padding(4.dp))
            }
        }
        TermDivider()
        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
            TermField(input, { input = it }, "message…", Modifier.weight(1f))
            TermButton("send", {
                val t = input.trim()
                if (t.isNotEmpty()) scope.launch {
                    val e = withContext(Dispatchers.IO) { runCatching { Mobile.sendGroup(groupId, t) }.exceptionOrNull() }
                    if (e != null) err = e.message ?: "send failed" else { input = ""; err = "" }
                }
            })
        }
        if (err.isNotEmpty()) TermText(err, color = Term.red)
    }
}
