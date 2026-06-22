package com.terminalphone.chat.ui

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier

@Composable
fun AboutScreen(nav: Navigator) {
    TermScaffold {
        ScreenHeader(nav, "about")
        Column(Modifier.verticalScroll(rememberScrollState())) {
            Spacer(Modifier.height(Space.sm))
            TermText("terminalphone*")
            TermText("secure chat over tor", color = Term.dim)
            SectionHeader("features")
            feature("end-to-end encryption", "AES-256-CBC + PBKDF2")
            feature("tor onion routing", "no IP, no servers")
            feature("store & forward", "offline messages auto-retry")
            feature("notifications", "heads-up on receive")
            SectionHeader("privacy")
            feature("no tracking", "no servers, accounts, or data")
            feature("identity = .onion", "no phone number, no email")
        }
    }
}

@Composable
private fun feature(title: String, desc: String) {
    Spacer(Modifier.height(Space.sm))
    TermText(title)
    TermText("   $desc", color = Term.dim)
}
