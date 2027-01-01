// A file in a reply shows itself: its own first page as a small sheet of
// paper, as large beside another as the two are on a desk. One file has its
// name and what it was said to be at its side; several stand on a shelf,
// their bottom edges level, each over its name. The computer that has the
// file draws the page (GET /api/files-abs-face, server-go/internal/fileface);
// a note's page is set here from its first lines. A file without a face (an
// archive, a kind that computer can't draw) is a quiet line after the others
// (ReplyRows.kt). Port of Chat/ReplySheets.swift.

package me.yetone.alma.chat

import android.content.ComponentCallbacks2
import android.content.res.Configuration
import android.graphics.Bitmap
import android.graphics.Paint
import android.graphics.Typeface
import android.text.StaticLayout
import android.text.TextPaint
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.InteractionSource
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.PressInteraction
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.composed
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.geometry.RoundRect
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.FilterQuality
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.drawscope.DrawScope
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.clipPath
import androidx.compose.ui.graphics.drawscope.drawIntoCanvas
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.nativeCanvas
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.layout.Layout
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Constraints
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.dp
import java.nio.ByteBuffer
import java.nio.ByteOrder
import kotlin.math.ceil
import kotlin.math.max
import kotlin.math.min
import kotlin.math.roundToInt
import kotlin.math.sqrt
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import me.yetone.alma.app.LocalApp
import me.yetone.alma.agents.LocalHerdrComputer
import me.yetone.alma.agents.rememberSentFile
import me.yetone.alma.app.AppModel
import me.yetone.alma.artifacts.FileKind
import me.yetone.alma.design.IosFont
import me.yetone.alma.design.LocalDark
import me.yetone.alma.design.Motion
import me.yetone.alma.design.Spinner
import me.yetone.alma.design.SpinnerSize
import me.yetone.alma.design.Sym
import me.yetone.alma.design.T
import me.yetone.alma.design.Theme
import me.yetone.alma.design.medium
import me.yetone.alma.design.plainEffects
import me.yetone.alma.design.tabular
import me.yetone.alma.networking.AlmaApi
import me.yetone.alma.networking.Backend
import me.yetone.alma.app.ConnectionStatus
import me.yetone.alma.personal.byteSize
import me.yetone.alma.support.Defaults
import me.yetone.alma.support.DiskCache
import me.yetone.alma.support.ImageCache
import me.yetone.alma.support.LocalKeepsEnd
import me.yetone.alma.support.Platform
import me.yetone.alma.support.sharedStateOf

/** A file a reply hands over. */
internal data class ReplyFile(
    /** The file's own name: what it opens and is kept as. */
    val name: String,
    /** The computer's route that serves it. */
    val route: String,
    /** Where it is on the paired computer, which draws its face; null on a
     *  machine that computer only reaches. */
    val path: String? = null,
    /** What it was called, when that isn't its name. */
    val title: String? = null,
    val caption: String = "",
    /** Read from the reply's words: shown once the computer says it is there. */
    val guessed: Boolean = false,
) {
    val kind: String = ChatFileParts.extension(name).lowercase()

    /** The name without its kind, which the line under it says. */
    val shown: String
        get() {
            val name = title ?: name
            val ext = ChatFileParts.extension(name)
            return if (ext.isEmpty() || ext.lowercase() != kind) name else name.dropLast(ext.length + 1)
        }
}

// MARK: - Faces

/** One file's face, as far as it is known. */
internal class FileFace {
    enum class Standing { Unknown, Drawn, None }

    private val standingState = sharedStateOf(Standing.Unknown)
    private val imageState = sharedStateOf<ImageBitmap?>(null)
    private val ratioState = sharedStateOf<Float?>(null)
    private val bytesState = sharedStateOf(0L)
    private val thereState = sharedStateOf<Boolean?>(null)

    var standing by standingState
    var image by imageState
    /** Its width over its height; kept when the picture is let go. */
    var ratio by ratioState
    var bytes by bytesState
    /** Whether the computer has such a file, once it was asked. */
    var there by thereState

    /** When it was asked (ms), and the ask under way. */
    internal var asked = 0L
    internal var asking: Job? = null
    /** The answer it was drawn from: the same again changes nothing. */
    internal var blob: ByteArray? = null
    /** How many places on the screen show it: their picture is not let go. */
    internal var shown = 0
    internal var seen = 0L
}


/**
 * The faces of files on the paired computers. One is kept on the phone and
 * shown at once when its chat is opened again, while the computer is asked
 * what the file looks like now. Used on the main thread.
 */
