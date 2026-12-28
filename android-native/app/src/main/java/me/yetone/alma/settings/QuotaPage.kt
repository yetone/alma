// Quota left: what each subscription's login on the computer still has, as
// the foot of the desktop's sidebar shows it (quota_glance.go; X: @Karmiator,
// #236). The computer keeps the figures (GET /api/quotas) and asks the
// vendors again when told to (POST /api/quotas/refresh, at most every 20 s).
// Port of Settings/QuotaPage.swift.

package me.yetone.alma.settings

import android.text.format.DateFormat
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import java.time.Duration
import java.time.Instant
import java.time.OffsetDateTime
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import kotlin.math.roundToInt
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import me.yetone.alma.agents.AgentGlyph
import me.yetone.alma.agents.AgentKind
import me.yetone.alma.agents.uiLocale
import me.yetone.alma.app.AppModel
import me.yetone.alma.design.*
import me.yetone.alma.networking.AlmaApi
import me.yetone.alma.networking.ApiError
import me.yetone.alma.networking.AppSettings
import me.yetone.alma.support.ErrorText
import me.yetone.alma.support.Haptics
import me.yetone.alma.support.JsonValue
import me.yetone.alma.support.KeyValue
import me.yetone.alma.support.L10n
import me.yetone.alma.support.PairingScoped

