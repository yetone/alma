// The guide in a chat for Alma's browser extension: a turn that needed the
// user's own browser, and stopped because the extension isn't there, gets a
// card under it (BrowserGuideCard.kt). The desktop has the same one
// (desktop-native/internal/app/browser_guide.go), and the rules here are its
// rules, as in iOS's BrowserGuide.swift. The extension goes into a browser
// on the computer, so the phone's buttons are pressed there
// (POST /api/chrome-relay/guide).

package me.yetone.alma.chat

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import me.yetone.alma.networking.AlmaApi
import me.yetone.alma.relay.RelayError
import me.yetone.alma.support.DefaultsKeyValue
import me.yetone.alma.support.JsonValue
import me.yetone.alma.support.KeyValue
import me.yetone.alma.support.sharedStateOf

object BrowserGuide {
    /** What `alma browser` printed, or how things stand now. */
    enum class Need(val code: String) {
        Install("EXTENSION_NOT_INSTALLED"),

        /** It is in a browser that isn't open. */
        Away("EXTENSION_AWAY"),
        Outdated("EXTENSION_OUTDATED"),
        Ready("ready"),
    }

    data class Want(val need: Need, val messageId: String)

    /** What the chat's last turn stopped on. The last call that used the
     *  browser since the user's last message decides, so a turn that got
     *  through after all has no card. */
    fun want(messages: List<ChatMessage>): Want? {
        for (m in messages.asReversed()) {
            if (m.role == MessageRole.User) return null
            for (p in m.parts.asReversed()) {
                if (!used(p)) continue
                return stopped(p)?.let { Want(it, m.id) }
            }
        }
        return null
    }

    private const val GONE = "Chrome extension is not connected"

    private fun relayTool(p: Part) = p.toolName?.startsWith("ChromeRelay") == true

    /** Whether it is a finished call that used the user's browser. */
    private fun used(p: Part): Boolean {
        if (p.kind != PartKind.Tool || p.toolCallId == null || p.output.isNull && p.errorText.isNullOrEmpty()) return false
        return relayTool(p) || firstString(p.input) { if ("alma browser " in it) true else null } == true
    }

    private fun stopped(p: Part): Need? {
        if (relayTool(p)) {
            val gone = p.errorText?.contains(GONE) == true || firstString(p.output) { if (GONE in it) true else null } == true
            return if (gone) Need.Install else null
        }
        return p.errorText?.let(::line) ?: firstString(p.output, read = ::line)
    }

    /** A shell's output is {stdout, stderr}, a string, or an agent's list of
     *  content blocks: any string in it. */
    private fun <R : Any> firstString(v: JsonValue, depth: Int = 0, read: (String) -> R?): R? = when {
        depth > 6 -> null
        v is JsonValue.Str -> read(v.value)
        v is JsonValue.Arr -> v.value.firstNotNullOfOrNull { firstString(it, depth + 1, read) }
        v is JsonValue.Obj -> v.value.values.firstNotNullOfOrNull { firstString(it, depth + 1, read) }
        else -> null
    }

    private val codes = listOf(Need.Install, Need.Away, Need.Outdated)

    /** The code a line starts with; in the middle of one it is only talk. */
    private fun line(s: String): Need? {
        if ("EXTENSION_" !in s) return null
        return s.lineSequence().firstNotNullOfOrNull { l -> codes.firstOrNull { l.startsWith(it.code + ": ") } }
    }

    /** The live status once it is known, the turn's own word until then.
     *  [again]: asked to add it again, though it was seen before. */
    fun now(need: Need, status: BrowserExtensionStatus?, again: Boolean): Need = when {
        status == null -> need
        status.outdated -> Need.Outdated
        status.connected -> Need.Ready
        status.seen && !again -> Need.Away
        else -> Need.Install
    }

    /** "Google Chrome" is Chrome to everyone. */
    fun shortName(name: String): String = name.removePrefix("Google ").removePrefix("Microsoft ")