internal class FileFaces(
    private val disk: DiskCache,
    /** Kinds of file a computer had no page for: such a file is a line from
     *  the start, not a blank sheet that then folds up. */
    private var faceless: Set<String>,
    private val keep: (Set<String>) -> Unit,
    /** Its loads: a row that leaves the screen doesn't stop another's. */
    private val scope: CoroutineScope,
    private val now: () -> Long = System::currentTimeMillis,
    private val drawing: (ByteArray) -> Pair<ImageBitmap, Long>? = ::draw,
) {
    private val faces = HashMap<String, FileFace>()
    /** Computers whose Alma is from before faces. */
    private val before = HashSet<String>()

    fun face(path: String, scope: String?): FileFace = faces.getOrPut("${scope.orEmpty()}\n$path") {
        // It was there the last time: a chat opened again has it from the start.
        FileFace().apply { if (disk.has(diskKey(path, scope))) there = true }
    }

    /** Whether to show it: a path read from words may name nothing. */
    fun isThere(file: ReplyFile, scope: String?): Boolean =
        !file.guessed || (file.path != null && face(file.path, scope).there == true)

    /** Whether the file is a sheet, or will be as soon as its page is here. */
    fun isSheet(file: ReplyFile, scope: String?): Boolean {
        if (file.path == null || !canHave(file.kind)) return false
        return when (face(file.path, scope).standing) {
            FileFace.Standing.Drawn -> true
            FileFace.Standing.None -> false
            FileFace.Standing.Unknown -> file.kind in notes || (scope.orEmpty() !in before && kindKey(file.kind, scope) !in faceless)
        }
    }

    /**
     * Shows what is kept of the file's face, then asks for it as it is now.
     * [guessed]: the path was read from words, so whether there is such a
     * file is asked too, of any kind of file.
     */
    suspend fun load(path: String, kind: String, guessed: Boolean, scope: String?, backend: Backend) {
        if (!guessed && !canHave(kind)) return
        val face = face(path, scope)
        face.asking?.let { return it.join() }
        if (!due(face, guessed)) return
        val job = this.scope.launch {
            try {
                fetch(path, kind, guessed, face, scope, backend)
            } finally {
                face.asking = null
            }
        }
        if (job.isActive) face.asking = job
        job.join()
    }

    /** Whether to ask: not again what was answered a moment ago, but soon
     *  for a file that wasn't there (an agent may name it before writing it). */
    private fun due(face: FileFace, guessed: Boolean): Boolean = when {
        guessed && face.there == null -> true
        face.there == false -> face.asked < now() - 4_000
        else -> (face.image == null && face.standing != FileFace.Standing.None) || face.asked < now() - 60_000
    }

    private sealed interface Answer {
        class Page(val blob: ByteArray) : Answer
        /** It is there, for all that is known, and has no face. */
        data object Faceless : Answer
        data object Gone : Answer
        /** Busy or broken, which is not "has none". */
        data object Unknown : Answer
    }

    private suspend fun fetch(path: String, kind: String, guessed: Boolean, face: FileFace, scope: String?, backend: Backend) {
        val key = diskKey(path, scope)
        if (face.image == null) withContext(Dispatchers.IO) { disk.data(key) }?.let { blob ->
            if (!take(blob, face)) face.bytes = bytes(blob)
            face.there = true
        }
        // Asked a moment ago: only its picture had been let go.
        if (!due(face, guessed)) return
        var answer = if (canHave(kind)) ask(path, kind, scope, backend) else Answer.Faceless
        if (guessed && answer == Answer.Faceless) answer = look(path, kind, backend)
        when (answer) {
            Answer.Unknown -> return
            is Answer.Page -> {
                val blob = answer.blob
                face.asked = now()
                if (!take(blob, face)) {
                    face.bytes = bytes(blob)
                    face.image = null
                    face.blob = null
                    face.standing = FileFace.Standing.None
                }
                face.there = true
                withContext(Dispatchers.IO) { disk.store(blob, key) }
            }
            Answer.Faceless, Answer.Gone -> {
                face.asked = now()
                face.image = null
                face.blob = null
                face.standing = FileFace.Standing.None
                if (answer == Answer.Gone) face.there = false
                withContext(Dispatchers.IO) { disk.remove(key) }
            }
        }
    }

    /** The file's page, or a note's first lines. */
    private suspend fun ask(path: String, kind: String, scope: String?, backend: Backend): Answer {
        val note = kind in notes
        val q = AlmaApi.query("path" to path)
        val r = try {
            backend.get(if (note) "/api/files-abs$q&maxBytes=$NOTE_BYTES" else "/api/files-abs-face$q")
        } catch (e: CancellationException) {
            throw e
        } catch (_: Throwable) {
            return Answer.Unknown
        }
        if (!r.isOK) {
            val said = r.json?.get("error")?.string.orEmpty()
            if (said == "Route not found") {
                before += scope.orEmpty()
                return Answer.Faceless
            }
            if (said.startsWith("No preview")) {
                remember(kind, scope, none = true)
                return Answer.Faceless
            }
            return if (r.status in GONE) Answer.Gone else Answer.Unknown
        }
        if (note) {
            val text = r.json?.get("content")?.string ?: return Answer.Unknown
            return Answer.Page(pack(text.toByteArray(), kind, note = true, bytes = r.json?.get("size")?.double?.toLong() ?: 0))
        }
        before -= scope.orEmpty()
        remember(kind, scope, none = false)
        val size = r.headers.entries.firstOrNull { it.key.equals("x-alma-file-size", ignoreCase = true) }?.value
        return Answer.Page(pack(r.body, kind, note = false, bytes = size?.toLongOrNull() ?: 0))
    }

    /** Whether there is such a file: its size alone, kept like a page, so the
     *  chat opened again has the file's line at once. */
    private suspend fun look(path: String, kind: String, backend: Backend): Answer {
        val r = try {
            backend.get("/api/files-abs${AlmaApi.query("path" to path)}&maxBytes=1")
        } catch (e: CancellationException) {
            throw e
        } catch (_: Throwable) {
            return Answer.Unknown
        }
        if (!r.isOK) return if (r.status in GONE) Answer.Gone else Answer.Unknown
        return Answer.Page(pack(ByteArray(0), kind, note = false, bytes = r.json?.get("size")?.double?.toLong() ?: 0))
    }

    /** Draws an answer, or one kept from before. False when it is no picture. */
    private suspend fun take(blob: ByteArray, face: FileFace): Boolean {
        if (face.image != null && face.blob.contentEquals(blob)) return true
        val (image, bytes) = withContext(Dispatchers.Default) { runCatching { drawing(blob) }.getOrNull() } ?: return false
        face.blob = blob
        face.bytes = bytes
        face.ratio = image.width.toFloat() / max(image.height, 1)
        face.image = image
        face.seen = now()
        face.standing = FileFace.Standing.Drawn
        letGo(all = false)
        return true
    }

    private fun remember(kind: String, scope: String?, none: Boolean) {
        val key = kindKey(kind, scope)
        if ((key in faceless) == none) return
        faceless = if (none) faceless + key else faceless - key
        keep(faceless)
    }

    /** The pictures of files no longer on the screen go, the shapes stay:
     *  every one when memory is short, else the oldest past [KEPT]. */
    fun letGo(all: Boolean) {
        val idle = faces.values.filter { it.image != null && it.shown == 0 }
        val go = if (all) idle else if (idle.size > KEPT) idle.sortedBy { it.seen }.dropLast(KEPT) else return
        for (face in go) {
            face.image = null
            face.blob = null
        }
    }

    /** For tests: a face without a computer. */
    internal fun put(image: ImageBitmap?, bytes: Long, path: String, scope: String?) = face(path, scope).run {
        this.image = image
        ratio = image?.let { it.width.toFloat() / it.height }
        this.bytes = bytes
        standing = if (image == null) FileFace.Standing.None else FileFace.Standing.Drawn
        there = true
        asked = Long.MAX_VALUE
    }

    companion object {
        /** What the computers draw a page of (sheetPages, fileface.go). */
        val pages = setOf(
            "pdf", "doc", "docx", "xls", "xlsx", "ppt", "pptx", "key", "pages", "numbers", "rtf", "odt", "csv", "tsv",
            "epub", "psd", "ai", "eps", "mp4", "mov", "m4v",
        )
        val notes = setOf("md", "markdown", "txt", "json", "yaml", "yml", "toml")
        val wide = setOf("ppt", "pptx", "key", "mp4", "mov", "m4v")
        const val A4 = 210f / 297f
        internal const val NOTE_BYTES = 4096
        private const val FACELESS = "files.faceless"
        /** Pictures kept of files that are off the screen, some 2 MB each. */
        private const val KEPT = 24
        private val GONE = setOf(400, 403, 404)

        val shared: FileFaces by lazy {
            FileFaces(
                DiskCache.shared,
                Defaults.stringList(FACELESS).orEmpty().toSet(),
                { Defaults.setStringList(FACELESS, it.sorted()) },
                CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate),
            ).also { faces ->
                Platform.context.registerComponentCallbacks(object : ComponentCallbacks2 {
                    override fun onTrimMemory(level: Int) { if (level >= ComponentCallbacks2.TRIM_MEMORY_RUNNING_LOW) faces.letGo(all = true) }
                    override fun onConfigurationChanged(newConfig: Configuration) {}
                    @Deprecated("Deprecated in Java")
                    override fun onLowMemory() = faces.letGo(all = true)
                })
            }
        }

        fun canHave(kind: String): Boolean = kind in pages || kind in notes

        /** Which computer's files these are: what draws a face and what asks
         *  for it name it the same way. */
        fun scope(app: AppModel?, computer: String?): String? = app?.api(computer)?.scope ?: computer ?: app?.pairing?.id

        private fun diskKey(path: String, scope: String?) = DiskCache.key(scope.orEmpty(), path, "face")
        private fun kindKey(kind: String, scope: String?) = "${scope.orEmpty()}|$kind"

        // What is kept: how large the file is, whether the rest is a note's
        // first lines or a picture, the kind of file, and the rest.
        fun pack(body: ByteArray, kind: String, note: Boolean, bytes: Long): ByteArray {
            val name = kind.toByteArray().let { if (it.size > 255) it.copyOf(255) else it }
            return ByteBuffer.allocate(10 + name.size + body.size).order(ByteOrder.LITTLE_ENDIAN)
                .putLong(bytes).put(if (note) 1 else 0).put(name.size.toByte()).put(name).put(body).array()
        }

        fun bytes(blob: ByteArray): Long = if (blob.size < 8) 0 else ByteBuffer.wrap(blob).order(ByteOrder.LITTLE_ENDIAN).getLong()

        /** A pack's kind and body, or null when it holds a size alone. */
        internal fun unpack(blob: ByteArray): Pair<String, ByteArray>? {
            if (blob.size <= 10) return null
            val start = 10 + (blob[9].toInt() and 0xff)
            if (blob.size < start) return null
            return String(blob, 10, start - 10) to blob.copyOfRange(start, blob.size)
        }

        fun draw(blob: ByteArray): Pair<ImageBitmap, Long>? {
            val (kind, body) = unpack(blob) ?: return null
            if (blob[8].toInt() == 1) return NotePage.draw(String(body), kind).asImageBitmap() to bytes(blob)
            if (body.isEmpty()) return null
            val page = ImageCache.shrink(ImageCache.decode(body, 900 to 900) ?: return null, 900)
            page.setHasMipMap(true) // drawn at a third of its size or less
            return page.asImageBitmap() to bytes(blob)
        }
    }
}

