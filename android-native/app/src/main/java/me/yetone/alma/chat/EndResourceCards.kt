// The files and pages a reply hands over (metadata.endResources): what an
// agent sends with `alma send file` into a chat (POST
// /api/threads/:id/send-document), and a turn's deliverables. The desktop
// shows them as cards at the bottom of the message
// (src/components/ChatMessageEndResources.tsx); the phone showed nothing,
// so a reply that was only files came through as an empty row.

package me.yetone.alma.chat

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.runtime.Composable
import androidx.compose.runtime.key
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.unit.dp
import me.yetone.alma.agents.HerdrSent
import me.yetone.alma.agents.SentCaption
import me.yetone.alma.agents.SentFileCard
import me.yetone.alma.networking.AlmaApi
import me.yetone.alma.support.JsonValue
import me.yetone.alma.support.RemoteImage

data class EndResource(val isFile: Boolean, val target: String, val title: String?, val about: String?) {
    /** What the card is called: the given title, or the file's name. */
    val name: String get() = title ?: if (isFile) HerdrSent.name(target) else target

    val isImage: Boolean get() = isFile && HerdrSent.isImage(target)

    /** The computer's route for the file (`/api/files-abs-binary`, as the
     *  desktop's own previews read files on disk). */
    val route: String? get() = if (isFile) AlmaApi.backendImagePath(target) else null

    /** A page the phone can open itself; a dev server on the computer it can't. */
    val webUrl: String?
        get() {
            if (isFile) return null
            val u = runCatching { java.net.URI(target) }.getOrNull() ?: return null
            val scheme = u.scheme?.lowercase()
            val host = u.host?.lowercase() ?: return null
            if (scheme != "http" && scheme != "https") return null
            if (host == "localhost" || host == "127.0.0.1" || host == "0.0.0.0") return null
            return target
        }

    companion object {
        private val SCHEME = Regex("^https?://", RegexOption.IGNORE_CASE)

        /** "alma.now/docs": a page's address without the scheme. */
        fun address(url: String): String = url.replaceFirst(SCHEME, "").removeSuffix("/")

        private val DRIVE = Regex("^[A-Za-z]:[\\\\/]")

        fun from(j: JsonValue): EndResource? {
            fun text(key: String) = j[key]?.string?.trim()?.ifEmpty { null }
            return when (j["type"]?.string) {
                "file" -> {
                    val path = text("path") ?: return null
                    if (!path.startsWith("/") && !path.startsWith("~/") && !DRIVE.containsMatchIn(path)) return null
                    EndResource(true, path, text("title"), text("description"))
                }
                "website" -> EndResource(false, text("target") ?: return null, text("title"), text("description"))
                else -> null
            }
        }
    }
}

/** Under a reply, what it hands over: pictures as pictures, other files and
 *  pages as rows that open them, neighbours on one surface, each with what
 *  it was said to be. */
@Composable
fun EndResourceCards(resources: List<EndResource>, modifier: Modifier = Modifier) {
    // A dev server's page is the computer's own: nothing the phone can open.
    val runs = remember(resources) { ReplyRow.runs(resources.filter { it.route != null || it.webUrl != null }) { !it.isImage } }
    if (runs.isEmpty()) return
    Column(modifier, verticalArrangement = Arrangement.spacedBy(8.dp)) {
        runs.forEach { run ->
            val first = run.items.first()
            key(first.target) {
                if (run.rows) ReplyRows(run.items, { it.target }) { EndResourceRow(it) }
                else first.route?.let { route ->
                    Column(verticalArrangement = Arrangement.spacedBy(5.dp)) {
                        RemoteImage(route)
                        SentCaption(first.about)
                    }
                }
            }
        }
    }
}

@Composable
private fun EndResourceRow(r: EndResource) {
    val uri = LocalUriHandler.current
    val route = r.route
    val web = r.webUrl
    if (route != null) SentFileCard(route, r.target, r.name, r.about)
    else if (web != null) ReplyRowLabel(
        // Its address only when it has a name of its own.
        r.title ?: EndResource.address(web),
        Modifier.rowPress { runCatching { uri.openUri(web) } },
        place = if (r.title == null) "" else runCatching { java.net.URI(web).host }.getOrNull().orEmpty(),
        caption = r.about.orEmpty(),
        end = ReplyEnd.Out,
    ) { ReplySymbol("globe") }
}