/** One login's windows, as the computer lists it. */
internal data class QuotaAccount(
    val id: String,
    val provider: String,
    val name: String,
    /** What the person calls this login, else its account. */
    val login: String = "",
    val plan: String = "",
    val balance: String = "",
    /** When the figures are from, if not from now. */
    val asOf: Instant? = null,
    /** Windows of a group side by side. */
    val windows: List<Window> = emptyList(),
) {
    data class Window(
        val name: String,
        /** Several windows that belong together ("Gemini", "Claude"). */
        val group: String = "",
        /** Percent used, 0 to 100. */
        val used: Double = 0.0,
        /** The vendor's own words in place of a share ("12 left"). */
        val text: String = "",
        /** The vendor's own count beside the share ("7.48 / 50"). */
        val display: String = "",
        val unlimited: Boolean = false,
        val resetsAt: Instant? = null,
    ) {
        /** Percent left; null where the vendor gives no share. */
        val left: Double? get() = if (text.isEmpty() && !unlimited) (100 - used).coerceIn(0.0, 100.0) else null

        /** A window of one model only ("7 days · Fable"). */
        val ofOneModel: Boolean get() = " · " in name

        /** The name in the phone's language: "5 hours", "7 days · Fable". */
        val title: String
            get() {
                val parts = name.split(" · ")
                val head = when (parts[0]) {
                    "5 hours" -> "5-hour"
                    "7 days" -> "7-day"
                    "Weekly" -> "Weekly"
                    "Month", "Monthly" -> "Monthly"
                    else -> null
                }
                return (listOf(head?.let(L10n::tr) ?: parts[0]) + parts.drop(1)).joinToString(" · ")
            }

        val figure: String
            get() = when {
                text.isNotEmpty() -> text
                unlimited -> L10n.tr("Unlimited")
                display.isNotEmpty() -> display
                else -> "${(left ?: 0.0).roundToInt()}%"
            }

        /** The hour within a day from now, else the day. */
        fun reset(now: Instant, clock: DateTimeFormatter, day: DateTimeFormatter): String? {
            val at = resetsAt?.takeIf { it > now } ?: return null
            val f = if (Duration.between(now, at) >= Duration.ofDays(1)) day else clock
            return L10n.tr("resets " + f.format(at.atZone(ZoneId.systemDefault())))
        }

        companion object {
            fun from(j: JsonValue): Window? {
                val name = j["name"]?.string?.takeIf { it.isNotEmpty() } ?: return null
                return Window(
                    name = name,
                    group = j["group"]?.string.orEmpty(),
                    used = j["used"]?.double ?: 0.0,
                    text = j["text"]?.string.orEmpty(),
                    display = j["display"]?.string.orEmpty(),
                    unlimited = j["unlimited"]?.bool ?: false,
                    resetsAt = instant(j["resetsAt"]?.string),
                )
            }
        }
    }

    /**
     * Percent left for work: the tightest window's. One model's own window
     * counts only where there is no other, and of several groups the one with
     * the most left, since work can move there.
     */
    val left: Double?
        get() {
            val shares = windows.filter { it.left != null }
            val count = shares.filter { !it.ofOneModel }.ifEmpty { shares }
            return count.groupBy { it.group }.values.map { g -> g.minOf { it.left ?: 100.0 } }.maxOrNull()
        }

    /** One named window group with a calculable remaining share. */
    data class Pool(val name: String, val left: Double)

    /** One entry in the home glance bar: either a whole account or one of its pools. */
    data class GlanceItem(
        val id: String,
        val account: QuotaAccount,
        val group: String?,
        val left: Double?,
        val figure: String,
        val groupLabel: String?,
    ) {
        val isLow: Boolean get() = left?.let(QuotaAccount::isLow) == true

        val accessibilityText: String
            get() = listOf(account.name, account.login, group.orEmpty(), figure)
                .filter { it.isNotEmpty() }
                .joinToString(" ")
    }

    fun pinKey(group: String): String = poolPinKey(id, group)

    /**
     * Tightest percentage left within one named group, using the same
     * one-model exclusion rule as [left].
     */
    fun leftInGroup(group: String): Double? {
        val shares = windows.filter { it.group == group && it.left != null }
        val count = shares.filter { !it.ofOneModel }.ifEmpty { shares }
        return count.minOfOrNull { it.left ?: 100.0 }
    }

    /** Named window groups with a calculable share, in window display order. */
    val pools: List<Pool>
        get() {
            val seen = mutableSetOf<String>()
            val out = mutableListOf<Pool>()
            for (w in windows) {
                if (w.group.isBlank() || !seen.add(w.group)) continue
                val left = leftInGroup(w.group) ?: continue
                out += Pool(w.group, left)
            }
            return out
        }

    val hasMultiplePools: Boolean get() = pools.size > 1

    /**
     * Show a per-pool pin button when the account has multiple calculable pools,
     * or when this pool was already pinned (so the user can still unpin it).
     */
    fun canPinPool(group: String, pins: Set<String>): Boolean {
        if (group.isBlank() || leftInGroup(group) == null) return false
        return hasMultiplePools || pinKey(group) in pins
    }

    val glanceFigure: String?
        get() = left?.let { "${it.roundToInt()}%" } ?: balance.ifEmpty { null }

    /** The agent the login is for, whichever way the computer names it. */
    val vendor: String
        get() = when (val p = provider.lowercased()) {
            "claude", "anthropic", "claude-subscription" -> "claude"
            "codex", "openai", "chatgpt" -> "codex"
            "agy", "agy-cli", "agy-tui", "antigravity" -> "agy"
            "grok", "xai" -> "grok"
            "opencode", "opencode-go", "opencode-zen" -> "opencode"
            else -> p
        }

    companion object {
        /** From here down a share stands out. */
        fun isLow(left: Double): Boolean = left.roundToInt() <= 10

        fun from(j: JsonValue): QuotaAccount? {
            val id = j["id"]?.string?.takeIf { it.isNotEmpty() } ?: return null
            val provider = j["provider"]?.string.orEmpty()
            return QuotaAccount(
                id = id,
                provider = provider,
                name = j["name"]?.string ?: provider,
                login = j["label"]?.string?.takeIf { it.isNotEmpty() } ?: j["account"]?.string.orEmpty(),
                plan = j["plan"]?.string.orEmpty(),
                balance = j["balance"]?.string.orEmpty(),
                asOf = instant(j["asOf"]?.string),
                windows = byGroup(j["windows"]?.array.orEmpty().mapNotNull(Window::from)),
            )
        }

        fun byGroup(all: List<Window>): List<Window> = all.groupBy { it.group }.values.flatten()

        /** Claude's logins, Codex's, Antigravity's, then the others as they
         *  come, each vendor's together; an id once. */
        fun sorted(list: List<QuotaAccount>): List<QuotaAccount> {
            val once = list.distinctBy { it.id }
            return (listOf("claude", "codex", "agy") + once.map { it.vendor }).distinct()
                .flatMap { v -> once.filter { it.vendor == v } }
        }

        const val POOL_PIN_SEPARATOR = "::"

        fun poolPinKey(accountId: String, group: String): String = "$accountId$POOL_PIN_SEPARATOR$group"

        /** Short, quiet label for a pinned pool in the compact glance bar. */
        fun shortPoolLabel(group: String, allGroups: List<String> = emptyList()): String {
            fun tokens(raw: String): List<String> {
                val words = raw.trim().split(Regex("\\s+")).filter { it.isNotEmpty() }.toMutableList()
                val drop = setOf("models", "model", "pool", "quota")
                while (words.size > 1 && words.last().lowercased() in drop) {
                    words.removeAt(words.lastIndex)
                }
                val merged = mutableListOf<String>()
                var i = 0
                while (i < words.size) {
                    val w = words[i]
                    if (merged.isNotEmpty() && i + 1 < words.size && (w == "&" || w.lowercased() == "and")) {
                        merged[merged.lastIndex] = "${merged.last()}/${words[i + 1]}"
                        i += 2
                    } else {
                        merged += w
                        i += 1
                    }
                }
                return merged
            }

            val maxLen = 12
            var words = tokens(group)
            var text = words.joinToString(" ")
            if (text.length > maxLen && allGroups.size > 1) {
                val siblingTokens = allGroups.map(::tokens)
                val minWords = siblingTokens.minOfOrNull { it.size } ?: 0
                var shared = 0
                while (shared + 1 < minWords) {
                    val head = siblingTokens[0][shared].lowercased()
                    if (siblingTokens.all { it[shared].lowercased() == head }) {
                        shared += 1
                    } else {
                        break
                    }
                }
                if (shared > 0 && words.size > shared) {
                    words = words.drop(shared)
                    text = words.joinToString(" ")
                }
            }
            if (text.length > maxLen) {
                return text.take(maxLen - 1).trimEnd() + "…"
            }
            return text
        }

        /** In API order, as on desktop. Balances only by request, with
         * automatic selection again if all pinned logins disappeared. */
        fun glance(accounts: List<QuotaAccount>, pins: Set<String>): List<GlanceItem> {
            val pinned = mutableListOf<GlanceItem>()
            for (account in accounts) {
                val figure = account.glanceFigure
                if (account.id in pins && figure != null) {
                    pinned += GlanceItem(account.id, account, group = null, left = account.left, figure = figure, groupLabel = null)
                }
                val pools = account.pools
                val allNames = pools.map { it.name }
                for (pool in pools) {
                    val key = account.pinKey(pool.name)
                    if (key !in pins) continue
                    pinned += GlanceItem(
                        id = key,
                        account = account,
                        group = pool.name,
                        left = pool.left,
                        figure = "${pool.left.roundToInt()}%",
                        groupLabel = shortPoolLabel(pool.name, allNames),
                    )
                }
            }
            if (pinned.isNotEmpty()) return pinned
            return accounts.filter { it.left != null }.groupBy { it.vendor }.values
                .map { group -> group.maxBy { it.left!! } }
                .mapNotNull { a ->
                    val figure = a.glanceFigure ?: return@mapNotNull null
                    GlanceItem(a.id, a, group = null, left = a.left, figure = figure, groupLabel = null)
                }
        }

        internal fun instant(iso: String?): Instant? =
            iso?.let { runCatching { OffsetDateTime.parse(it).toInstant() }.getOrNull() }
    }
}

