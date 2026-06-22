package com.terminalphone.chat

import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.BackHandler
import androidx.activity.compose.setContent
import androidx.compose.runtime.remember
import com.terminalphone.chat.ui.*

class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        TorService.start(this) // Tor + listener + worker in the background
        setContent {
            val nav = remember { Navigator(Screen.Boot) }
            BackHandler(enabled = true) { if (!nav.back()) finish() }
            when (val s = nav.current) {
                is Screen.Boot -> BootScreen(nav)
                is Screen.Home -> HomeScreen(nav)
                is Screen.Chat -> ChatScreen(nav, s.onion)
                is Screen.AddContact -> AddContactScreen(nav)
                is Screen.Identity -> IdentityScreen(nav)
                is Screen.About -> AboutScreen(nav)
                is Screen.Settings -> SettingsScreen(nav)
                is Screen.VoiceRecord -> VoiceRecordScreen(nav)
                is Screen.ImageAttach -> ImageAttachScreen(nav, s.onion)
                is Screen.ImageViewer -> ImageViewerScreen(nav, s.onion, s.msgId)
                is Screen.CreateGroup -> CreateGroupScreen(nav)
                is Screen.GroupChat -> GroupChatScreen(nav, s.groupId)
                is Screen.GroupMembers -> GroupMembersScreen(nav, s.groupId)
                else -> TermScaffold { TermText("loading…", color = Term.dim) }
            }
        }
    }
}
