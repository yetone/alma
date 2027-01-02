package me.yetone.alma.personal

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.DpOffset
import kotlinx.coroutines.launch
import me.yetone.alma.app.AppModel
import me.yetone.alma.chat.ComposerDrafts
import me.yetone.alma.chat.ComposerReferences
import me.yetone.alma.design.IosMenu
import me.yetone.alma.design.MenuItem
import me.yetone.alma.support.Defaults
import me.yetone.alma.support.Haptics
import me.yetone.alma.support.sharedIntStateOf
import me.yetone.alma.support.sharedStateOf
import me.yetone.alma.threads.ThreadGrouping
import me.yetone.alma.threads.ThreadsLayout

/** A conversation that was Alma's main one before (GET /api/personal/past). */
data class PastMainThread(val threadId: String, val title: String)

/** Newest first; a computer older than the list answers 404: none. */
suspend fun me.yetone.alma.networking.AlmaApi.personalPast(): List<PastMainThread> {
    val r = backend.get("/api/personal/past")
    if (r.status == 404) return emptyList()
    return check(r).json?.get("threads")?.array.orEmpty().mapNotNull { j ->
        val id = j["threadId"]?.string?.takeIf { it.isNotEmpty() } ?: return@mapNotNull null
        PastMainThread(id, j["title"]?.string.orEmpty())
    }
}

/** Bumped when the menu makes another conversation Alma's (New Chat): a
 *  home already on screen follows it. */
object AlmaMain {
    var switches by sharedIntStateOf(0)
        private set

    fun switchTo(id: String, pairingId: String?) {
        PersonalThread.store(id, pairingId)
        movedFrom = null
        switches++
    }

    /** The conversation she just left for a new one, until home has said so. */
    var movedFrom by sharedStateOf<String?>(null)

    /**
     * She started a new conversation by herself, the topic having changed
     * (X: @T_t__biu): what is typed but not sent goes along, and home moves
     * there. Nothing is opened: whoever is somewhere else stays there.
     */
    fun follow(app: AppModel, from: String, to: String, byHerself: Boolean = true) {
        val pairing = app.pairing?.id
        if (from == to || PersonalThread.devThread != null || PersonalThread.stored(pairing) != from) return
        moveDraft(pairing, from, to)
        val typing = app.openThreadModel(from)?.composerFocused == true
        switchTo(to, pairing)
        if (byHerself) movedFrom = from
        if (typing) app.threadModel(to).focusComposer()
    }

    /**
     * Another device made [main] her conversation (New Chat on the
     * computer): this phone goes along at once. It used to hear of it only
     * when it connected again, and wrote in the old one until then. The
     * computer is asked again first: the event may be from before a change
     * made here.
     */
    fun changedElsewhere(app: AppModel, main: String?) {
        val pairing = app.pairing?.id
        if (!mayFollow(PersonalThread.stored(pairing), main)) return
        val api = app.api ?: return
        app.scope.launch {
            val now = runCatching { api.personalOverview()?.threadId }.getOrNull()
            val from = PersonalThread.stored(pairing)
            if (app.pairing?.id != pairing || from == null || now == null || !mayFollow(from, now)) return@launch
            if (app.threads.none { it.id == now } && !api.threadExists(now)) return@launch
            follow(app, from, now, byHerself = false)
        }
    }

    /** Nothing kept here yet (or a draft): home finds hers by itself. */
    fun mayFollow(stored: String?, main: String?): Boolean =
        !main.isNullOrEmpty() && !stored.isNullOrEmpty() && stored != main && !stored.startsWith("draft-")

    fun moveDraft(pairing: String?, from: String, to: String) {
        val typed = ComposerDrafts.load(pairing, from)
        if (typed.isNullOrBlank() || ComposerDrafts.hasDraft(pairing, to)) return
        ComposerDrafts.save(pairing, to, typed)
        ComposerDrafts.save(pairing, from, "")
    }
}

/**
 * Desktop's New chat on Alma's card: a fresh conversation becomes her main
 * one. Hers still a New Chat with nothing in it is that conversation
 * already: another would only leave an empty "New Chat" behind.
 * Returns the conversation to show, null when nothing could be made.
 */