private fun String.lowercased() = lowercase(java.util.Locale.ROOT)

private fun instant(iso: String?) = QuotaAccount.instant(iso)

/**
 * What the computer's logins have left, and whether some are still being
 * asked. [refresh] has it ask the vendors now.
 */
internal suspend fun AlmaApi.quotas(refresh: Boolean = false): Pair<List<QuotaAccount>, Boolean> {
    val r = check(if (refresh) backend.post("/api/quotas/refresh", JsonValue.Obj(emptyMap())) else backend.get("/api/quotas"))
    return QuotaAccount.sorted(r.json?.get("accounts")?.array.orEmpty().mapNotNull(QuotaAccount::from)) to (r.json?.get("pending")?.bool ?: false)
}

/** What a page of the computer's figures shows. */
internal sealed interface FigureState {
    data object Loading : FigureState
    data object Ready : FigureState
    /** Its Alma is from before the page. */
    data object Old : FigureState
    data class Failed(val why: String) : FigureState
}

/** Two device switches, one set of pins and figures per computer. */
@Stable
internal class QuotaDisplay(private val prefs: KeyValue = PairingScoped.store) {
    enum class Home { Chats, Herdr }

    var chats by mutableStateOf(prefs.get("quota.chats") != "off")
        private set
    var herdr by mutableStateOf(prefs.get("quota.herdr") != "off")
        private set
    private val models = mutableMapOf<String, QuotaStore>()

