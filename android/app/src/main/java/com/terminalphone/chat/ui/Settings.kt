package com.terminalphone.chat.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import mobile.Mobile

@Composable
fun SettingsScreen(nav: Navigator) {
    val scope = rememberCoroutineScope()
    var confirm by remember { mutableStateOf(false) }
    var note by remember { mutableStateOf("") }

    TermScaffold {
        ScreenHeader(nav, "settings")
        Spacer(Modifier.height(Space.md))
        TermText("> rotate identity", modifier = Modifier.clickable { confirm = true }.padding(vertical = Space.sm))
        TermText("> about", modifier = Modifier.clickable { nav.go(Screen.About) }.padding(vertical = Space.sm))
        Spacer(Modifier.height(Space.sm))
        TermText("theme: terminal-green (fixed)", color = Term.dim)
        if (confirm) {
            Spacer(Modifier.height(Space.md))
            TermText("rotate identity? this destroys your current onion.", color = Term.amber)
            Spacer(Modifier.height(Space.sm))
            Row {
                TermButton("cancel", { confirm = false })
                Spacer(Modifier.width(Space.md))
                TermButton("confirm", {
                    confirm = false; note = "rotating…"
                    scope.launch {
                        val e = withContext(Dispatchers.IO) { runCatching { Mobile.rotateIdentity() }.exceptionOrNull() }
                        note = e?.message?.let { "error: $it" } ?: "rotated — new onion active"
                    }
                })
            }
        }
        if (note.isNotEmpty()) {
            Spacer(Modifier.height(Space.sm))
            TermText(note, color = Term.dim)
        }
    }
}
