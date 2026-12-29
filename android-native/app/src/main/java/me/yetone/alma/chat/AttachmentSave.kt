// Shared long-press "Save to Device" flow for Android attachment cards.
// Single tap stays unchanged (open/preview); long press opens a compact
// IosMenu offering Android's system Save-As picker (ACTION_CREATE_DOCUMENT),
// then streams the file through the card's existing safe download chain into
// the user-selected Uri with cancellation and failure cleanup.

package me.yetone.alma.chat

import android.app.Activity
import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.provider.DocumentsContract
import android.webkit.MimeTypeMap
import android.widget.Toast
import androidx.activity.compose.LocalActivityResultRegistryOwner
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContract
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalContext
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import me.yetone.alma.agents.AgentError
import me.yetone.alma.design.IosMenu
import me.yetone.alma.design.MenuItem
import me.yetone.alma.support.ErrorText
import me.yetone.alma.support.Haptics
import me.yetone.alma.support.L10n
import java.io.File
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.net.URI

/**
 * Coordinates child long-press claims with an enclosing message row's
 * [longPressMenu] on the main thread: when a press lands on an attachment card
 * that owns its own long-press menu, the parent message row skips its own
 * long-press timer for that finger without consuming the down event (so taps
 * and list scrolling are unaffected).
 */
internal object ChildLongPress {
    @Volatile private var activePointerId: Long = Long.MIN_VALUE
    @Volatile private var activeDownUptimeMs: Long = Long.MIN_VALUE

    fun claim(pointerId: Long, downUptimeMs: Long) {
        activePointerId = pointerId
        activeDownUptimeMs = downUptimeMs
    }

    fun claimed(pointerId: Long, downUptimeMs: Long): Boolean =
        activePointerId == pointerId && activeDownUptimeMs == downUptimeMs

    internal fun reset() {
        activePointerId = Long.MIN_VALUE
        activeDownUptimeMs = Long.MIN_VALUE
    }
}

/** Claims a press on [PointerEventPass.Main] without consuming it so an
 *  enclosing message row's [longPressMenu] will not also open. */
internal fun Modifier.claimChildLongPress(enabled: Boolean = true): Modifier =
    if (!enabled) this else pointerInput(Unit) {
        awaitEachGesture {
            val down = awaitFirstDown(requireUnconsumed = false, pass = PointerEventPass.Main)
            ChildLongPress.claim(down.id.value, down.uptimeMillis)
        }
    }

internal data class SaveDocumentRequest(val fileName: String, val mimeType: String)

/** Dynamic-MIME wrapper around Android's system Save-As picker (`ACTION_CREATE_DOCUMENT`). */
internal class CreateDocumentContract : ActivityResultContract<SaveDocumentRequest, Uri?>() {
    override fun createIntent(context: Context, input: SaveDocumentRequest): Intent =
        Intent(Intent.ACTION_CREATE_DOCUMENT).apply {
            addCategory(Intent.CATEGORY_OPENABLE)
            type = input.mimeType
            putExtra(Intent.EXTRA_TITLE, input.fileName)
        }

    override fun parseResult(resultCode: Int, intent: Intent?): Uri? =
        if (resultCode == Activity.RESULT_OK) intent?.data else null
}

internal sealed interface SaveOutcome {
    data object Saved : SaveOutcome
    data class Failed(val message: String) : SaveOutcome
}

internal object AttachmentSave {
    const val ACTION_LABEL = "Save to Device"
    const val ACTION_SYMBOL = "arrow.down.to.line"
    const val SAVING_LABEL = "Saving…"
    const val SAVED_LABEL = "Saved"
    const val FALLBACK_ERROR = "Couldn't save"
    const val NO_FILE_MANAGER_ERROR = "No file manager available to save files."
    const val PERMISSION_DENIED_ERROR = "Permission denied while saving."
    const val DEFAULT_MIME = "application/octet-stream"
    const val COPY_BUFFER_BYTES = 16 * 1024

    private val RESERVED_CHARS = Regex("[:*?\"<>|]")
    private val CONTROL_CHARS = Regex("[\\u0000-\\u001F\\u007F]")

    private val MIME_TO_EXT = mapOf(
        "video/mp4" to "mp4",
        "video/quicktime" to "mov",
        "video/x-m4v" to "m4v",
        "video/webm" to "webm",
        "audio/mpeg" to "mp3",
        "audio/mp4" to "m4a",
        "audio/x-m4a" to "m4a",
        "audio/wav" to "wav",
        "audio/x-wav" to "wav",
        "image/png" to "png",
        "image/jpeg" to "jpg",
        "image/webp" to "webp",
        "image/gif" to "gif",
        "application/pdf" to "pdf",
        "text/plain" to "txt",
        "text/markdown" to "md",
        "text/html" to "html",
        "text/csv" to "csv",
        "application/json" to "json",
        "application/xml" to "xml",
        "application/zip" to "zip",
        "application/gzip" to "gz",
    )