    fun shows(home: Home, settings: AppSettings): Boolean =
        settings.shows(Feature.Quota) && (if (home == Home.Chats) chats else herdr)

    fun show(home: Home, on: Boolean) {
        if (home == Home.Chats) chats = on else herdr = on
        prefs.set(if (home == Home.Chats) "quota.chats" else "quota.herdr", if (on) null else "off")
    }

    fun model(computer: String?): QuotaStore {
        val key = PairingScoped.key(PairingScoped.QUOTA_PINS, computer)
        return models.getOrPut(key) { QuotaStore(pinsKey = key, prefs = prefs) }
    }

    fun forget(id: String) { models.remove(PairingScoped.key(PairingScoped.QUOTA_PINS, id)) }
    fun reset() { models.clear() }
}

@Stable
internal class QuotaStore(
    private val every: Long = 2_000,
    /** The figures move slowly: once a minute while the page is open. */
    private val rest: Long = 60_000,
    private val pinsKey: String = PairingScoped.QUOTA_PINS,
    private val prefs: KeyValue? = null,
) {
    var state by mutableStateOf<FigureState>(FigureState.Loading)
        private set
    var accounts by mutableStateOf<List<QuotaAccount>>(emptyList())
        private set
    var pending by mutableStateOf(false)
        private set
    private var request: Any? = null
    private var fetchedAt: Long? = null
    var pins by mutableStateOf(prefs?.get(pinsKey)?.let { JsonValue.parse(it)?.array }?.mapNotNull { it.string }.orEmpty().toSet())
        private set
    val glance: List<QuotaAccount.GlanceItem>
        get() = if (state == FigureState.Ready) QuotaAccount.glance(accounts, pins) else emptyList()

    fun togglePin(id: String) {
        pins = if (id in pins) pins - id else pins + id
        prefs?.set(pinsKey, if (pins.isEmpty()) null else JsonValue.wrap(pins.sorted()).text)
    }

    suspend fun load(api: AlmaApi?, refresh: Boolean = false) {
        // A pull to refresh supersedes an automatic read already on the wire.
        if (api == null || (!refresh && request != null)) return
        val ticket = Any()
        request = ticket
        try {
            val (list, more) = api.quotas(refresh)
            currentCoroutineContext().ensureActive()
            if (request !== ticket) return
            fetchedAt = System.nanoTime()
            accounts = list
            pending = more
            state = FigureState.Ready
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            if (request !== ticket) return
            fetchedAt = System.nanoTime()
            pending = false
            if (e is ApiError && (e.status == 404 || e.status == 400)) state = FigureState.Old
            else if (state != FigureState.Ready) state = FigureState.Failed(ErrorText.of(e, "Failed")) // the figures known stay
        } finally {
            if (request === ticket) request = null
        }
    }

    /** Both lists and the page share one snapshot and one request budget. */
    suspend fun follow(api: () -> AlmaApi?) {
        while (currentCoroutineContext().isActive && state != FigureState.Old) {
            val interval = if (pending) every else rest
            val left = fetchedAt?.let { interval - (System.nanoTime() - it) / 1_000_000 } ?: 0L
            if (left > 0) delay(left)
            else if (request == null) api()?.let { load(it) } ?: delay(every)
            else delay(every)
        }
    }
}

@Composable
private fun QuotaWatch(store: QuotaStore, api: AlmaApi?) {
    val owner = LocalLifecycleOwner.current
    // A manual refresh can leave vendors pending during the long sleep.
    LaunchedEffect(owner, store, api, store.pending) {
        if (api != null) owner.repeatOnLifecycle(Lifecycle.State.STARTED) { store.follow { api } }
    }
}

