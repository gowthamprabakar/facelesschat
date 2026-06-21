package com.terminalphone.chat.ui

import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.delay

@Composable
fun VoiceRecordScreen(nav: Navigator) {
    var secs by remember { mutableStateOf(0) }
    LaunchedEffect(Unit) { while (true) { delay(1000); secs++ } }
    TermScaffold {
        TermText("< back", modifier = Modifier.clickableBack(nav))
        SectionHeader("voice note")
        TermText("● recording   %d:%02d".format(secs / 60, secs % 60), color = Term.red)
        TermText("▁▃▅▇▅▃▁▃▅", color = Term.dim)
        Spacer(Modifier.height(16.dp))
        Row {
            TermButton("cancel", { nav.back() })
            Spacer(Modifier.width(12.dp))
            TermButton("send", { /* no transmit yet */ })
        }
        Spacer(Modifier.height(12.dp))
        TermText("voice notes — coming in Phase 4", color = Term.amber)
    }
}
