// Text, images and files shared to Alma from another app (the system
// share sheet, a link from X or the browser, photos from the gallery, a
// PDF from Files): the reader picks the chat, and its composer takes the
// words after its own draft and the items as attachments, to add a word
// and send. iOS:
// the AlmaShare extension, ShareTargetSheet.swift and
// ComposerView.takeShare (Discord: ɴᴇᴋᴏ).

package me.yetone.alma.chat

import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.SystemClock
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import me.yetone.alma.app.AppModel
import me.yetone.alma.design.*

/** What was shared, waiting for its chat. Stale after ten minutes: a
 *  share left behind while pairing shouldn't turn up much later. */
data class SharedText(val text: String, val uris: List<Uri> = emptyList(), val at: Long = SystemClock.elapsedRealtime()) {
    val expired: Boolean get() = SystemClock.elapsedRealtime() - at > 10 * 60_000
}

/** A share placed in a chat, on its way into that chat's composer. */
data class ShareDraft(val threadId: String, val text: String, val uris: List<Uri> = emptyList())

object ShareIntent {
    /** As many items as iOS's share extension takes. */
    const val MAX_ITEMS = 10

    /** The words of an ACTION_SEND: the text, after its subject when the
     *  sender gave one apart (a page's title beside its link); and the
     *  images or files of an ACTION_SEND / ACTION_SEND_MULTIPLE. */
    fun parse(intent: Intent?): SharedText? {
        val action = intent?.action
        if (action != Intent.ACTION_SEND && action != Intent.ACTION_SEND_MULTIPLE) return null
        val uris = streams(intent).take(MAX_ITEMS)
        val text = intent.getCharSequenceExtra(Intent.EXTRA_TEXT)?.toString()?.trim().orEmpty()
        val subject = intent.getStringExtra(Intent.EXTRA_SUBJECT)?.trim().orEmpty()
        val words = when {
            text.isEmpty() -> subject
            subject.isEmpty() || text.contains(subject) -> text
            else -> "$subject\n$text"
        }
        // A file's own name is often sent as its subject: no words then.
        val said = if (uris.isNotEmpty() && text.isEmpty()) "" else words
        if (said.isEmpty() && uris.isEmpty()) return null
        return SharedText(said, uris)
    }

    private fun streams(intent: Intent): List<Uri> {
        val list: List<Uri>? = if (intent.action == Intent.ACTION_SEND_MULTIPLE) {
            if (Build.VERSION.SDK_INT >= 33) intent.getParcelableArrayListExtra(Intent.EXTRA_STREAM, Uri::class.java)
            else @Suppress("DEPRECATION") intent.getParcelableArrayListExtra(Intent.EXTRA_STREAM)
        } else {
            val one = if (Build.VERSION.SDK_INT >= 33) intent.getParcelableExtra(Intent.EXTRA_STREAM, Uri::class.java)
            else @Suppress("DEPRECATION") intent.getParcelableExtra(Intent.EXTRA_STREAM)
            listOfNotNull(one)
        }
        val fromClip = intent.clipData?.let { c -> (0 until c.itemCount).mapNotNull { c.getItemAt(it).uri } }.orEmpty()
        // Only another app's content: never a file:// path into Alma's own storage.
        return (list.orEmpty() + fromClip).distinct().filter { it.scheme == "content" }
    }
}

/** "Send to": a new chat, Alma's conversation, then the recent chats. */
@Composable
fun ShareTargetSheet(app: AppModel, share: SharedText, onDismiss: () -> Unit, pick: (String?) -> Unit) {
    var query by remember { mutableStateOf("") }
    val personalId = me.yetone.alma.personal.PersonalThread.stored(app.pairing?.id)
    val chats = remember(app.threads, query, personalId) {
        val q = query.trim()
        val all = app.threads
            .filter { !it.isBackgroundRun && it.id != personalId && it.gtdStatus != "archived" }
            .sortedByDescending { it.updatedAt }
        if (q.isEmpty()) all.take(40) else all.filter { it.displayTitle.contains(q, ignoreCase = true) }
    }
    IosSheet(onDismiss = onDismiss, background = Theme.Surface.background) {
        Box(Modifier.fillMaxWidth().padding(top = 2.dp).height(44.dp).padding(horizontal = 16.dp)) {
            Box(Modifier.align(Alignment.Center).padding(horizontal = 48.dp)) { NavTitle("Send to") }
            Box(Modifier.align(Alignment.CenterStart)) { NavCircleButton("xmark", "Cancel") { onDismiss() } }
        }
        val summary = share.text.ifEmpty { if (share.uris.size == 1) "1 item" else "${share.uris.size} items" }
        T(summary, IosFont.footnote, Theme.Text.secondary,
            Modifier.fillMaxWidth().padding(horizontal = 22.dp, vertical = 8.dp), maxLines = 3)
        SearchField(query, { query = it }, "Search", Modifier.padding(horizontal = 16.dp, vertical = 6.dp).testTag("shareSearch"))
        val navBottom = WindowInsets.navigationBars.asPaddingValues().calculateBottomPadding()
        LazyColumn(Modifier.fillMaxWidth().weight(1f, fill = false), contentPadding = PaddingValues(top = 4.dp, bottom = navBottom + 16.dp)) {
            if (query.isBlank()) {
                item("new") { ShareRow("New chat", "square.and.pencil") { pick(null) } }
                if (personalId != null) item("alma") { ShareRow("Alma", "sparkle") { pick(personalId) } }
            }
            if (query.isNotBlank() && chats.isEmpty()) {
                item("empty") {
                    T("No results", IosFont.subheadline, Theme.Text.secondary, Modifier.fillMaxWidth().padding(24.dp), align = TextAlign.Center)
                }
            }
            items(chats, key = { it.id }) { t -> ShareRow(t.displayTitle, "bubble.left", verbatim = true) { pick(t.id) } }
        }
    }
}

@Composable
private fun ShareRow(title: String, symbol: String, verbatim: Boolean = false, onClick: () -> Unit) {
    Row(
        Modifier.fillMaxWidth().pressableRow(onClick = onClick).heightIn(min = 48.dp).padding(horizontal = 22.dp, vertical = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Sym(symbol, IosFont.body, Theme.accent)
        T(title, IosFont.body, Theme.Text.primary, Modifier.weight(1f), maxLines = 1, verbatim = verbatim)
    }
}
