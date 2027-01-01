// The computers' lists put together, with an agent's chat once: several
// computers can show the same one, the one it runs on and those that see it
// from afar. The same rule as iOS's InboxMerge and the desktop's ibxMerge.
package me.yetone.alma.inbox

import me.yetone.alma.networking.InboxItem
import me.yetone.alma.networking.InboxList

/** The row comes from the computer its chat runs on while that one answers,
 *  also when it has nothing to say about the chat; else from the first that
 *  does. */
class InboxMerge(src: List<Source>) {
    /** [away]: it can't be reached, the list is what was seen last. */
    class Source(val computer: String, val list: InboxList, val away: Boolean)

    val rows: List<InboxRow>
    val past: List<InboxRow>
    /** The rows left out, by the chat they are of. */
    val copies: Map<String, List<InboxRow>>
    /** The row that stands for one left out, by its id. */
    val stands: Map<String, String>

    init {
        val home = HashMap<String, Int>()
        src.forEachIndexed { i, s -> if (s.list.core.isNotEmpty() && !s.away) home.putIfAbsent(s.list.core, i) }
        class Pick(val src: Int, val rank: Int)
        val from = HashMap<String, Pick>()
        src.forEachIndexed { i, s ->
            for (it in s.list.items + s.list.read) {
                val chat = it.open.mesh.ifEmpty { null } ?: continue
                val core = chat.substringBefore('|')
                val h = home[core]
                val pick = when {
                    h != null -> Pick(h, 0)
                    s.away -> Pick(i, if (s.list.core == core) 2 else 3)
                    else -> Pick(i, 1)
                }
                val had = from[chat]
                if (had == null || pick.rank < had.rank) from[chat] = pick
            }
        }
        val left = LinkedHashMap<String, MutableList<InboxRow>>()
        val shown = HashMap<String, String>()
        fun rows(of: (InboxList) -> List<InboxItem>) = src.flatMapIndexed { i, s ->
            of(s.list).map { InboxRow(s.computer, it) }.filter { r ->
                val chat = r.item.open.mesh
                val here = chat.isEmpty() || from[chat]?.src == i
                if (!here) left.getOrPut(chat) { ArrayList() }.add(r) else if (chat.isNotEmpty()) shown.putIfAbsent(chat, r.id)
                here
            }
        }
        rows = rows { it.items }
        past = rows { it.read }
        copies = left
        stands = buildMap { for ((chat, rs) in left) shown[chat]?.let { id -> for (r in rs) put(r.id, id) } }
    }
}
