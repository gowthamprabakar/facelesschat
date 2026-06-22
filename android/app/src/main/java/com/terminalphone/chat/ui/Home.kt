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
    val now = remember { mutableStateOf(System.currentTimeMillis()) }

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
                items(groups, key = { it.id }) { g ->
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
                items(contacts, key = { it.onion }) { c ->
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