/** A note's first lines, printed on a page. */
internal object NotePage {
    data class Line(
        val text: String,
        val size: Float = 4.6f,
        val bold: Boolean = false,
        val mono: Boolean = false,
        val indent: Float = 0f,
        val gap: Float = 0f,
    )

    private const val TALL = 160f
    private const val WIDE = TALL * FileFaces.A4
    private const val PAD = 10f
    private const val SCALE = 3f

    fun draw(text: String, kind: String): Bitmap {
        val bitmap = Bitmap.createBitmap((WIDE * SCALE).roundToInt(), (TALL * SCALE).roundToInt(), Bitmap.Config.ARGB_8888)
        val canvas = android.graphics.Canvas(bitmap)
        canvas.drawColor(android.graphics.Color.WHITE)
        canvas.clipRect(0f, 0f, bitmap.width - PAD * SCALE, bitmap.height.toFloat())
        var y = PAD
        for (line in lines(text, kind)) {
            y += line.gap
            if (y >= TALL) break
            val paint = TextPaint(Paint.ANTI_ALIAS_FLAG or Paint.SUBPIXEL_TEXT_FLAG).apply {
                textSize = line.size * SCALE
                typeface = if (line.mono) Typeface.MONOSPACE else Typeface.create(Typeface.DEFAULT, if (line.bold) 600 else 400, false)
                color = android.graphics.Color.argb(if (line.bold) 255 else 209, 28, 28, 30)
            }
            val high = line.size * (if (line.bold) 1.25f else 1.5f) * SCALE
            val room = ((WIDE - PAD * 2 - line.indent) * SCALE).toInt()
            val font = paint.fontMetricsInt
            val set = StaticLayout.Builder.obtain(line.text, 0, line.text.length, paint, if (line.mono) 100_000 else room)
                .setIncludePad(false)
                .setUseLineSpacingFromFallbacks(false)
                .setLineSpacing(high - (font.descent - font.ascent), 1f)
                .setMaxLines(if (line.mono) 1 else 40)
                .build()
            canvas.save()
            canvas.translate((PAD + line.indent) * SCALE, y * SCALE)
            set.draw(canvas)
            canvas.restore()
            y += set.lineCount * high / SCALE
        }
        bitmap.setHasMipMap(true)
        return bitmap
    }

