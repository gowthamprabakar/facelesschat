package com.terminalphone.chat.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import mobile.Mobile
import org.json.JSONArray

@Composable
fun CreateGroupScreen(nav: Navigator) {
    var name by remember { mutableStateOf("") }
    var contacts by remember { mutableStateOf(listOf<Contact>()) }
    val selected = remember { mutableStateListOf<String>() }
    var err by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    LaunchedEffect(Unit) { while (true) { contacts = Repo.contacts(); kotlinx.coroutines.delay(2000) } }

    TermScaffold {
        ScreenHeader(nav, "new group")
        Spacer(Modifier.height(Space.md))
        TermField(name, { name = it }, "group name", Modifier.fillMaxWidth())
        Spacer(Modifier.height(Space.md))
        SectionHeader("members")
        LazyColumn(Modifier.weight(1f)) {
            if (contacts.isEmpty()) {
                item { EmptyState("no contacts to add yet") }
            }
            items(contacts, key = { it.onion }) { c ->
                val on = selected.contains(c.onion)
                TermText(
                    (if (on) "[x] " else "[ ] ") + c.label,
                    color = if (on) Term.green else Term.dim,
                    modifier = Modifier
                        .fillMaxWidth()
                        .clickable {
                            if (on) selected.remove(c.onion) else selected.add(c.onion)
                        }
                        .padding(vertical = Space.sm)
                )
            }
        }
        if (err.isNotEmpty()) {
            Spacer(Modifier.height(Space.sm))
            TermText(err, color = Term.red)
        }
        Row {
            TermButton("cancel", { nav.back() })
            Spacer(Modifier.width(Space.md))
            TermButton(if (busy) "creating…" else "create", {
                if (!busy) {
                    if (name.isBlank() || selected.isEmpty()) {
                        err = "name + at least one member"
                        return@TermButton
                    }
                    val arr = JSONArray()
                    selected.forEach { arr.put(it) }
                    busy = true
                    scope.launch {
                        val gid = withContext(Dispatchers.IO) { runCatching { Mobile.createGroup(name.trim(), arr.toString()) }.getOrDefault("") }
                        busy = false
                        if (gid.isEmpty()) err = "create failed" else nav.replace(Screen.GroupChat(gid))
                    }
                }
            })
        }
    }
}
