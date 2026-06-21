package com.terminalphone.chat.ui

import android.graphics.Bitmap
import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.unit.dp
import com.google.zxing.BarcodeFormat
import com.google.zxing.qrcode.QRCodeWriter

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
    var onion by remember { mutableStateOf(Repo.onion()) }
    LaunchedEffect(Unit) { if (onion.isEmpty()) onion = Repo.onion() }
    val bmp = remember(onion) { if (onion.isNotEmpty()) qrBitmap(onion) else null }

    TermScaffold {
        Row(Modifier.fillMaxWidth()) { TermText("< back", modifier = Modifier.clickableBack(nav)) }
        SectionHeader("your identity")
        bmp?.let { Image(it.asImageBitmap(), contentDescription = "onion QR", modifier = Modifier.size(220.dp)) }
        Spacer(Modifier.height(12.dp))
        TermText(onion)
        Spacer(Modifier.height(12.dp))
        TermButton("copy", { clip.setText(AnnotatedString(onion)) })
    }
}
