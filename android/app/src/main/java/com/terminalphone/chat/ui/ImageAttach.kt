package com.terminalphone.chat.ui

import android.net.Uri
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import coil.compose.rememberAsyncImagePainter

@Composable
fun ImageAttachScreen(nav: Navigator, onion: String) {
    var picked by remember { mutableStateOf<Uri?>(null) }
    val picker = rememberLauncherForActivityResult(ActivityResultContracts.GetContent()) { picked = it }
    TermScaffold {
        TermText("< back", modifier = Modifier.clickableBack(nav))
        SectionHeader("image")
        TermButton("pick from gallery", { picker.launch("image/*") })
        Spacer(Modifier.height(12.dp))
        picked?.let {
            Image(rememberAsyncImagePainter(it), contentDescription = "preview", modifier = Modifier.size(220.dp))
        }
        Spacer(Modifier.height(12.dp))
        Row {
            TermButton("cancel", { nav.back() })
            Spacer(Modifier.width(12.dp))
            TermButton("send", { /* no transmit yet */ })
        }
        Spacer(Modifier.height(12.dp))
        TermText("images — coming in Phase 5", color = Term.amber)
    }
}
