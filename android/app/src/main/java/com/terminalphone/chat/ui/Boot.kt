package com.terminalphone.chat.ui

import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.height
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.delay

@Composable
fun BootScreen(nav: Navigator) {
    var lines by remember { mutableStateOf(listOf("[ok] identity loaded", "[..] starting tor")) }
    var onion by remember { mutableStateOf("") }

    LaunchedEffect(Unit) {
        while (true) {
            val s = Repo.status()
            val o = Repo.onion()
            if (s.contains("100%") && lines.none { it.contains("bootstrapped") }) {
                lines = lines.dropLast(1) + "[ok] bootstrapped 100%"
            }
            if (o.isNotEmpty()) {
                onion = o
                lines = lines + "[ok] onion published"
                delay(700)
                nav.replace(Screen.Home)
                return@LaunchedEffect
            }
            delay(1000)
        }
    }

    TermScaffold {
        TermText("terminalphone*")
        TermText("secure chat over tor", color = Term.dim)
        Spacer(Modifier.height(24.dp))
        lines.forEach { TermText(it) }
        if (onion.isNotEmpty()) {
            Spacer(Modifier.height(12.dp))
            TermText("> $onion")
            TermText("  ready", color = Term.dim)
        }
    }
}
