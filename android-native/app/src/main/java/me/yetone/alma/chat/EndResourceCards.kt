// The files and pages a reply hands over (metadata.endResources): what an
// agent sends with `alma send file` into a chat (POST
// /api/threads/:id/send-document), and a turn's deliverables. The desktop
// shows them as cards at the bottom of the message
// (src/components/ChatMessageEndResources.tsx); the phone showed nothing,
// so a reply that was only files came through as an empty row.

package me.yetone.alma.chat

import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.key
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.FilterQuality
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import me.yetone.alma.agents.HerdrSent
import me.yetone.alma.agents.SentCaption
import me.yetone.alma.markdown.Favicons
import me.yetone.alma.networking.AlmaApi
import me.yetone.alma.support.JsonValue
import me.yetone.alma.support.RemoteImage

data class EndResource(val isFile: Boolean, val target: String, val title: String?, val about: String?) {
    /** What the card is called: the given title, or the file's name. */
    val name: String get() = title ?: if (isFile) HerdrSent.name(target) else target

    val isImage: Boolean get() = isFile && HerdrSent.isImage(target)

    val isVideo: Boolean get() = isFile && ChatFileParts.isVideo(HerdrSent.name(target), null)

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

/** Under a reply, what it hands over: pictures as pictures, videos as
 *  videos, other files as their first page or a line, pages as lines, each
 *  with what it was said to be. */
@Composable
fun EndResourceCards(resources: List<EndResource>, modifier: Modifier = Modifier) {
    // A dev server's page is the computer's own: nothing the phone can open.
    val runs = remember(resources) { ReplyRow.runs(resources.filter { it.route != null || it.webUrl != null }) { !it.isImage && !it.isVideo } }
    if (runs.isEmpty()) return
    Column(modifier, verticalArrangement = Arrangement.spacedBy(8.dp)) {
        runs.forEach { run ->
            val first = run.items.first()
            key(first.target) {
                if (run.rows) Column {
                    ReplyFiles(run.items.mapNotNull { r ->
                        r.route?.let { ReplyFile(HerdrSent.name(r.target), it, AlmaApi.macFilePath(r.target), r.title, r.about.orEmpty()) }
                    })
                    ReplyRows(run.items.filter { it.route == null }, { it.target }) { WebPageRow(it) }
                } else first.route?.let { route ->
                    Column(verticalArrangement = Arrangement.spacedBy(5.dp)) {
                        if (first.isVideo) ChatVideoCard(route, HerdrSent.name(first.target), AlmaApi.macFilePath(first.target))
                        else RemoteImage(route)
                        SentCaption(first.about)
                    }
                }
            }
        }
    }
}

/** A page of the web: its site's own mark, what it is called, where it is. */
@Composable
private fun WebPageRow(r: EndResource) {
    val uri = LocalUriHandler.current
    val web = r.webUrl ?: return
    val host = runCatching { java.net.URI(web).host }.getOrNull().orEmpty()
    ReplyRowLabel(
        // Its address only when it has a name of its own.
        r.title ?: EndResource.address(web),
        Modifier.rowPress { runCatching { uri.openUri(web) } },
        place = if (r.title == null) "" else host,
        caption = r.about.orEmpty(),
        end = ReplyEnd.Out,
    ) { SiteMark(host) }
}

/** A site's icon, a globe until it is here or when it has none. */
@Composable
internal fun SiteMark(host: String) {
    Favicons.version.intValue
    val icon = Favicons.cached(host)?.image
    LaunchedEffect(host) { if (host.isNotEmpty()) Favicons.glyph(host) }
    if (icon == null) ReplySymbol("globe")
    else Image(
        icon, null, Modifier.size(with(LocalDensity.current) { 14.sp.toDp() }).clip(RoundedCornerShape(3.dp)),
        contentScale = ContentScale.Fit, filterQuality = FilterQuality.Medium,
    )
}
