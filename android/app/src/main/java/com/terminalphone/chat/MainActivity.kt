package com.terminalphone.chat

import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.withContext
import mobile.Mobile
import org.json.JSONArray

// Compose UI for TerminalPhone Chat. The foreground TorService owns the Go core
// lifecycle; this Activity talks to the same process-global Mobile singleton,
// polling for new messages (gomobile has no easy reverse callback).
//
// NOTE: written but not built/run here — needs the Android SDK + a tpcore.aar
// rebuilt via `gomobile bind` to export init/startTor/addContact/send/contacts/
// messages/myOnion/status.
class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        TorService.start(this) // keep Tor + listener + worker alive in the background
        setContent { MaterialTheme { App() } }
    }
}

private data class Msg(val id: String, val dir: String, val type: String, val body: String, val status: String)

private fun parseMessages(json: String): List<Msg> {
    val out = ArrayList<Msg>()
    try {
        val arr = JSONArray(json)
        for (i in 0 until arr.length()) {
            val o = arr.getJSONObject(i)
            out.add(
                Msg(
                    id = o.optString("id"),
                    dir = o.optString("dir"),
                    type = o.optString("type", "text"),
                    body = o.optString("body"),
                    status = o.optString("status"),
                )
            )
        }
    } catch (_: Throwable) {
    }
    return out
}

private fun parseContacts(json: String): List<String> {
    val out = ArrayList<String>()
    try {
        val arr = JSONArray(json)
        for (i in 0 until arr.length()) out.add(arr.getString(i))
    } catch (_: Throwable) {
    }
    return out
}

@Composable
private fun App() {
    var status by remember { mutableStateOf("Starting…") }
    var onion by remember { mutableStateOf("") }
    var contacts by remember { mutableStateOf(listOf<String>()) }
    var selected by remember { mutableStateOf<String?>(null) }
    var messages by remember { mutableStateOf(listOf<Msg>()) }

    // Poll the Go core for status/onion/contacts and, when a chat is open, messages.
    LaunchedEffect(selected) {
        while (true) {
            withContext(Dispatchers.IO) {
                val s = runCatching { Mobile.status() }.getOrDefault("")
                val o = runCatching { Mobile.myOnion() }.getOrDefault("")
                val c = runCatching { Mobile.contacts() }.getOrDefault("[]")
                val sel = selected
                val m = if (sel != null) runCatching { Mobile.messages(sel) }.getOrDefault("[]") else "[]"
                withContext(Dispatchers.Main) {
                    if (s.isNotEmpty()) status = s
                    if (o.isNotEmpty()) onion = o
                    contacts = parseContacts(c)
                    if (sel != null) messages = parseMessages(m)
                }
            }
            delay(2000)
        }
    }

    val sel = selected
    if (sel == null) {
        ContactsScreen(status, onion, contacts,
            onOpen = { selected = it; messages = emptyList() },
            onAdd = { addr, secret ->
                runCatching { Mobile.addContact(addr, secret) }
                contacts = parseContacts(runCatching { Mobile.contacts() }.getOrDefault("[]"))
            })
    } else {
        ChatScreen(sel, messages,
            onBack = { selected = null },
            onSend = { text ->
                runCatching { Mobile.send(sel, text) }
                messages = parseMessages(runCatching { Mobile.messages(sel) }.getOrDefault("[]"))
            })
    }
}

@Composable
private fun ContactsScreen(
    status: String,
    onion: String,
    contacts: List<String>,
    onOpen: (String) -> Unit,
    onAdd: (String, String) -> Unit,
) {
    var showAdd by remember { mutableStateOf(false) }

    Column(modifier = Modifier.fillMaxSize().padding(16.dp)) {
        Text("TerminalPhone", style = MaterialTheme.typography.headlineSmall)
        Spacer(Modifier.height(8.dp))
        Text(status, style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.primary)
        if (onion.isNotEmpty()) {
            Spacer(Modifier.height(4.dp))
            SelectionContainer {
                Text(onion, style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Monospace)
            }
        }
        Spacer(Modifier.height(12.dp))
        Button(onClick = { showAdd = true }) { Text("Add contact") }
        Spacer(Modifier.height(8.dp))
        Divider()

        LazyColumn(modifier = Modifier.weight(1f)) {
            items(contacts) { c ->
                ListItem(
                    headlineContent = {
                        Text(c, fontFamily = FontFamily.Monospace,
                            style = MaterialTheme.typography.bodyMedium)
                    },
                    modifier = Modifier.fillMaxWidth().clickable { onOpen(c) }
                )
                Divider()
            }
        }
    }

    if (showAdd) {
        var addr by remember { mutableStateOf("") }
        var secret by remember { mutableStateOf("") }
        AlertDialog(
            onDismissRequest = { showAdd = false },
            title = { Text("Add contact") },
            text = {
                Column {
                    OutlinedTextField(addr, { addr = it }, label = { Text(".onion address") }, singleLine = true)
                    Spacer(Modifier.height(8.dp))
                    OutlinedTextField(secret, { secret = it }, label = { Text("Shared secret") }, singleLine = true)
                }
            },
            confirmButton = {
                TextButton(onClick = {
                    if (addr.isNotBlank() && secret.isNotBlank()) onAdd(addr.trim(), secret)
                    showAdd = false
                }) { Text("Add") }
            },
            dismissButton = { TextButton(onClick = { showAdd = false }) { Text("Cancel") } }
        )
    }
}

@Composable
private fun ChatScreen(
    peer: String,
    messages: List<Msg>,
    onBack: () -> Unit,
    onSend: (String) -> Unit,
) {
    var input by remember { mutableStateOf("") }
    Column(modifier = Modifier.fillMaxSize().padding(16.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            TextButton(onClick = onBack) { Text("← Back") }
            Spacer(Modifier.width(8.dp))
            Text(peer.take(16) + "…", fontFamily = FontFamily.Monospace,
                style = MaterialTheme.typography.titleSmall)
        }
        Divider()

        Column(modifier = Modifier.weight(1f).verticalScroll(rememberScrollState())) {
            for (m in messages) {
                val prefix = if (m.dir == "out") "→ " else "← "
                val label = when (m.type) {
                    "voice" -> "[voice note]"
                    "image" -> "[image]"
                    else -> m.body
                }
                Text(
                    "$prefix$label",
                    style = MaterialTheme.typography.bodyMedium,
                    color = if (m.status == "failed") MaterialTheme.colorScheme.error
                    else MaterialTheme.colorScheme.onSurface
                )
            }
        }

        Row(verticalAlignment = Alignment.CenterVertically) {
            OutlinedTextField(
                value = input,
                onValueChange = { input = it },
                modifier = Modifier.weight(1f),
                placeholder = { Text("Message") },
                singleLine = true
            )
            Spacer(Modifier.width(8.dp))
            Button(
                onClick = {
                    if (input.isNotBlank()) {
                        onSend(input.trim())
                        input = ""
                    }
                }
            ) { Text("Send") }
        }
    }
}
