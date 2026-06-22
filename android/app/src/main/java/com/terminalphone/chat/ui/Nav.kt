package com.terminalphone.chat.ui

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue

sealed class Screen {
    data object Boot : Screen()
    data object Home : Screen()
    data class Chat(val onion: String) : Screen()
    data object AddContact : Screen()
    data object Identity : Screen()
    data object About : Screen()
    data object Settings : Screen()
    data object VoiceRecord : Screen()
    data class ImageAttach(val onion: String) : Screen()
    data class ImageViewer(val onion: String, val msgId: String) : Screen()
    data object CreateGroup : Screen()
    data class GroupChat(val groupId: String) : Screen()
    data class GroupMembers(val groupId: String) : Screen()
}

class Navigator(start: Screen) {
    private val stack = mutableListOf(start)
    var current by mutableStateOf<Screen>(start)
        private set

    fun go(s: Screen) { stack.add(s); current = s }
    fun replace(s: Screen) { stack[stack.lastIndex] = s; current = s }
    fun back(): Boolean {
        if (stack.size <= 1) return false
        stack.removeAt(stack.lastIndex)
        current = stack.last()
        return true
    }
}