    private val spaces = charArrayOf(' ', '\t')

    /** The desktop's sheetLines: enough Markdown for a page this small. */
    fun lines(source: String, kind: String): List<Line> {
        var text = source.replace("\r\n", "\n").removePrefix("\uFEFF")
        // Cut in the middle of a line, or of a letter.
        if (source.toByteArray().size >= FileFaces.NOTE_BYTES) text.lastIndexOf('\n').let { if (it > 0) text = text.substring(0, it) }
        val md = kind == "md" || kind == "markdown"
        val mono = kind in setOf("json", "yaml", "yml", "toml")
        var rows = text.split('\n')
        if (md && rows.size > 2 && rows[0].trim(*spaces) == "---") {
            val end = rows.drop(1).indexOfFirst { it.trim(*spaces) == "---" }
            if (end >= 0) rows = rows.drop(end + 2)
        }
        val out = ArrayList<Line>()
        var code = false
        var gap = 0f
        for (row in rows) {
            if (out.size >= 24) break
            val t = row.trim(*spaces)
            if (t.isEmpty()) {
                if (out.isNotEmpty()) gap = 3f
                continue
            }
            if (md && (t.startsWith("```") || t.startsWith("~~~"))) {
                code = !code
                continue
            }
            var line = Line(t, gap = gap)
            gap = 0f
            val lead = row.takeWhile { it == ' ' || it == '\t' }.length
            if (mono || code) {
                line = line.copy(size = 4.1f, mono = true, indent = min(lead, 12) * 1.6f)
            } else if (md) {
                line = marked(line, lead)
                if (line.text.isEmpty()) continue
            }
            out += line.copy(text = line.text.take(320), gap = if (out.isEmpty()) 0f else line.gap)
        }
        return out
    }

