package com.terminalphone.chat

import com.terminalphone.chat.ui.*
import org.junit.Assert.*
import org.junit.Test
import java.util.Calendar

class UiHelpersTest {
    private fun day(y: Int, m: Int, d: Int, h: Int = 12, min: Int = 0): Long {
        val c = Calendar.getInstance()
        c.set(y, m, d, h, min, 0); c.set(Calendar.MILLISECOND, 0)
        return c.timeInMillis
    }

    @Test fun onionColorIndex_isStableAndInRange() {
        val a = onionColorIndex("abcdef.onion")
        assertEquals(a, onionColorIndex("abcdef.onion"))
        assertTrue(a in 0 until Term.accents.size)
    }

    @Test fun relativeTime_zeroIsPlaceholder() {
        assertEquals("--:--", relativeTime(0, day(2026, 5, 21)))
    }

    @Test fun relativeTime_sameDayIsClock() {
        val now = day(2026, 5, 21, 15, 30)
        assertEquals("09:05", relativeTime(day(2026, 5, 21, 9, 5), now))
    }

    @Test fun relativeTime_olderIsDate() {
        val now = day(2026, 5, 21)
        assertEquals("Jun 19", relativeTime(day(2026, 5, 19), now))
    }

    @Test fun dayLabel_todayYesterdayDate() {
        val now = day(2026, 5, 21)
        assertEquals("today", dayLabel(day(2026, 5, 21, 8, 0), now))
        assertEquals("yesterday", dayLabel(day(2026, 5, 20, 8, 0), now))
        assertEquals("Jun 19", dayLabel(day(2026, 5, 19), now))
    }

    @Test fun groupRuns_foldsConsecutiveEqualKeys() {
        val items = listOf("a1", "a2", "b1", "a3")
        val runs = groupRuns(items) { it.substring(0, 1) }
        assertEquals(3, runs.size)
        assertEquals(listOf("a1", "a2"), runs[0])
        assertEquals(listOf("b1"), runs[1])
        assertEquals(listOf("a3"), runs[2])
    }

    @Test fun displayName_selfNicknameAndShort() {
        val nick = mapOf("peer.onion" to "Bob")
        assertEquals("you", displayName("me.onion", nick, "me.onion"))
        assertEquals("you", displayName("me", nick, "me.onion")) // suffix-insensitive
        assertEquals("Bob", displayName("peer.onion", nick, "me.onion"))
        assertEquals("zzzzzzzz…", displayName("zzzzzzzzABCD", emptyMap(), "me.onion"))
    }
}
