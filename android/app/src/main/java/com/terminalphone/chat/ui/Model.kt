package com.terminalphone.chat.ui

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import mobile.Mobile
import org.json.JSONArray

data class Contact(
    val onion: String, val nickname: String, val lastBody: String,
    val lastDir: String, val lastTs: Long, val unread: Int,
) { val label get() = nickname.ifEmpty { onion.take(16) + "…" } }

data class Msg(
    val id: String, val dir: String, val type: String,
    val body: String, val status: String, val ts: Long,
)

data class GMsg(
    val id: String, val dir: String, val sender: String,
    val body: String, val status: String, val ts: Long,
)

data class Group(val id: String, val name: String, val lastBody: String, val lastTs: Long)

data class Member(val onion: String, val status: String)

data class Reaction(val target: String, val emoji: String, val count: Int, val mine: Boolean)

object Repo {
    suspend fun status(): String = withContext(Dispatchers.IO) {
        runCatching { Mobile.status() }.getOrDefault("")
    }

    suspend fun onion(): String = withContext(Dispatchers.IO) {
        runCatching { Mobile.myOnion() }.getOrDefault("")
    }

    suspend fun contacts(): List<Contact> = withContext(Dispatchers.IO) {
        val out = ArrayList<Contact>()
        runCatching {
            val a = JSONArray(Mobile.contacts())
            for (i in 0 until a.length()) {
                val o = a.getJSONObject(i)
                out.add(Contact(
                    o.optString("onion"), o.optString("nickname"),
                    o.optString("last_body"), o.optString("last_dir"),
                    o.optLong("last_ts"), o.optInt("unread"),
                ))
            }
        }
        out
    }

    suspend fun messages(onion: String): List<Msg> = withContext(Dispatchers.IO) {
        val out = ArrayList<Msg>()
        runCatching {
            val a = JSONArray(Mobile.messages(onion))
            for (i in 0 until a.length()) {
                val o = a.getJSONObject(i)
                out.add(Msg(
                    o.optString("id"), o.optString("dir"), o.optString("type", "text"),
                    o.optString("body"), o.optString("status"), o.optLong("ts"),
                ))
            }
        }
        out
    }

    suspend fun groups(): List<Group> = withContext(Dispatchers.IO) {
        val out = ArrayList<Group>()
        runCatching {
            val a = JSONArray(Mobile.groups())
            for (i in 0 until a.length()) {
                val o = a.getJSONObject(i)
                out.add(Group(o.optString("id"), o.optString("name"), o.optString("last_body"), o.optLong("last_ts")))
            }
        }
        out
    }

    suspend fun groupMembers(id: String): List<Member> = withContext(Dispatchers.IO) {
        val out = ArrayList<Member>()
        runCatching {
            val a = JSONArray(Mobile.groupMembers(id))
            for (i in 0 until a.length()) {
                val o = a.getJSONObject(i)
                out.add(Member(o.optString("onion"), o.optString("status")))
            }
        }
        out
    }

    suspend fun groupMessages(id: String): List<GMsg> = withContext(Dispatchers.IO) {
        val out = ArrayList<GMsg>()
        runCatching {
            val a = JSONArray(Mobile.groupMessages(id))
            for (i in 0 until a.length()) {
                val o = a.getJSONObject(i)
                out.add(GMsg(
                    o.optString("id"), o.optString("dir"), o.optString("sender"),
                    o.optString("body"), o.optString("status"), o.optLong("ts"),
                ))
            }
        }
        out
    }

    suspend fun groupReactions(id: String): List<Reaction> = withContext(Dispatchers.IO) {
        val out = ArrayList<Reaction>()
        runCatching {
            val a = JSONArray(Mobile.groupReactions(id))
            for (i in 0 until a.length()) {
                val o = a.getJSONObject(i)
                out.add(Reaction(o.optString("target"), o.optString("emoji"), o.optInt("count"), o.optBoolean("mine")))
            }
        }
        out
    }

    suspend fun sendImage(onion: String, webp: ByteArray): String? = withContext(Dispatchers.IO) {
        runCatching { Mobile.sendImage(onion, webp) }.exceptionOrNull()?.message
    }

    suspend fun imagePath(onion: String, msgID: String): String = withContext(Dispatchers.IO) {
        runCatching { Mobile.imagePath(onion, msgID) }.getOrDefault("")
    }
}