    /** The cards put away with Not Now, by message. */
    object Closed {
        private const val KEY = "browserGuide.closed"
        private const val CAP = 50
        internal var store: KeyValue = DefaultsKeyValue

        private var state by sharedStateOf<List<String>?>(null)
        val ids: List<String>
            get() = state ?: store.get(KEY)?.let { JsonValue.parse(it) }?.array.orEmpty().mapNotNull { it.string }

        fun add(id: String) {
            if (id in ids) return
            val next = (ids + id).takeLast(CAP)
            state = next
            store.set(KEY, JsonValue.wrap(next).text)
        }
    }
}

/** GET /api/chrome-relay/status. */
data class BrowserExtensionStatus(
    val connected: Boolean = false,
    val outdated: Boolean = false,
    /** It has connected before, so it is in a browser. */
    val seen: Boolean = false,
    /** Alma's app is open on the computer and can press the buttons there. */
    val desktop: Boolean = false,
    val browser: String = "",
    val folderError: String = "",
) {
    companion object {
        fun from(j: JsonValue?) = BrowserExtensionStatus(
            connected = j?.get("connected")?.bool ?: false,
            outdated = j?.get("outdated")?.bool ?: false,
            seen = j?.get("seen")?.bool ?: false,
            desktop = j?.get("desktop")?.bool ?: false,
            browser = BrowserGuide.shortName(j?.get("browser")?.string.orEmpty()),
            folderError = j?.get("extensionError")?.string.orEmpty(),
        )
    }
}

/** A browser on the computer the extension can go into, the one used last
 *  first. [page]: its extensions page, where it has to be pasted: only
 *  macOS opens it. */
data class GuideBrowser(val id: String, val name: String, val page: String? = null)

data class BrowserGuideAnswer(val ok: Boolean, val code: String, val error: String, val browsers: List<GuideBrowser>, val store: Boolean) {
    companion object {
        fun from(j: JsonValue?) = BrowserGuideAnswer(
            ok = j?.get("success")?.bool ?: false,
            code = j?.get("code")?.string.orEmpty(),
            error = j?.get("error")?.string.orEmpty(),
            browsers = j?.get("browsers")?.array.orEmpty().mapNotNull { b ->
                GuideBrowser(b["id"]?.string ?: return@mapNotNull null, b["name"]?.string ?: return@mapNotNull null, b["page"]?.string)
            },
            store = j?.get("store")?.bool ?: false,
        )
    }
}

/** One card's state. It lives with the thread, not with the row: a row
 *  scrolled away comes back as it was. */
class BrowserGuideModel(want: BrowserGuide.Want, private val api: () -> AlmaApi?) {
    val messageId = want.messageId

    /** What the turn said, until the status is known. */
    var need by mutableStateOf(want.need)
    var status by mutableStateOf<BrowserExtensionStatus?>(null); private set

    /** The first answer is in, or isn't coming: the card shows from here on,
     *  so it doesn't change under the reader as it arrives. */
    var settled by mutableStateOf(false); private set
    var browsers by mutableStateOf<List<GuideBrowser>>(emptyList()); private set
    var noBrowser by mutableStateOf(false); private set

    /** The computer can open the extension's page in the Chrome Web Store;
     *  one from before only has the steps by hand. */
    private var store by mutableStateOf(false)
    private var byHand by mutableStateOf(false)

    /** The computer can't press the buttons: an older Alma, or a server
     *  without the app. */
    private var helpless by mutableStateOf(false)
    private var picked by mutableStateOf<String?>(null)

    /** The page for it, the store's or the browser's own, is open there. */
    var opened by mutableStateOf(false); private set
    private var again by mutableStateOf(false)

    /** A button is on its way to the computer. */
    var pressing by mutableStateOf(false); private set
    var failure by mutableStateOf<String?>(null); private set

    /** Counts the times the extension connected while the card was up. */
    var connectedHere by mutableIntStateOf(0); private set
    internal var entered = false
    private var looks = 0

