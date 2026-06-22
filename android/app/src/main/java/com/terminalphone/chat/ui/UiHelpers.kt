package com.terminalphone.chat.ui

import java.text.SimpleDateFormat
import java.util.Calendar
import java.util.Date
import java.util.Locale
import kotlin.math.abs

/** Stable index into Term.accents for a given onion. */
fun onionColorIndex(onion: String): Int = abs(onion.hashCode()) % Term.accents.size

private val clockFmt = SimpleDateFormat("HH:mm", Locale.US)
private val dateFmt = SimpleDateFormat("MMM d", Locale.US)

private fun sameDay(a: Long, b: Long): Boolean {
    val ca = Calendar.getInstance().apply { timeInMillis = a }
    val cb = Calendar.getInstance().apply { timeInMillis = b }
    return ca.get(Calendar.YEAR) == cb.get(Calendar.YEAR) &&
        ca.get(Calendar.DAY_OF_YEAR) == cb.get(Calendar.DAY_OF_YEAR)
}

/** "--:--" if ts<=0; "HH:mm" if same day as now; else "MMM d". */
fun relativeTime(ts: Long, now: Long): String = when {
    ts <= 0 -> "--:--"
    sameDay(ts, now) -> clockFmt.format(Date(ts))
    else -> dateFmt.format(Date(ts))
}

/** "today" / "yesterday" / "MMM d". */
fun dayLabel(ts: Long, now: Long): String {
    if (sameDay(ts, now)) return "today"
    val y = Calendar.getInstance().apply { timeInMillis = now; add(Calendar.DAY_OF_YEAR, -1) }
    if (sameDay(ts, y.timeInMillis)) return "yesterday"
    return dateFmt.format(Date(ts))
}

/** Fold a list into runs of consecutive items sharing the same key (order preserved). */
fun <T> groupRuns(items: List<T>, keyOf: (T) -> String): List<List<T>> {
    val out = ArrayList<List<T>>()
    var cur = ArrayList<T>()
    var curKey: String? = null
    for (it in items) {
        val k = keyOf(it)
        if (curKey == null || k == curKey) {
            cur.add(it); curKey = k
        } else {
            out.add(cur); cur = arrayListOf(it); curKey = k
        }
    }
    if (cur.isNotEmpty()) out.add(cur)
    return out
}

private fun bareOnion(o: String) = o.removeSuffix(".onion")

/** "you" if self; else nickname if known/non-empty; else short onion. */
fun displayName(onion: String, nickByOnion: Map<String, String>, selfOnion: String): String {
    if (bareOnion(onion) == bareOnion(selfOnion)) return "you"
    val nick = nickByOnion[onion] ?: nickByOnion[bareOnion(onion)] ?: nickByOnion[onion + ".onion"]
    if (!nick.isNullOrEmpty()) return nick
    return onion.take(8) + "…"
}
