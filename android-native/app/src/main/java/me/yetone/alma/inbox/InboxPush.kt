// The silent push a computer sends when chats left its inbox (docs/inbox.md,
// "On the phones"): their notifications leave the phone, answered or read
// there. Nothing is shown and nothing rings.
// Port of Inbox/InboxPush.swift; Android's icon has no number to keep.

package me.yetone.alma.inbox

import android.os.Bundle
import me.yetone.alma.networking.InboxItem

/** A chat that left the inbox, and when (ms): what was put up of it until
 *  then can go; one that came later is of something new. */
data class InboxGone(val ref: String, val at: Long = Long.MAX_VALUE) {
    /** [note] speaks of this chat, on the computer [mac] when both are known:
     *  two computers' panes can have the same id. */
    fun settles(note: NoteOf, posted: Long, mac: String?): Boolean =
        note.ref == ref && posted <= at && (mac.isNullOrEmpty() || note.mac.isNullOrEmpty() || note.mac == mac)

    companion object {
        fun of(i: InboxItem) = InboxGone(NoteOf.ref(i.open.threadId, i.open.pane))

        /** `alma:<thread>@<ms> herdr:<pane>@<ms>`; a pane's id has colons of
         *  its own. */
        fun parse(s: String?): List<InboxGone> = s.orEmpty().split(' ').mapNotNull { one ->
            val cut = one.lastIndexOf('@')
            val at = if (cut < 0) null else one.substring(cut + 1).toLongOrNull()
            val ref = one.take(maxOf(cut, 0))
            if (at == null || ref.removePrefix("alma:").removePrefix("herdr:").let { it.isEmpty() || it == ref }) null else InboxGone(ref, at)
        }
    }
}

/** Which chat a notification is of, kept on it: the app that put it up may be
 *  long gone. A squad's news and a summary speak of more than one, and have
 *  none. */
data class NoteOf(val ref: String, val mac: String?) {
    fun bundle() = Bundle().apply {
        putString(REF, ref)
        putString(MAC, mac)
    }

    companion object {
        private const val REF = "alma.of"
        private const val MAC = "alma.ofMac"

        fun ref(threadId: String, pane: String?): String = if (pane.isNullOrEmpty()) "alma:$threadId" else "herdr:$pane"

        fun from(b: Bundle?): NoteOf? = b?.getString(REF)?.let { NoteOf(it, b.getString(MAC)) }
    }
}

/** The times of the daily reminder (Settings → Daily Inbox Reminder), "HH:MM"
 *  by the computer's clock. */
object InboxReminder {
    /** The hours, and [at] if it is none of them. */
    fun times(at: String): List<String> {
        val hours = (0..23).map { "%02d:00".format(java.util.Locale.ROOT, it) }
        return if (at.isEmpty() || at in hours) hours else (hours + at).sorted()
    }

    /** A date with that time, for the phone's own way to write it. */
    fun at(t: String): java.util.Date? {
        val (h, m) = t.split(':').mapNotNull { it.toIntOrNull() }.takeIf { it.size == 2 } ?: return null
        return java.util.GregorianCalendar(2001, 0, 1, h, m).time
    }
}
