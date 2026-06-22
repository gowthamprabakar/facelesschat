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
fun GroupMembersScreen(nav: Navigator, groupId: String) {
    var members by remember { mutableStateOf(listOf<Member>()) }
    var contacts by remember { mutableStateOf(listOf<Contact>()) }
    var err by remember { mutableStateOf("") }
    var confirmKick by remember { mutableStateOf<String?>(null) }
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
        TermText("< back", modifier = Modifier.clickableBack(nav))
        SectionHeader("members")
        LazyColumn(Modifier.weight(1f)) {
            items(members.filter { it.status == "active" }) { m ->
                Row(Modifier.fillMaxWidth().padding(vertical = 6.dp),
                    horizontalArrangement = Arrangement.SpaceBetween) {
                    TermText(m.onion.take(16) + "…")
                    TermText("kick", color = Term.amber,
                        modifier = Modifier.clickable { confirmKick = m.onion })
                }
            }
            if (addable.isNotEmpty()) {
                item { SectionHeader("add contact") }
                items(addable) { c ->
                    Row(Modifier.fillMaxWidth().padding(vertical = 6.dp),
                        horizontalArrangement = Arrangement.SpaceBetween) {
                        TermText(c.label, color = Term.dim)
                        TermText("add", color = Term.green, modifier = Modifier.clickable {
                            scope.launch {
                                val e = withContext(Dispatchers.IO) { runCatching { Mobile.addToGroup(groupId, c.onion) }.exceptionOrNull() }
                                err = e?.message ?: ""
                            }
                        })
                    }
                }
            }
        }
        if (err.isNotEmpty()) TermText(err, color = Term.red)
        confirmKick?.let { onion ->
            TermDivider()
            TermText("kick ${onion.take(16)}…? re-keys the group.", color = Term.amber)
            Row {
                TermButton("cancel", { confirmKick = null })
                Spacer(Modifier.width(12.dp))
                TermButton("kick", {
                    scope.launch {
                        val e = withContext(Dispatchers.IO) { runCatching { Mobile.removeFromGroup(groupId, onion) }.exceptionOrNull() }
                        err = e?.message ?: ""
                        confirmKick = null
                    }
                })
            }
        }
    }
}