    private fun marked(line: Line, lead: Int): Line {
        val t = line.text
        val set = when {
            t.startsWith("#") -> {
                val level = t.takeWhile { it == '#' }.length
                val (size, gap) = when (level) { 1 -> 8.5f to 5f; 2 -> 6f to 5f; else -> 5f to 3f }
                line.copy(text = t.drop(level), bold = true, size = size, gap = max(line.gap, gap))
            }
            t.startsWith("- ") || t.startsWith("* ") || t.startsWith("+ ") ->
                line.copy(text = "•  " + t.drop(2), indent = min(lead, 8) * 1.5f, gap = max(line.gap, 1f))
            t.startsWith(">") -> line.copy(text = t.dropWhile { it == '>' || it == ' ' }, indent = 5f)
            t.startsWith("|") -> line.copy(text = if (t.all { it in "|-: " }) "" else t.split('|').filter { it.isNotEmpty() }.joinToString("  "))
            t.all { it in "-*_ " } -> line.copy(text = "")
            else -> line
        }
        return set.copy(text = set.text.replace("**", "").replace("__", "").replace("`", "").trim(*spaces))
    }
}

// MARK: - On the page

/** More than these are lines: a shelf is a look, not a folder. */
private const val MOST = 8

/** Large words need a side of their own. */
internal val tallType: Boolean @Composable get() = LocalDensity.current.fontScale > 1.5f

/** The files of a reply: those with a face as sheets, the others as lines.
 *  [above]: the space over them, when there are any. */
@Composable
internal fun ReplyFiles(files: List<ReplyFile>, above: Dp = 0.dp) {
    if (files.isEmpty()) return
    val app = LocalApp.current
    val computer = LocalHerdrComputer.current
    val scope = FileFaces.scope(app, computer)
    val faces = FileFaces.shared
    LoadFaces(files, computer)

    val here = files.filter { faces.isThere(it, scope) }
    if (here.isEmpty()) return
    val sheets = here.filter { faces.isSheet(it, scope) }.take(MOST)
    val lines = here.filter { file -> sheets.none { it.route == file.route } }
    // What was said of a file, and large words, need a side of their own.
    val beside = sheets.size == 1 || tallType || sheets.any { it.caption.isNotEmpty() }
    // A sheet that takes its page's shape moves the reply's end.
    val shape = here.map { ratio(it, scope) } to sheets.size
    val keeps = LocalKeepsEnd.current
    val drawn = remember { arrayOf<Any?>(null) }
    SideEffect {
        if (drawn[0] != null && drawn[0] != shape) keeps?.invoke()
        drawn[0] = shape
    }
    val room = if (sheets.isEmpty()) 0.dp else 6.dp
    Column(Modifier.fillMaxWidth().padding(top = above + room, bottom = room), Arrangement.spacedBy(10.dp)) {
        if (sheets.isNotEmpty()) if (beside) {
            Column(verticalArrangement = Arrangement.spacedBy(16.dp)) {
                for (file in sheets) key(file.route) { SheetBeside(file, scope) }
            }
        } else {
            ReplyShelf(sheets, sheets.map { ratio(it, scope) }, scope)
        }
        if (lines.isNotEmpty()) ReplyRows(lines, { it.route }) { file -> ReplyFileRow(file, scope) }
    }
}