    private val EXT_TO_MIME = mapOf(
        "pdf" to "application/pdf",
        "md" to "text/markdown",
        "markdown" to "text/markdown",
        "mdx" to "text/markdown",
        "txt" to "text/plain",
        "text" to "text/plain",
        "log" to "text/plain",
        "csv" to "text/csv",
        "html" to "text/html",
        "htm" to "text/html",
        "json" to "application/json",
        "xml" to "application/xml",
        "yaml" to "text/yaml",
        "yml" to "text/yaml",
        "zip" to "application/zip",
        "gz" to "application/gzip",
        "tar" to "application/x-tar",
        "png" to "image/png",
        "jpg" to "image/jpeg",
        "jpeg" to "image/jpeg",
        "webp" to "image/webp",
        "gif" to "image/gif",
        "svg" to "image/svg+xml",
        "mp4" to "video/mp4",
        "m4v" to "video/x-m4v",
        "mov" to "video/quicktime",
        "webm" to "video/webm",
        "mkv" to "video/x-matroska",
        "mp3" to "audio/mpeg",
        "m4a" to "audio/mp4",
        "wav" to "audio/wav",
        "doc" to "application/msword",
        "docx" to "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
        "xls" to "application/vnd.ms-excel",
        "xlsx" to "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
        "ppt" to "application/vnd.ms-powerpoint",
        "pptx" to "application/vnd.openxmlformats-officedocument.presentationml.presentation",
    )

    /** Normalizes a MIME string, stripping parameters like `; charset=utf-8`. */
    internal fun normalizeMime(mediaType: String?): String? =
        mediaType?.substringBefore(';')?.trim()?.lowercase()?.takeIf { it.contains('/') }

    /** Extension for a known MIME type, or null. */
    internal fun extensionForMime(mediaType: String?): String? {
        val norm = normalizeMime(mediaType) ?: return null
        return MIME_TO_EXT[norm]
            ?: runCatching { MimeTypeMap.getSingleton()?.getExtensionFromMimeType(norm) }.getOrNull()?.takeIf { it.isNotBlank() }
    }

    /** Produces a safe basename suitable for Android's Save-As title. */
    fun sanitizeFileName(raw: String?, mediaType: String? = null): String {
        var name = raw.orEmpty()
            .trim()
            .trimEnd('/', '\\')
            .substringAfterLast('/')
            .substringAfterLast('\\')
        name = CONTROL_CHARS.replace(name, "")
        name = RESERVED_CHARS.replace(name, "_").trim()
        // Reject traversal markers or dot-only names.
        if (name.isEmpty() || name.all { it == '.' }) name = "File"
        if (ChatFileParts.extension(name).isEmpty()) {
            extensionForMime(mediaType)?.let { name = "$name.$it" }
        }
        return name
    }

    /**
     * Picks the best Save-As filename from a card's display title and its
     * underlying path or URL, preserving the file extension when the display
     * title omits it (e.g. `EndResource` with `title = "Q3 Report"` and
     * `path = "/Users/me/Q3-report.pdf"`).
     */
    fun suggestedFileName(displayName: String?, sourcePathOrUrl: String? = null, mediaType: String? = null): String {
        val sourceLeaf = sourcePathOrUrl?.trim()?.takeIf { it.isNotEmpty() && !it.startsWith("data:") }?.let { src ->
            val path = runCatching { URI(src).path }.getOrNull()?.takeIf { it.isNotEmpty() } ?: src.substringBefore('?').substringBefore('#')
            path.trimEnd('/', '\\').substringAfterLast('/').substringAfterLast('\\').takeIf { it.isNotEmpty() && !it.all { c -> c == '.' } }
        }
        val cleanDisplay = displayName?.trim()?.takeIf { it.isNotEmpty() }?.let { sanitizeFileName(it) }
        if (cleanDisplay != null && cleanDisplay != "File") {
            if (ChatFileParts.extension(cleanDisplay).isNotEmpty()) return cleanDisplay
            val ext = sourceLeaf?.let { ChatFileParts.extension(it) }?.takeIf { it.isNotEmpty() }
                ?: extensionForMime(mediaType)
            return if (ext != null) "$cleanDisplay.$ext" else cleanDisplay
        }
        if (sourceLeaf != null) return sanitizeFileName(sourceLeaf, mediaType)
        return sanitizeFileName(displayName, mediaType)
    }

