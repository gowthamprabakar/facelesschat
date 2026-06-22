package com.terminalphone.chat.ui

import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp

object Term {
    val bg = Color(0xFF000000)
    val green = Color(0xFF33FF66)
    val dim = Color(0xFF1F8A4C)
    val amber = Color(0xFFFFB000)
    val red = Color(0xFFFF5555)
    val mono = TextStyle(fontFamily = FontFamily.Monospace, fontSize = 14.sp, color = green)
    val accents = listOf(
        Color(0xFF4FD6E0), // cyan
        Color(0xFFFF6FCF), // pink
        Color(0xFFE8D44D), // yellow
        Color(0xFFFF9F4F), // orange
        Color(0xFFB58CFF), // lavender
    )
}

object Space {
    val xs = 4.dp
    val sm = 8.dp
    val md = 12.dp
    val lg = 16.dp
}

@Composable
fun TermScaffold(content: @Composable ColumnScope.() -> Unit) {
    Column(
        modifier = Modifier.fillMaxSize().background(Term.bg).padding(16.dp),
        content = content
    )
}

@Composable
fun TermText(
    text: String,
    color: Color = Term.green,
    modifier: Modifier = Modifier,
    maxLines: Int = Int.MAX_VALUE,
    overflow: androidx.compose.ui.text.style.TextOverflow = androidx.compose.ui.text.style.TextOverflow.Clip,
) {
    Text(text = text, color = color, style = Term.mono, modifier = modifier, maxLines = maxLines, overflow = overflow)
}

@Composable
fun SectionHeader(text: String) {
    Text(
        text = text.uppercase(),
        color = Term.dim,
        style = Term.mono,
        modifier = Modifier.padding(top = 12.dp, bottom = 4.dp)
    )
}

@Composable
fun TermDivider() {
    Text("──────────────────────────────", color = Term.dim, style = Term.mono)
}

@Composable
fun TermButton(label: String, onClick: () -> Unit, modifier: Modifier = Modifier) {
    Text(
        text = "[$label]",
        color = Term.green,
        style = Term.mono,
        modifier = modifier
            .border(1.dp, Term.dim)
            .clickable { onClick() }
            .padding(horizontal = 12.dp, vertical = 8.dp)
    )
}

@Composable
fun TermField(
    value: String,
    onValueChange: (String) -> Unit,
    placeholder: String,
    modifier: Modifier = Modifier,
    singleLine: Boolean = true,
) {
    BasicTextField(
        value = value,
        onValueChange = onValueChange,
        singleLine = singleLine,
        textStyle = Term.mono,
        cursorBrush = SolidColor(Term.green),
        modifier = modifier.border(1.dp, Term.dim).padding(horizontal = 8.dp, vertical = 8.dp),
        decorationBox = { inner ->
            if (value.isEmpty()) TermText(placeholder, color = Term.dim)
            inner()
        },
    )
}

fun Modifier.clickableBack(nav: Navigator): Modifier = this.clickable { nav.back() }

@OptIn(ExperimentalFoundationApi::class)
fun Modifier.combinedClickableReact(onLong: () -> Unit): Modifier =
    this.combinedClickable(onClick = {}, onLongClick = onLong)
