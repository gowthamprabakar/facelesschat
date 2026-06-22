package com.terminalphone.chat.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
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

    LaunchedEffect(Unit) {
        while (true) {
            status = Repo.status(); onion = Repo.onion()
            contacts = Repo.contacts(); groups = Repo.groups()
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
        TermText(if (onion.isEmpty()) "connecting…" else "${onion.take(16)}… · ${status.ifEmpty { "…" }}", color = Term.dim)
        LazyColumn(Modifier.weight(1f)) {
            if (groups.isNotEmpty()) {
                item { SectionHeader("groups") }
                items(groups) { g ->
                    TermText(
                        "#${g.name}",
                        modifier = Modifier.fillMaxWidth()
                            .clickable { nav.go(Screen.GroupChat(g.id)) }
                            .padding(vertical = 6.dp)
                    )
                }
            }
            item { SectionHeader("conversations") }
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
            TermButton("+ group", { nav.go(Screen.CreateGroup) })
            Spacer(Modifier.width(8.dp))
            TermField(cmd, { cmd = it }, "/add /msg /id", Modifier.weight(1f))
            TermButton("run", { runCommand() })
        }
        if (err.isNotEmpty()) TermText(err, color = Term.red)
    }
}