suspend fun startNewAlmaChat(app: AppModel, current: String?): String? {
    val pairing = app.pairing?.id
    val old = current ?: PersonalThread.stored(pairing)
    if (old != null) {
        if (old.startsWith("draft-")) return old
        val m = app.openThreadModel(old)
        val t = app.threads.firstOrNull { it.id == old }
        if (m != null && m.loaded && m.messages.isEmpty() && !m.isGenerating &&
            t != null && t.title == NEW_TITLE && !app.isFavorited(t)
        ) return old
    }
    val api = app.api ?: return null
    val t = app.createThread(NEW_TITLE)
    api.setPersonalMain(t.id)
    AlmaMain.switchTo(t.id, pairing)
    return t.id
}

private const val NEW_TITLE = "New Chat"

/**
 * The long-press menu on Alma's conversation (her face over it, her card on
 * the list): desktop's card menu, New chat and Past chats first, then what a
 * chat row's menu does. No Rename: hers keeps its name, as on desktop.
 */
@Composable
fun AlmaThreadMenu(
    app: AppModel,
    expanded: Boolean,
    onDismiss: () -> Unit,
    threadId: String?,
    /** The new conversation is shown (home switches to it; the list opens home). */
    onNewChat: (String) -> Unit,
    offset: DpOffset = DpOffset.Zero,
    alignment: Alignment = Alignment.TopStart,
) {
    val context = LocalContext.current
    var past by remember(app.pairing?.id) { mutableStateOf<List<PastMainThread>>(emptyList()) }
    LaunchedEffect(expanded, app.pairing?.id) {
        if (!expanded) return@LaunchedEffect
        val api = app.api ?: return@LaunchedEffect
        past = runCatching { api.personalPast() }.getOrNull() ?: past
    }
    val id = threadId?.takeUnless { it.startsWith("draft-") }
    val t = id?.let { tid -> app.threads.firstOrNull { it.id == tid } }
    val online = app.status.isOnline
    val gtd = ThreadsLayout.of(Defaults.string("threads.layout")) == ThreadsLayout.Gtd
    val busy = t != null && app.archiveBlocked(t)
    val items = buildList {
        add(MenuItem("New Chat", "square.and.pencil", enabled = online) {
            Haptics.selection()
            app.scope.launch {
                val made = runCatching { startNewAlmaChat(app, threadId) }.getOrNull()
                if (made != null) onNewChat(made) else Haptics.notify(Haptics.Notify.Warning)
            }
        })
        val shown = past.filter { it.threadId != id }
        if (shown.isNotEmpty()) add(MenuItem("Past Chats", "clock.arrow.circlepath", children = shown.take(20).map { p ->
            MenuItem(p.title.ifEmpty { NEW_TITLE }, "bubble.left") { app.open(p.threadId, push = true) }
        }))
        if (t != null) {
            add(MenuItem.Divider)
            if (t.id in app.newReplies.unseen) add(MenuItem("Mark as Read", "checkmark.message") { app.newReplies.markSeen(t.id) })
            add(MenuItem("Copy Reference", "at") {
                val label = ComposerReferences.sanitizeLabel(t.title.ifEmpty { "Untitled" })
                val cm = context.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
                cm.setPrimaryClip(ClipData.newPlainText("reference", "@[$label](alma://thread/${t.id})"))
                Haptics.selection()
            })
            add(MenuItem(if (app.isFavorited(t)) "Unfavorite" else "Favorite", if (app.isFavorited(t)) "star.slash" else "star") {
                app.scope.launch { app.toggleFavorite(t) }
            })
            if (gtd) add(MenuItem("Set Status", "checklist", enabled = online, children = ThreadGrouping.GTD_STATUSES.map { st ->
                MenuItem(st.title, st.symbol, checked = t.gtdStatus == st.id, enabled = online && !(st.id == "archived" && busy)) {
                    Haptics.selection()
                    app.scope.launch { app.setThreadStatus(t.id, st.id) }
                }
            }))
            if (!gtd && !t.isArchived && !busy) add(MenuItem("Archive", "archivebox", enabled = online) { app.scope.launch { app.archiveThread(t.id) } })
            add(MenuItem("Delete", "trash", destructive = true) { app.scope.launch { app.deleteThread(t.id) } })
        }
    }
    IosMenu(expanded, onDismiss, items, offset = offset, alignment = alignment)
}