/** Asks for the faces of [files], and again when the computer is back. */
@Composable
internal fun LoadFaces(files: List<ReplyFile>, computer: String?) {
    val app = LocalApp.current
    val backend = app?.api(computer)?.backend
    val scope = FileFaces.scope(app, computer)
    val link = if (computer != null) "${app?.agents(computer)?.connected == true}" else "${app?.status == ConnectionStatus.Online}"
    val given by rememberUpdatedState(files)
    LaunchedEffect(scope, backend != null, link, files.map { it.route }) {
        if (backend == null) return@LaunchedEffect
        // A file just named may be written a moment later.
        for (wait in longArrayOf(0, 5_000, 20_000)) {
            if (wait > 0) {
                if (given.all { FileFaces.shared.isThere(it, scope) }) break
                delay(wait)
            }
            coroutineScope {
                for (file in given) if (file.path != null) launch { FileFaces.shared.load(file.path, file.kind, file.guessed, scope, backend) }
            }
        }
    }
}

/** Its shape, or its kind's until its page is here, so that what is under it
 *  hardly moves. */
private fun ratio(file: ReplyFile, scope: String?): Float {
    val known = file.path?.let { FileFaces.shared.face(it, scope).ratio }
    return (known ?: if (file.kind in FileFaces.wide) 16f / 9 else FileFaces.A4).coerceIn(0.4f, 2.6f)
}

internal object SheetShape {
    /** Every sheet is as large as an A4 page [tall] high: a slide is wide
     *  and low, as it is on a desk. */
    fun fit(ratio: Float, tall: Float): Size {
        val h = min(min(sqrt(tall * tall * FileFaces.A4 / ratio), tall), 1.6f * tall / ratio)
        return Size((h * ratio).roundToInt().toFloat(), h.roundToInt().toFloat())
    }

    const val TALLEST = 132
    const val LOWEST = 108
    /** Room for a name under a narrow sheet. */
    private const val NARROWEST = 76f

    class Shelf(val tall: Float, val gap: Float, val rows: List<List<Int>>)

    fun cell(ratio: Float, tall: Float): Float = max(fit(ratio, tall).width, NARROWEST)

    /** How tall a page stands on a shelf [width] wide, and the rows: as large
     *  as lets them all stand in one; past that they go on in another. */
    fun shelf(ratios: List<Float>, width: Float): Shelf {
        var best: Shelf? = null
        for (tall in TALLEST downTo LOWEST step 4) {
            val gap = if (tall > 124) 20f else 16f
            val rows = arrayListOf(arrayListOf<Int>())
            var x = 0f
            ratios.forEachIndexed { i, ratio ->
                val w = cell(ratio, tall.toFloat())
                if (x > 0 && x + gap + w > width + 0.5f) {
                    rows += arrayListOf<Int>()
                    x = 0f
                }
                x += (if (x > 0) gap else 0f) + w
                rows.last() += i
            }
            if (best == null || rows.size < best.rows.size) best = Shelf(tall.toFloat(), gap, rows)
            if (rows.size == 1) break
        }
        return best!!
    }
}

/** Sheets side by side over their names, bottom edges level. */
@Composable
private fun ReplyShelf(files: List<ReplyFile>, ratios: List<Float>, scope: String?) {
    Layout({ for (file in files) key(file.route) { ShelfFile(file, scope) } }) { all, limits ->
        val width = if (limits.hasBoundedWidth) limits.maxWidth else 361.dp.roundToPx()
        val shelf = SheetShape.shelf(ratios, width.toDp().value)
        val gap = shelf.gap.dp.roundToPx()
        val under = 8.dp.roundToPx()
        val between = 20.dp.roundToPx()
        val spots = arrayOfNulls<ShelfSpot>(files.size)
        var top = 0
        var wide = 0
        shelf.rows.forEachIndexed { n, row ->
            if (n > 0) top += between
            val sizes = row.map { SheetShape.fit(ratios[it], shelf.tall).let { s -> IntSize(s.width.dp.roundToPx(), s.height.dp.roundToPx()) } }
            val stand = sizes.maxOf { it.height }
            var x = 0
            var low = 0
            row.forEachIndexed { at, i ->
                val sheet = sizes[at]
                val w = min(SheetShape.cell(ratios[i], shelf.tall).dp.roundToPx(), width)
                // Three to a file: the paper, the words, what hears the finger.
                val paper = all[i * 3].measure(Constraints.fixed(sheet.width, sheet.height))
                val words = all[i * 3 + 1].measure(Constraints(maxWidth = w))
                val touch = all[i * 3 + 2].measure(Constraints.fixed(w, sheet.height + under + words.height))
                spots[i] = ShelfSpot(x, top + stand - sheet.height, paper, words, touch, sheet.height + under)
                low = max(low, stand + under + words.height)
                x += w + gap
            }
            wide = max(wide, x - gap)
            top += low
        }
        layout(wide, top) {
            for (s in spots) if (s != null) {
                s.paper.place(s.x, s.y)
                s.words.place(s.x, s.y + s.under)
                s.touch.place(s.x, s.y)
            }
        }
    }
}

