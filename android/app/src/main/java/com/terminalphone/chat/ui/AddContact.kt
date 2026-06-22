package com.terminalphone.chat.ui

import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import mobile.Mobile

@Composable
fun AddContactScreen(nav: Navigator) {
    var onion by remember { mutableStateOf("") }
    var secret by remember { mutableStateOf("") }
    var err by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()

    TermScaffold {
        ScreenHeader(nav, "add contact")
        Spacer(Modifier.height(Space.md))
        TermText("onion", color = Term.dim)
        Spacer(Modifier.height(Space.xs))
        TermField(onion, { onion = it }, "<peer>.onion", Modifier.fillMaxWidth())
        Spacer(Modifier.height(Space.md))
        TermText("secret", color = Term.dim)
        Spacer(Modifier.height(Space.xs))
        TermField(secret, { secret = it }, "shared secret", Modifier.fillMaxWidth())
        Spacer(Modifier.height(Space.lg))
        Row {
            TermButton("cancel", { nav.back() })
            Spacer(Modifier.width(Space.md))
            TermButton(if (busy) "adding…" else "add", {
                if (!busy) {
                    if (onion.isNotBlank() && secret.isNotBlank()) {
                        busy = true
                        scope.launch {
                            val e = withContext(Dispatchers.IO) { runCatching { Mobile.addContact(onion.trim(), secret) }.exceptionOrNull() }
                            busy = false
                            if (e != null) err = e.message ?: "add failed" else nav.back()
                        }
                    } else err = "onion and secret required"
                }
            })
        }
        if (err.isNotEmpty()) {
            Spacer(Modifier.height(Space.sm))
            TermText(err, color = Term.red)
        }
    }
}