    /** Concrete MIME type for SAF `ACTION_CREATE_DOCUMENT`. */
    fun mimeType(fileName: String, explicitMediaType: String? = null): String {
        val explicit = normalizeMime(explicitMediaType)
        if (explicit != null && explicit != DEFAULT_MIME && explicit != "*/*") return explicit
        val ext = ChatFileParts.extension(fileName).lowercase()
        if (ext.isNotEmpty()) {
            EXT_TO_MIME[ext]?.let { return it }
            runCatching { MimeTypeMap.getSingleton()?.getMimeTypeFromExtension(ext) }.getOrNull()
                ?.takeIf { it.isNotBlank() }?.let { return it }
        }
        return explicit ?: DEFAULT_MIME
    }

    /** Streams [input] into [output] in bounded chunks, invoking [onChunk] for
     *  cooperative cancellation checks. */
    fun copyStream(input: InputStream, output: OutputStream, onChunk: () -> Unit = {}): Long {
        val buf = ByteArray(COPY_BUFFER_BYTES)
        var total = 0L
        while (true) {
            onChunk()
            val n = input.read(buf)
            if (n < 0) break
            if (n > 0) {
                onChunk()
                output.write(buf, 0, n)
                total += n
            }
        }
        output.flush()
        return total
    }

    /** Copies a downloaded cache file into the SAF destination [destination]. */
    suspend fun writeFileToUri(context: Context, source: File, destination: Uri) {
        withContext(Dispatchers.IO) {
            val resolver = context.contentResolver
            val out = try {
                resolver.openOutputStream(destination, "wt")
            } catch (_: IllegalArgumentException) {
                resolver.openOutputStream(destination)
            } catch (_: UnsupportedOperationException) {
                resolver.openOutputStream(destination)
            } ?: throw IOException(FALLBACK_ERROR)
            source.inputStream().use { input ->
                out.use { output ->
                    val ctx = currentCoroutineContext()
                    copyStream(input, output) { ctx.ensureActive() }
                }
            }
        }
    }

    /** Removes an empty or partially written SAF document on cancel or failure. */
    fun deleteQuietly(context: Context, uri: Uri) {
        val deleted = runCatching { DocumentsContract.deleteDocument(context.contentResolver, uri) }.getOrDefault(false)
        if (!deleted) {
            runCatching { context.contentResolver.delete(uri, null, null) }
        }
    }

    /** User-facing message for a save failure (never called for [CancellationException]). */
    fun errorMessage(error: Throwable): String = when (error) {
        is ChatFileParts.Failure -> error.message?.takeIf { it.isNotBlank() } ?: FALLBACK_ERROR
        is AgentError -> error.message?.takeIf { it.isNotBlank() } ?: FALLBACK_ERROR
        is ActivityNotFoundException -> NO_FILE_MANAGER_ERROR
        is SecurityException -> PERMISSION_DENIED_ERROR
        else -> ErrorText.of(error, FALLBACK_ERROR)
    }

    /**
     * Runs [fetch] then [write]; on any failure or coroutine cancellation,
     * invokes [cleanup] inside [NonCancellable] so no empty SAF file is left
     * behind. Rethrows [CancellationException].
     */
    suspend fun executeSave(
        fetch: suspend () -> File,
        write: suspend (File) -> Unit,
        cleanup: suspend () -> Unit,
    ): SaveOutcome = try {
        val file = fetch()
        write(file)
        SaveOutcome.Saved
    } catch (e: CancellationException) {
        withContext(NonCancellable) { runCatching { cleanup() } }
        throw e
    } catch (e: Throwable) {
        withContext(NonCancellable) { runCatching { cleanup() } }
        SaveOutcome.Failed(errorMessage(e))
    }
}

