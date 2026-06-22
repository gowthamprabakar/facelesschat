package com.terminalphone.chat.ui

import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import coil.compose.AsyncImage

@Composable
fun ImageViewerScreen(nav: Navigator, onion: String, msgId: String) {
    val path by produceState("", onion, msgId) { value = Repo.imagePath(onion, msgId) }
    TermScaffold {
        ScreenHeader(nav, "image")
        if (path.isNotEmpty()) {
            AsyncImage(model = path, contentDescription = "image", modifier = Modifier.fillMaxWidth())
        } else {
            EmptyState("image unavailable")
        }
    }
}
