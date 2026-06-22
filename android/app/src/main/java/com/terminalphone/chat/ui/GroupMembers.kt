package com.terminalphone.chat.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import mobile.Mobile

@Composable
fun GroupMembersScreen(nav: Navigator, groupId: String) {
    var members by remember { mutableStateOf(listOf<Member>()) }
    var contacts by remember { mutableStateOf(listOf<Contact>()) }
    var err by remember { mutableStateOf("") }
    var confirmKick by remember { mutableStateOf<String?>(null) }
    var busy by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()

    LaunchedEffect(groupId) {
        while (true) {
            members = Repo.groupMembers(groupId)
            contacts = Repo.contacts()
            delay(2000)
        }
    }
    val activeOnions = members.filter { it.status == "active" }.map { it.onion }.toSet()
    val addable = contacts.filter { it.onion !in activeOnions }

    TermScaffold {
        ScreenHeader(nav, "members")
        LazyColumn(Modifier.weight(1f)) {
            items(members.filter { it.status == "active" }, key = { it.onion }) { m ->
                Row(Modifier.fillMaxWidth().padding(vertical = Space.sm),
                    horizontalArrangement = Arrangement.SpaceBetween) {
                    TermText(m.onion.take(16) + "…")
                    TermText("kick", color = Term.amber,
                        modifier = Modifier.clickable { confirmKick = m.onion })
                }
            }
            if (addable.isEmpty()) {
                item { EmptyState("no contacts to add yet") }
            } else {
                item { SectionHeader("add contact") }
                items(addable, key = { it.onion }) { c ->
                    Row(Modifier.fillMaxWidth().padding(vertical = Space.sm),
                        horizontalArrangement = Arrangement.SpaceBetween) {
                        TermText(c.label, color = Term.dim)
                        TermText(if (busy) "updating…" else "add", color = Term.green,
                            modifier = Modifier.clickable {
                                if (!busy) {
                                    busy = true
                                    scope.launch {
                                        val e = withContext(Dispatchers.IO) { runCatching { Mobile.addToGroup(groupId, c.onion) }.exceptionOrNull() }
                                        busy = false
                                        err = e?.message ?: ""
                                    }
                                }
                            })
                    }
                }
            }
        }
        if (err.isNotEmpty()) {
            Spacer(Modifier.height(Space.sm))
            TermText(err, color = Term.red)
        }
        confirmKick?.let { onion ->
            TermDivider()
            Spacer(Modifier.height(Space.sm))
            TermText("kick ${onion.take(16)}…? re-keys the group.", color = Term.amber)
            Spacer(Modifier.height(Space.sm))
            Row {
                TermButton("cancel", { confirmKick = null })
                Spacer(Modifier.width(Space.md))
                TermButton(if (busy) "updating…" else "kick", {
                    if (!busy) {
                        busy = true
                        scope.launch {
                            val e = withContext(Dispatchers.IO) { runCatching { Mobile.removeFromGroup(groupId, onion) }.exceptionOrNull() }
                            busy = false
                            err = e?.message ?: ""
                            confirmKick = null
                        }
                    }
                })
            }
        }
    }
}
