package com.terminalphone.chat.ui

import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp

@Composable
fun ScreenHeader(
    nav: Navigator,
    title: String,
    subtitle: String? = null,
    actions: @Composable RowScope.() -> Unit = {},
) {
    Row(
        Modifier.fillMaxWidth().padding(bottom = Space.sm),
        horizontalArrangement = Arrangement.SpaceBetween,
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            TermText("‹", color = Term.dim, modifier = Modifier.clickableBack(nav).padding(end = Space.sm))
            Column {
                TermText(title)
                if (subtitle != null) TermText(subtitle, color = Term.dim)
            }
        }
        Row(verticalAlignment = Alignment.CenterVertically, content = actions)
    }
    TermDivider()
}

@Composable
fun ReactionChip(emoji: String, count: Int, mine: Boolean, onClick: () -> Unit) {
    val c = if (mine) Term.amber else Term.dim
    Row(
        Modifier
            .padding(end = Space.xs, top = Space.xs)
            .border(1.dp, c)
            .clickable { onClick() }
            .padding(horizontal = Space.sm, vertical = Space.xs),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        TermText("$emoji $count", color = c)
    }
}

@Composable
fun DateSeparator(label: String) {
    Row(
        Modifier.fillMaxWidth().padding(vertical = Space.sm),
        horizontalArrangement = Arrangement.Center,
    ) {
        TermText("─── $label ───", color = Term.dim)
    }
}

@Composable
fun EmptyState(text: String) {
    Box(Modifier.fillMaxWidth().padding(Space.lg), contentAlignment = Alignment.Center) {
        TermText(text, color = Term.dim)
    }
}
