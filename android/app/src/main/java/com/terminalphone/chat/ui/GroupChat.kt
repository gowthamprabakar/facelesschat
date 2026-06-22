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