/** Keep the full list within reach even when the figures need to scroll. */
@Composable
internal fun QuotaGlanceBar(
    app: AppModel,
    home: QuotaDisplay.Home,
    modifier: Modifier = Modifier,
    computer: String? = null,
    active: Boolean = true,
    open: () -> Unit,
) {
    if (!app.quotaDisplay.shows(home, app.settings)) return
    val store = app.quotaDisplay.model(computer ?: app.pairing?.id)
    QuotaWatch(store, if (active) app.api(computer) else null)
    val items = store.glance
    if (items.isEmpty()) return
    Row(
        modifier.fillMaxWidth().heightIn(min = 44.dp).testTag("quota.glance").clickable(role = Role.Button, onClick = open),
        horizontalArrangement = Arrangement.spacedBy(8.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        T("Quota Left", IosFont.footnote, Theme.Text.secondary, maxLines = 1)
        Row(
            Modifier.weight(1f).horizontalScroll(rememberScrollState()),
            horizontalArrangement = Arrangement.spacedBy(14.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            for (item in items) {
                val low = item.isLow
                Row(
                    Modifier.clearAndSetSemantics {
                        contentDescription = item.accessibilityText
                    },
                    horizontalArrangement = Arrangement.spacedBy(4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    if (AgentKind.of(item.account.vendor) != null) AgentGlyph(item.account.vendor, Theme.Text.primary, 15.dp)
                    else T(item.account.name, IosFont.footnote, Theme.Text.primary, maxLines = 1)
                    item.groupLabel?.let { label ->
                        T(label, IosFont.caption, Theme.Text.secondary, maxLines = 1)
                    }
                    if (low) Sym("exclamationmark.circle", IosFont.footnote, Theme.Status.failed)
                    T(item.figure, IosFont.footnote.copy(fontFeatureSettings = tabular, fontWeight = FontWeight.Medium),
                        if (low) Theme.Status.failed else Theme.Text.primary, maxLines = 1)
                }
            }
        }
        Sym("chevron.right", IosFont.caption2, Theme.Text.secondary)
    }
}

@Composable
private fun QuotaOptions(app: AppModel, shown: Boolean) {
    val display = app.quotaDisplay
    IosSection(footer = "Pin accounts or model groups to show them on both lists. With no pins, each provider shows the account with the most quota left.") {
        IosRow(contentPadding = SettingsGrid.controlRowPadding, modifier = Modifier.testTag("quota.show")) {
            T("Show Quota Left", IosFont.body, Theme.Text.primary, Modifier.weight(1f))
            IosToggle(shown, { Haptics.selection(); app.setFeature(Feature.Quota, it) })
        }
        for (home in QuotaDisplay.Home.entries) {
            val chats = home == QuotaDisplay.Home.Chats
            IosRow(
                separator = chats, contentPadding = SettingsGrid.controlRowPadding,
                modifier = Modifier.testTag(if (chats) "quota.chats" else "quota.herdr"),
            ) {
                T(if (chats) "Alma chat list" else "Herdr home", IosFont.body,
                    if (shown) Theme.Text.primary else Theme.Text.secondary, Modifier.weight(1f))
                IosToggle(if (chats) display.chats else display.herdr,
                    { Haptics.selection(); display.show(home, it) }, enabled = shown)
            }
        }
    }
}

/** Settings → Quota Left, and the two home lists' detail sheet. */
@Composable
internal fun QuotaPage(
    app: AppModel,
    /** The computer asked, by its scope; null is the one connected to. */
    computer: String? = null,
    /** Given over either home list, where the page is a sheet by itself. */
    done: (() -> Unit)? = null,
    store: QuotaStore = app.quotaDisplay.model(computer ?: app.pairing?.id),
) {
    val shown = app.settings.shows(Feature.Quota)
    QuotaWatch(store, if (shown) app.api(computer) else null)
    val times = rememberFigureTimes()
    SettingsListScaffold(
        "Quota Left",
        trailing = { if (done != null) NavTextButton("Done", weight = FontWeight.SemiBold) { done() } },
        back = done == null,
        onRefresh = { if (shown) store.load(app.api(computer), refresh = true) },
    ) {
        if (done == null) item("display") { QuotaOptions(app, shown) }
        if (!shown) return@SettingsListScaffold
        val list = store.accounts
        if (figureNotes(store.state, waiting = list.isEmpty() && store.pending) { app.scope.launch { store.load(app.api(computer)) } }) return@SettingsListScaffold
        if (list.isEmpty()) item("none") { FigureNote("No subscriptions signed in on your computer") }
        else itemsIndexed(list, key = { _, a -> a.id }) { _, a ->
            IosSection(modifier = Modifier.testTag("quota.${a.id}")) { QuotaAccountRow(a, times, store) }
        }
    }
}

/** The page by itself, over the agents list. */
@Composable
internal fun QuotaSheet(app: AppModel, computer: String?, onDismiss: () -> Unit) {
    val sheet = rememberSheetState()
    val scope = rememberCoroutineScope()
    IosSheet(onDismiss = onDismiss, state = sheet, background = Theme.Surface.grouped, grabber = false) {
        CompositionLocalProvider(LocalSectionFill provides Sys.tertiarySystemBackground) {
            Box(Modifier.fillMaxSize()) {
                QuotaPage(app, computer, done = { scope.launch { sheet.hide() }.invokeOnCompletion { onDismiss() } })
            }
        }
    }
}

/**
 * The rows that stand in for the figures while there are none: being read,
 * an Alma too old, or why they couldn't be read. False once they are here.
 */
internal fun LazyListScope.figureNotes(state: FigureState, waiting: Boolean = false, retry: () -> Unit): Boolean {
    when {
        state == FigureState.Loading || (state == FigureState.Ready && waiting) -> item("wait") {
            IosSection {
                IosRow(separator = false) {
                    Spinner(SpinnerSize.small)
                    Spacer(Modifier.width(SettingsGrid.inlineGapX))
                    T("Loading…", IosFont.body, Theme.Text.secondary, maxLines = 1)
                }
            }
        }
        state == FigureState.Old -> item("old") { FigureNote("Update Alma on your computer to do this from here.") }
        state is FigureState.Failed -> item("failed") {
            IosSection {
                IosRow { T(state.why, IosFont.body, Theme.Text.secondary) }
                IosRow(onClick = retry, separator = false) { T("Try Again", IosFont.body, Theme.accent, maxLines = 1) }
            }
        }
        else -> return false
    }
    return true
}

@Composable
internal fun FigureNote(text: String) {
    IosSection { IosRow(separator = false) { T(text, IosFont.body, Theme.Text.secondary) } }
}

/** How the pages write an hour and a day. */
internal class FigureTimes(val clock: DateTimeFormatter, val day: DateTimeFormatter, val month: DateTimeFormatter)

@Composable
internal fun rememberFigureTimes(): FigureTimes {
    val context = LocalContext.current
    val locale = uiLocale()
    return remember(context, locale) {
        fun of(skeleton: String) = DateTimeFormatter.ofPattern(DateFormat.getBestDateTimePattern(locale, skeleton), locale)
        FigureTimes(of(if (DateFormat.is24HourFormat(context)) "Hm" else "hma"), of("MMMd"), of("yMMM"))
    }
}

/** Every digit as wide as the next, for figures one over the other. */
internal val tabular = "tnum"

/** A login: who it is, then a line for each of its windows. */
@Composable
private fun QuotaAccountRow(account: QuotaAccount, times: FigureTimes, store: QuotaStore) {
    val figures = IosFont.subheadline.copy(fontFeatureSettings = tabular)
    Column(
        Modifier.fillMaxWidth().padding(horizontal = SettingsGrid.cardPadX, vertical = 17.dp),
        verticalArrangement = Arrangement.spacedBy(14.dp),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Box(Modifier.width(SettingsGrid.iconWidth), contentAlignment = Alignment.Center) {
                if (AgentKind.of(account.vendor) != null) AgentGlyph(account.vendor, Theme.Text.primary, 20.dp)
                else Sym("sparkle", 17.dp, Theme.Text.primary)
            }
            Spacer(Modifier.width(SettingsGrid.rowGapX))
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(SettingsGrid.subtitleGapY)) {
                T(account.name, IosFont.body, Theme.Text.primary, maxLines = 1)
                val who = listOf(account.login, account.plan).filter { it.isNotEmpty() }.joinToString(" · ")
                if (who.isNotEmpty()) T(who, IosFont.footnote, Theme.Text.secondary, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
            }
            if (account.balance.isNotEmpty()) {
                Spacer(Modifier.width(SettingsGrid.trailingMinX))
                T(account.balance, figures, Theme.Text.primary, maxLines = 1)
            }
            if (account.glanceFigure != null) {
                val pinned = account.id in store.pins
                Box(
                    Modifier.size(44.dp).testTag("quota.pin.${account.id}").clickable(role = Role.Button) {
                        Haptics.selection()
                        store.togglePin(account.id)
                    },
                    contentAlignment = Alignment.Center,
                ) {
                    val action = L10n.tr(if (pinned) "Unpin" else "Pin")
                    Sym(if (pinned) "pin.fill" else "pin", 17.dp, if (pinned) Theme.accent else Theme.Text.secondary,
                        contentDescription = "$action ${account.login.ifEmpty { account.name }}")
                }
            }
        }
        account.windows.forEachIndexed { i, w ->
            val startsGroup = w.group.isNotEmpty() && (i == 0 || account.windows[i - 1].group != w.group)
            val pinnable = startsGroup && account.canPinPool(w.group, store.pins)
            Column(verticalArrangement = Arrangement.spacedBy(if (pinnable) 4.dp else 10.dp)) {
                if (startsGroup) {
                    if (pinnable) {
                        val pinKey = account.pinKey(w.group)
                        val pinned = pinKey in store.pins
                        val target = "${account.login.ifEmpty { account.name }} · ${w.group}"
                        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                            T(w.group, IosFont.footnote, Theme.Text.secondary, Modifier.weight(1f), maxLines = 1)
                            Spacer(Modifier.width(8.dp))
                            Box(
                                Modifier.size(width = 44.dp, height = 32.dp).testTag("quota.pin.$pinKey").clickable(role = Role.Button) {
                                    Haptics.selection()
                                    store.togglePin(pinKey)
                                },
                                contentAlignment = Alignment.Center,
                            ) {
                                val action = L10n.tr(if (pinned) "Unpin" else "Pin")
                                Sym(
                                    if (pinned) "pin.fill" else "pin", 13.dp,
                                    if (pinned) Theme.accent else Theme.Text.secondary,
                                    contentDescription = "$action $target",
                                )
                            }
                        }
                    } else {
                        T(w.group, IosFont.footnote, Theme.Text.secondary, maxLines = 1)
                    }
                }
                QuotaWindowLine(w, times)
            }
        }
        account.asOf?.let {
            T("as of " + times.clock.format(it.atZone(ZoneId.systemDefault())), IosFont.footnote, Theme.Text.secondary, maxLines = 1)
        }
    }
}

@Composable
private fun QuotaWindowLine(window: QuotaAccount.Window, times: FigureTimes) {
    val left = window.left
    val low = left != null && QuotaAccount.isLow(left)
    Column(Modifier.fillMaxWidth().semantics(mergeDescendants = true) {}, verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Row(Modifier.weight(1f), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                T(window.title, IosFont.subheadline, Theme.Text.primary, Modifier.weight(1f, fill = false), maxLines = 1)
                window.reset(Instant.now(), times.clock, times.day)?.let { T(it, IosFont.footnote, Theme.Text.secondary, maxLines = 1) }
            }
            Spacer(Modifier.width(8.dp))
            if (low) {
                Sym(
                    "exclamationmark.circle", IosFont.footnote, Theme.Status.failed,
                    contentDescription = L10n.tr(if ((left ?: 0.0).roundToInt() <= 0) "Used up" else "Running low"),
                )
                Spacer(Modifier.width(8.dp))
            }
            T(
                window.figure, IosFont.subheadline.copy(fontFeatureSettings = tabular),
                if (low) Theme.Status.failed else Theme.Text.primary, maxLines = 1,
            )
        }
        if (left != null) {
            Box(Modifier.fillMaxWidth().height(4.dp).clip(CircleShape).background(Theme.P.line2.value)) {
                if (left > 0) Box(
                    Modifier.fillMaxHeight().widthIn(min = 4.dp).fillMaxWidth((left / 100).toFloat())
                        .clip(CircleShape).background(if (low) Theme.Status.failed else Theme.Text.primary),
                )
            }
        }
    }
}
