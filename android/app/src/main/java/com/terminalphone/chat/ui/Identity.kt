package com.terminalphone.chat.ui

import android.graphics.Bitmap
import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.text.AnnotatedString
import com.google.zxing.BarcodeFormat
import com.google.zxing.qrcode.QRCodeWriter
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

private fun qrBitmap(text: String, size: Int = 512): Bitmap? = runCatching {
    val m = QRCodeWriter().encode(text, BarcodeFormat.QR_CODE, size, size)
    val bmp = Bitmap.createBitmap(size, size, Bitmap.Config.ARGB_8888)
    for (x in 0 until size) for (y in 0 until size)
        bmp.setPixel(x, y, if (m[x, y]) 0xFF33FF66.toInt() else 0xFF000000.toInt())
    bmp
}.getOrNull()

@Composable
fun IdentityScreen(nav: Navigator) {
    val clip = LocalClipboardManager.current
    var onion by remember { mutableStateOf("") }
    LaunchedEffect(Unit) { if (onion.isEmpty()) onion = Repo.onion() }
    var bmp by remember { mutableStateOf<android.graphics.Bitmap?>(null) }
    LaunchedEffect(onion) {
        bmp = if (onion.isNotEmpty()) withContext(Dispatchers.Default) { qrBitmap(onion) } else null
    }

    TermScaffold {
        ScreenHeader(nav, "identity")
        Spacer(Modifier.height(Space.md))
        val b = bmp
        if (b != null) Image(b.asImageBitmap(), contentDescription = "onion QR", modifier = Modifier.size(Space.lg * 14))
        else TermText("generating…", color = Term.dim)
        Spacer(Modifier.height(Space.md))
        TermText(onion)
        Spacer(Modifier.height(Space.md))
        TermButton("copy", { clip.setText(AnnotatedString(onion)) })
    }
}