private class ShelfSpot(
    val x: Int, val y: Int,
    val paper: androidx.compose.ui.layout.Placeable, val words: androidx.compose.ui.layout.Placeable, val touch: androidx.compose.ui.layout.Placeable,
    val under: Int,
)

/** One file on the shelf: its paper, its words, and what hears the finger. */
@Composable
private fun ShelfFile(file: ReplyFile, scope: String?) {
    val face = file.path?.let { FileFaces.shared.face(it, scope) }
    val tap = rememberFileTap(file)
    val source = remember { MutableInteractionSource() }
    SheetPaper(face, file.kind, tap.busy, source)
    Column(Modifier.clearAndSetSemantics {}, Arrangement.spacedBy(1.dp)) {
        SheetName(file, IosFont.footnote.medium, 3)
        SheetMeta(file, face, tap.note)
    }
    Box(Modifier.sheetTap(file, face, source, tap.tap))
}

/** One file with its name and what was said of it at its side. */
@Composable
private fun SheetBeside(file: ReplyFile, scope: String?) {
    val face = file.path?.let { FileFaces.shared.face(it, scope) }
    val tap = rememberFileTap(file)
    val source = remember { MutableInteractionSource() }
    val sheet = SheetShape.fit(ratio(file, scope), 124f)
    Row(Modifier.fillMaxWidth().sheetTap(file, face, source, tap.tap), Arrangement.spacedBy(14.dp)) {
        SheetPaper(face, file.kind, tap.busy, source, Modifier.size(sheet.width.dp, sheet.height.dp))
        Column(Modifier.weight(1f).heightIn(min = sheet.height.dp).clearAndSetSemantics {}, Arrangement.spacedBy(3.dp, Alignment.Bottom)) {
            SheetName(file, IosFont.subheadline.medium, 3)
            SheetMeta(file, face, tap.note)
            if (file.caption.isNotEmpty()) T(file.caption, IosFont.footnote, Theme.Text.secondary, Modifier.padding(top = 3.dp))
        }
    }
}

/** A file without a face. */
@Composable
private fun ReplyFileRow(file: ReplyFile, scope: String?) {
    val tap = rememberFileTap(file)
    val name = file.title ?: file.name
    SentFileRow(
        name, Modifier.testTag("chat.file").semantics { contentDescription = name }.rowPress(onClick = tap.tap),
        tap.note, tap.busy, file.caption, bytes = file.path?.let { FileFaces.shared.face(it, scope).bytes } ?: 0,
    )
}

/** A tap on the file brings it over and opens it. */
@Composable
internal fun rememberFileTap(file: ReplyFile): me.yetone.alma.agents.SentFileTap {
    val app = LocalApp.current
    val computer = LocalHerdrComputer.current
    val context = LocalContext.current
    return rememberSentFile(file.route, file.name, computer, { FileViewer.show(context, it) }) { app?.backend(computer) }
}

@Composable
private fun Modifier.sheetTap(file: ReplyFile, face: FileFace?, source: MutableInteractionSource, tap: () -> Unit): Modifier {
    val said = listOf(file.title ?: file.name, sheetMeta(file.kind, face?.bytes ?: 0), file.caption).filter { it.isNotEmpty() }.joinToString(", ")
    return testTag("chat.sheet").semantics { contentDescription = said }.clickable(source, null, role = Role.Button, onClick = tap)
}

@Composable
private fun SheetName(file: ReplyFile, font: TextStyle, lines: Int) =
    T(file.shown, font, Theme.Text.primary, maxLines = lines, overflow = TextOverflow.Ellipsis)

/** How far the file has come, in place of its kind and size. */
@Composable
private fun SheetMeta(file: ReplyFile, face: FileFace?, note: String?) =
    T(note ?: sheetMeta(file.kind, face?.bytes ?: 0), IosFont.caption2.tabular, Theme.Text.secondary, maxLines = 1)

/** "PDF · 1.2 MB" */
internal fun sheetMeta(kind: String, bytes: Long): String =
    listOf(kind.uppercase(), if (bytes > 0) byteSize(bytes) else "").filter { it.isNotEmpty() }.joinToString(" · ")

