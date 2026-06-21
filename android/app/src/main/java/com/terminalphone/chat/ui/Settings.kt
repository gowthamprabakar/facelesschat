package com.terminalphone.chat.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import mobile.Mobile

@Composable
fun SettingsScreen(nav: Navigator) {
    val scope = androidx.compose.runtime.rememberCoroutineScope()
    var confirm by remember { mutableStateOf(false) }
    var note by remember { mutableStateOf("") }

    TermScaffold {
        TermText("< back", modifier = Modifier.clickableBack(nav))
        SectionHeader("settings")
        TermText("> rotate identity", modifier = Modifier.clickable { confirm = true }.padding(vertical = 6.dp))
        TermText("> about", modifier = Modifier.clickable { nav.go(Screen.About) }.padding(vertical = 6.dp))
        Spacer(Modifier.height(8.dp))
        TermText("theme: terminal-green (fixed)", color = Term.dim)
        if (confirm) {
            Spacer(Modifier.height(12.dp))
            TermText("rotate identity? this destroys your current onion.", color = Term.amber)
            Row {
                TermButton("cancel", { confirm = false })
                Spacer(Modifier.width(12.dp))
                TermButton("confirm", {
                    confirm = false; note = "rotating…"
                    scope.launch {
                        val e = withContext(Dispatchers.IO) { runCatching { Mobile.rotateIdentity() }.exceptionOrNull() }
                        note = e?.message?.let { "error: $it" } ?: "rotated — new onion active"
                    }
                })
            }
        }
        if (note.isNotEmpty()) TermText(note, color = Term.dim)
    }
}