@Stable
internal class AttachmentSaver<D : Any>(
    private val scope: CoroutineScope,
    private val launchPicker: (SaveDocumentRequest) -> Unit,
    private val canFetch: () -> Boolean,
    private val unavailableMessageProvider: () -> String,
    private val fileNameProvider: () -> String,
    private val mediaTypeProvider: () -> String?,
    private val saveToUri: suspend (D) -> SaveOutcome,
    private val onSavedToast: () -> Unit,
    private val onErrorToast: (String) -> Unit = {},
    private val onImpact: () -> Unit = { Haptics.impact(Haptics.Impact.Medium) },
    private val onNotify: (Haptics.Notify) -> Unit = { Haptics.notify(it) },
) {
    var menuExpanded by mutableStateOf(false)
        private set
    var busy by mutableStateOf(false)
        private set
    var status by mutableStateOf<String?>(null)
        private set
    var error by mutableStateOf<String?>(null)
        private set

    private var feedbackJob: Job? = null

    fun openMenu() {
        if (busy) return
        onImpact()
        menuExpanded = true
    }

    fun dismissMenu() {
        menuExpanded = false
    }

    fun clearFeedback() {
        feedbackJob?.cancel()
        status = null
        error = null
    }

    private fun reportError(message: String) {
        error = message
        onNotify(Haptics.Notify.Error)
        onErrorToast(message)
    }

    fun saveToDevice() {
        if (busy) return
        clearFeedback()
        if (!canFetch()) {
            reportError(unavailableMessageProvider())
            return
        }
        val name = AttachmentSave.sanitizeFileName(fileNameProvider(), mediaTypeProvider())
        val mime = AttachmentSave.mimeType(name, mediaTypeProvider())
        try {
            launchPicker(SaveDocumentRequest(name, mime))
        } catch (e: Throwable) {
            reportError(AttachmentSave.errorMessage(e))
        }
    }

    internal fun onDestinationPicked(uri: D?) {
        // User cancelled the system Save-As dialog: stay quiet.
        if (uri == null || busy) return
        busy = true
        clearFeedback()
        scope.launch {
            try {
                when (val outcome = saveToUri(uri)) {
                    SaveOutcome.Saved -> {
                        onNotify(Haptics.Notify.Success)
                        onSavedToast()
                        status = AttachmentSave.SAVED_LABEL
                        feedbackJob?.cancel()
                        feedbackJob = scope.launch {
                            delay(1600)
                            if (status == AttachmentSave.SAVED_LABEL) status = null
                        }
                    }
                    is SaveOutcome.Failed -> reportError(outcome.message)
                }
            } finally {
                busy = false
            }
        }
    }
}

/** Shared long-press "Save to Device" controller for any attachment card. */
@Composable
internal fun rememberAttachmentSaver(
    key: Any?,
    fileName: String,
    mediaType: String? = null,
    canFetch: () -> Boolean = { true },
    unavailableMessage: String = "Not connected to your computer.",
    showErrorToast: Boolean = false,
    fetch: suspend () -> File,
): AttachmentSaver<Uri> {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val currentFileName by rememberUpdatedState(fileName)
    val currentMediaType by rememberUpdatedState(mediaType)
    val currentCanFetch by rememberUpdatedState(canFetch)
    val currentUnavailable by rememberUpdatedState(unavailableMessage)
    val currentShowErrorToast by rememberUpdatedState(showErrorToast)
    val currentFetch by rememberUpdatedState(fetch)
    val saverHolder = remember(key) { arrayOfNulls<AttachmentSaver<Uri>>(1) }

    val launcher = if (LocalActivityResultRegistryOwner.current != null) {
        rememberLauncherForActivityResult(CreateDocumentContract()) { uri ->
            saverHolder[0]?.onDestinationPicked(uri)
        }
    } else null

    val saver = remember(key, launcher) {
        val appContext = context.applicationContext
        AttachmentSaver<Uri>(
            scope = scope,
            launchPicker = { req ->
                val l = launcher ?: throw ActivityNotFoundException(AttachmentSave.NO_FILE_MANAGER_ERROR)
                l.launch(req)
            },
            canFetch = { currentCanFetch() },
            unavailableMessageProvider = { currentUnavailable },
            fileNameProvider = { currentFileName },
            mediaTypeProvider = { currentMediaType },
            saveToUri = { uri ->
                AttachmentSave.executeSave(
                    fetch = { currentFetch() },
                    write = { file -> AttachmentSave.writeFileToUri(appContext, file, uri) },
                    cleanup = { withContext(Dispatchers.IO) { AttachmentSave.deleteQuietly(appContext, uri) } },
                )
            },
            onSavedToast = {
                runCatching { Toast.makeText(appContext, L10n.tr(AttachmentSave.SAVED_LABEL), Toast.LENGTH_SHORT).show() }
            },
            onErrorToast = { msg ->
                if (currentShowErrorToast) {
                    runCatching { Toast.makeText(appContext, L10n.tr(msg), Toast.LENGTH_SHORT).show() }
                }
            },
        )
    }
    saverHolder[0] = saver
    return saver
}

/** Shared long-press menu offering "Save to Device" anchored to the enclosing card Box. */
@Composable
internal fun AttachmentSaveMenu(saver: AttachmentSaver<*>, enabled: Boolean = true) {
    IosMenu(
        expanded = saver.menuExpanded,
        onDismiss = saver::dismissMenu,
        items = listOf(
            MenuItem(
                title = AttachmentSave.ACTION_LABEL,
                symbol = AttachmentSave.ACTION_SYMBOL,
                enabled = enabled && !saver.busy,
            ) { saver.saveToDevice() },
        ),
    )
}
