package com.terminalphone.chat.ui

import androidx.compose.foundation.layout.*
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp

@Composable
fun ImageViewerScreen(nav: Navigator, msgId: String) {
    TermScaffold {
        TermText("< back", modifier = Modifier.clickableBack(nav))
        SectionHeader("image")
        Spacer(Modifier.height(12.dp))
        TermText("image viewer — coming in Phase 5", color = Term.amber)
        TermText("msg: $msgId", color = Term.dim)
    }
}
