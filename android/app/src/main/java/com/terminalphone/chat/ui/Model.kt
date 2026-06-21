package com.terminalphone.chat.ui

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

object Repo {
    fun status(): String = runCatching { Mobile.status() }.getOrDefault("")
    fun onion(): String = runCatching { Mobile.myOnion() }.getOrDefault("")

    fun contacts(): List<Contact> {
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
        return out
    }

    fun messages(onion: String): List<Msg> {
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
        return out
    }
}
