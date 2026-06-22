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
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

@Composable
fun ImageAttachScreen(nav: Navigator, onion: String) {
    var picked by remember { mutableStateOf<Uri?>(null) }
    var busy by remember { mutableStateOf(false) }
    var err by remember { mutableStateOf("") }
    val ctx = LocalContext.current
    val scope = rememberCoroutineScope()
    val picker = rememberLauncherForActivityResult(ActivityResultContracts.GetContent()) { picked = it }

    TermScaffold {
        ScreenHeader(nav, "send image")
        TermButton("pick from gallery", { picker.launch("image/*") })
        Spacer(Modifier.height(Space.md))
        picked?.let {
            Image(rememberAsyncImagePainter(it), contentDescription = "preview", modifier = Modifier.size(220.dp))
        }
        Spacer(Modifier.height(Space.md))
        Row {
            TermButton("cancel", { nav.back() })
            Spacer(Modifier.width(Space.sm))
            TermButton(if (busy) "sending…" else "send", {
                val uri = picked
                if (uri != null && !busy) {
                    busy = true; err = ""
                    scope.launch {
                        val e = try {
                            val bytes = withContext(Dispatchers.IO) { encodeWebp(ctx, uri) }
                            Repo.sendImage(onion, bytes)
                        } catch (t: Throwable) { t.message ?: "encode failed" }
                        busy = false
                        if (e != null) err = e else nav.back()
                    }
                }
            })
        }
        if (err.isNotEmpty()) { Spacer(Modifier.height(Space.sm)); TermText(err, color = Term.red) }
    }
}