    /** Something of ours floats on the computer's screen. */
    private var floating = false

    val state: BrowserGuide.Need get() = BrowserGuide.now(need, status, again)
    val canHelp: Boolean get() = status?.desktop == true && !helpless
    val viaStore: Boolean get() = store && !byHand

    enum class Way { Store, ByHand }

    /** The way of adding it that isn't on the card, where there are two. */
    val otherWay: Way? get() = if (!store) null else if (byHand) Way.Store else Way.ByHand

    /** The browser the buttons are about: the one picked, the one the
     *  extension was last in, or the one used last. */
    val browser: GuideBrowser?
        get() = (if (state == BrowserGuide.Need.Install) browsers.firstOrNull { it.id == picked } else browsers.firstOrNull { it.name == status?.browser })
            ?: browsers.firstOrNull()

    /** Its name, or null where only "your browser" can be said. */
    val browserName: String?
        get() = status?.browser?.takeIf { state != BrowserGuide.Need.Install && it.isNotEmpty() } ?: browser?.name

    /** Follows the extension while the card is on screen. */
    suspend fun watch(): Nothing {
        while (true) {
            refresh()
            delay(if (state == BrowserGuide.Need.Ready) 15_000 else 2_000)
        }
    }

    suspend fun refresh() {
        val api = api() ?: return
        try {
            val s = api.browserExtensionStatus()
            if (s.desktop && !helpless && browsers.isEmpty() && !(s.connected && !s.outdated)) {
                // With no browser there is one to come: look now and then.
                if (looks % 5 == 0) look(api)
                looks++
            }
            val before = state
            status = s
            if (settled && before != BrowserGuide.Need.Ready && state == BrowserGuide.Need.Ready) connectedHere++
        } catch (e: CancellationException) {
            throw e
        } catch (_: Throwable) {
            // The relay is between connections: the next round asks again.
        }
        settled = true
    }

    private suspend fun look(api: AlmaApi) {
        val answer = try {
            api.pressBrowserGuide("look")
        } catch (e: CancellationException) {
            throw e
        } catch (_: Throwable) {
            helpless = true
            return
        }
        browsers = answer.browsers
        store = store || answer.store
        noBrowser = answer.code == "no_browser"
        // Busy is asked again; anything else won't get better.
        if (!answer.ok && !noBrowser && answer.code != "busy") helpless = true
    }

    fun pick(id: String) {
        if (picked == id) return
        picked = id
        opened = false
    }

    fun addAgain() { again = true }

    fun turn(to: Way) {
        byHand = to == Way.ByHand
        opened = false
        failure = null
    }

    /** Opens the page on the computer: the extension's in the store, or the
     *  browser's own for extensions with the folder over it. */
    suspend fun openStore(): Boolean = openPage("store")
    suspend fun openExtensions(): Boolean = openPage("extensions")

    private suspend fun openPage(action: String): Boolean = press(action).also {
        if (it) {
            opened = true
            floating = true
        }
    }

    suspend fun openBrowser(): Boolean = press("browser")

    private suspend fun press(action: String): Boolean {
        if (pressing) return false
        val api = api()
        if (api == null) {
            failure = RelayError.NotConnected().message
            return false
        }
        pressing = true
        failure = null
        try {
            val answer = api.pressBrowserGuide(action, browser?.id)
            if (answer.ok) return true
            failure = answer.error
        } catch (e: CancellationException) {
            throw e
        } catch (e: Throwable) {
            failure = e.message ?: "Failed"
        } finally {
            pressing = false
        }
        return false
    }

    /** Not Now: the card goes, and what floats on the computer with it. */
    suspend fun close() {
        BrowserGuide.Closed.add(messageId)
        if (!floating) return
        try {
            api()?.pressBrowserGuide("close")
        } catch (e: CancellationException) {
            throw e
        } catch (_: Throwable) {
            // It goes by itself once the extension connects.
        }
    }
}
