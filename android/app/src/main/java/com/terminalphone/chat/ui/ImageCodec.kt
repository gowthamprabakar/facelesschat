package com.terminalphone.chat.ui

import android.content.Context
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.net.Uri
import java.io.ByteArrayOutputStream
import kotlin.math.max
import kotlin.math.roundToInt

/** Decode a gallery URI, downscale to <=1280px longest side, encode WebP q80. */
fun encodeWebp(context: Context, uri: Uri): ByteArray {
    val resolver = context.contentResolver
    // First pass: bounds only, to compute a sampling factor. In inJustDecodeBounds
    // mode decodeStream always returns null (it only fills bounds), so null-check
    // the stream itself, not the decode result.
    val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
    (resolver.openInputStream(uri) ?: throw IllegalStateException("cannot open image"))
        .use { BitmapFactory.decodeStream(it, null, bounds) }
    val maxDim = 1280
    var sample = 1
    val longest = max(bounds.outWidth, bounds.outHeight)
    while (longest / sample > maxDim * 2) sample *= 2
    val opts = BitmapFactory.Options().apply { inSampleSize = sample }
    val decoded = resolver.openInputStream(uri)?.use { BitmapFactory.decodeStream(it, null, opts) }
        ?: throw IllegalStateException("cannot decode image")
    // Scale precisely to <=maxDim longest side.
    val w = decoded.width
    val h = decoded.height
    val scale = if (max(w, h) > maxDim) maxDim.toFloat() / max(w, h) else 1f
    val scaled = if (scale < 1f)
        Bitmap.createScaledBitmap(decoded, (w * scale).roundToInt(), (h * scale).roundToInt(), true)
    else decoded
    val out = ByteArrayOutputStream()
    @Suppress("DEPRECATION")
    scaled.compress(Bitmap.CompressFormat.WEBP, 80, out)
    return out.toByteArray()
}
