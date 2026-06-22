package com.terminalphone.chat.ui

import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import mobile.Mobile

@Composable
fun AddContactScreen(nav: Navigator) {
    var onion by remember { mutableStateOf("") }
    var secret by remember { mutableStateOf("") }
    var err by remember { mutableStateOf("") }
    val scope = rememberCoroutineScope()

    TermScaffold {
        SectionHeader("add contact")
        TermText("onion", color = Term.dim)
        TermField(onion, { onion = it }, "<peer>.onion", Modifier.fillMaxWidth())
        Spacer(Modifier.height(12.dp))
        TermText("secret", color = Term.dim)
        TermField(secret, { secret = it }, "shared secret", Modifier.fillMaxWidth())
        Spacer(Modifier.height(16.dp))
        Row {
            TermButton("cancel", { nav.back() })
            Spacer(Modifier.width(12.dp))
            TermButton("add", {
                if (onion.isNotBlank() && secret.isNotBlank()) {
                    scope.launch {
                        val e = withContext(Dispatchers.IO) { runCatching { Mobile.addContact(onion.trim(), secret) }.exceptionOrNull() }
                        if (e != null) err = e.message ?: "add failed" else nav.back()
                    }
                } else err = "onion and secret required"
            })
        }
        if (err.isNotEmpty()) TermText(err, color = Term.red)
    }
}