/** The sheet itself: paper, in the light the page has. */
@Composable
internal fun SheetPaper(face: FileFace?, kind: String, loading: Boolean, press: InteractionSource, modifier: Modifier = Modifier) {
    val video = ChatFileParts.isVideo("x.$kind", null)
    val dark = LocalDark.current
    val image = face?.image
    HoldFace(face)
    // Here when it is first drawn: there from the start, without a fade.
    val there by animateFloatAsState(if (image != null) 1f else 0f, tween(220, easing = Motion.enter), label = "sheet")
    val busy by animateFloatAsState(if (loading) 1f else 0f, tween(180, easing = Motion.enter), label = "sheet-load")
    val ground = Theme.Text.primary
    Box(
        modifier.sheetPress(press).drawBehind { paper(image, there, ground, if (video) 6.dp.toPx() else 3.dp.toPx(), dark) }.clearAndSetSemantics {},
        contentAlignment = Alignment.Center,
    ) {
        // Until the page is here: what will lie in this place.
        if (image == null) Sym(if (video) "film" else FileKind.of("x.$kind", false).symbol, 18.dp, Theme.Text.tertiary, Modifier.graphicsLayer { alpha = (1 - there) * (1 - busy) })
        if (video && image != null) PlayMark(Modifier.graphicsLayer { alpha = there * (1 - busy) })
        if (busy > 0f) Box(
            Modifier.fillMaxSize().alpha(busy).background(if (image == null) Color.Transparent else Color.White.copy(alpha = 0.6f)),
            contentAlignment = Alignment.Center,
        ) { Spinner(SpinnerSize.small, if (image == null) Theme.Text.secondary else Color.Black.copy(alpha = 0.55f)) }
    }
}

/** While it is on the screen, a face keeps its picture. */
@Composable
internal fun HoldFace(face: FileFace?) {
    DisposableEffect(face) {
        face?.let { it.shown += 1 }
        onDispose { face?.let { it.shown -= 1; it.seen = System.currentTimeMillis() } }
    }
}

private fun DrawScope.paper(image: ImageBitmap?, there: Float, ground: Color, corner: Float, dark: Boolean) {
    val round = CornerRadius(corner)
    // Two shadows, a sheet's own edge and the desk's: only paper that is
    // there throws them.
    if (image != null && there > 0f) {
        shadow(corner, 1.5f, 1f, (if (dark) 0.35f else 0.06f) * there)
        shadow(corner, 6f, 3f, (if (dark) 0.30f else 0.08f) * there)
    }
    val shape = Path().apply { addRoundRect(RoundRect(Rect(Offset.Zero, size), round)) }
    if (image == null || there < 1f) drawPath(shape, ground.copy(alpha = 0.05f))
    if (image != null) clipPath(shape) {
        drawImage(image, dstSize = IntSize(ceil(size.width).toInt(), ceil(size.height).toInt()), alpha = there, filterQuality = FilterQuality.Medium)
        if (dark) drawRect(Color.Black, alpha = 0.1f * there)
    }
    val line = 0.5.dp.toPx().coerceAtLeast(1f)
    drawRoundRect(
        if (dark) Color.White.copy(alpha = 0.08f) else Color.Black.copy(alpha = 0.12f),
        Offset(line / 2, line / 2), Size(size.width - line, size.height - line), CornerRadius(max(corner - line / 2, 0f)), Stroke(line),
    )
}

/** A shadow as iOS throws it: [radius] is the blur's sigma, [down] how far under. */
private fun DrawScope.shadow(corner: Float, radius: Float, down: Float, alpha: Float) = drawIntoCanvas {
    val paint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        color = android.graphics.Color.WHITE
        setShadowLayer((radius.dp.toPx() - 0.5f).coerceAtLeast(0.5f) / 0.577f, 0f, down.dp.toPx(), Color.Black.copy(alpha = alpha).toArgb())
    }
    it.nativeCanvas.drawRoundRect(0f, 0f, size.width, size.height, corner, corner, paint)
}

@Composable
private fun PlayMark(modifier: Modifier = Modifier) {
    Box(modifier.size(28.dp).background(Color.Black.copy(alpha = 0.45f), CircleShape), contentAlignment = Alignment.Center) {
        Sym("play.fill", 11.dp, Color.White, Modifier.offset(x = 1.dp))
    }
}

/** The finger lifts nothing but the sheet: its name stays put. */
private fun Modifier.sheetPress(source: InteractionSource): Modifier = composed {
    val plain by rememberUpdatedState(plainEffects)
    val size = remember { Animatable(1f) }
    val light = remember { Animatable(1f) }
    LaunchedEffect(source) {
        val pressed = mutableSetOf<PressInteraction.Press>()
        source.interactions.collect { i ->
            when (i) {
                is PressInteraction.Press -> pressed += i
                is PressInteraction.Release -> pressed -= i.press
                is PressInteraction.Cancel -> pressed -= i.press
                else -> return@collect
            }
            val down = pressed.isNotEmpty()
            // Always, not only when it differs (Modifier.pressable).
            launch { size.animateTo(if (down && !plain) 0.97f else 1f, if (down) Motion.press() else Motion.snappy()) }
            launch { light.animateTo(if (down && plain) 0.7f else 1f, tween(120, easing = Motion.enter)) }
        }
    }
    graphicsLayer {
        scaleX = size.value
        scaleY = size.value
        alpha = light.value
    }
}
