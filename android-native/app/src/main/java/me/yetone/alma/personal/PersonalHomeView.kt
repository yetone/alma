// Home: one long-lived conversation with Alma, opened first. Over it
// float, with no bar under them: Alma herself at the top (her face and
// name, the way a chat shows who you are talking to) with the Chat |
// Today | Routines switch hanging under her, search on the left (every other chat
// and project) and "About you" (what Alma remembers) on the right.
// Port of Personal/PersonalHomeView.swift.

package me.yetone.alma.personal

import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.togetherWith
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.foundation.background
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.layout
import androidx.compose.ui.layout.onPlaced
import androidx.compose.ui.layout.positionInParent
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.DpOffset
import androidx.compose.ui.unit.dp
import dev.chrisbanes.haze.HazeProgressive
import dev.chrisbanes.haze.HazeStyle
import dev.chrisbanes.haze.hazeEffect
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import me.yetone.alma.inbox.InboxDot
import me.yetone.alma.inbox.InboxL
import me.yetone.alma.agents.UndoToast
import me.yetone.alma.app.AppModel
import me.yetone.alma.app.LocalApp
import me.yetone.alma.app.topChromeHeader
import me.yetone.alma.chat.ChatView
import me.yetone.alma.chat.ThreadModel
import me.yetone.alma.design.*
import me.yetone.alma.support.Defaults
import me.yetone.alma.support.DevFlags
import me.yetone.alma.support.Haptics
import kotlin.math.roundToInt

object PersonalRoute {
    /** The full chat list, pushed from the search circle. */
    const val THREADS = "alma-route:threads"
    const val MEMORY = "alma-route:memory"
    /**
     * The conversation as a page beside the list (a tablet, a foldable open
     * like a book), where the list rather than the conversation is home.
     */
    const val HOME = "alma-route:home"
    fun isPersonalPage(id: String) = id == THREADS || id == MEMORY || id == HOME
}

enum class PersonalTab {
    Chat, Today, Routines;

    /** "Today" is also the span "今天" under it; the tab is "今日". */
    val title: String
        get() = when (this) {
            Chat -> "Chat"
            Today -> if (me.yetone.alma.support.L10n.chinese) me.yetone.alma.support.L10n.tr("Today (tab)") else "Today"
            Routines -> "Routines"
        }
}

/** Which thread is "the" conversation, per paired computer. */
object PersonalThread {
    private fun key(pairingId: String?) = "personal.thread.${pairingId ?: "none"}"
    /** Bumped on [store]: the chat list reads the id where it draws, and a
     *  list drawn before the change took the old one for hers, so a tap on it
     *  opened the new one (GitHub: alma-releases#1160). */
    private var changes by me.yetone.alma.support.sharedIntStateOf(0)

    fun stored(pairingId: String?): String? = changes.let { Defaults.string(key(pairingId)) }
    fun store(id: String, pairingId: String?) {
        if (Defaults.string(key(pairingId)) == id) return
        Defaults.set(key(pairingId), id)
        changes++
    }

    /**
     * The conversation was on the list and is not any more (deleted on the
     * computer?): only then is it worth asking about. One the list never
     * shows (a WeChat or Telegram chat, which the computer leaves off it)
     * was asked about on every move of the list, and the list moves with
     * every reply in any chat.
     */
    fun leftList(id: String, old: List<String>, new: List<String>): Boolean =
        !id.startsWith("draft-") && id in old && id !in new

    /**
     * Debug screenshot runs talk to the reader's real computer: they never
     * create the conversation or register it as the main one there.
     * `ALMA_DEV_PERSONAL_THREAD=<id>` opens an existing thread as home.
     */
    val readOnly: Boolean get() = DevFlags.isDevLaunch
    val devThread: String? get() = DevFlags.env("ALMA_DEV_PERSONAL_THREAD")?.takeIf { it.isNotEmpty() }

    /**
     * The first time, home opens a draft: the computer gets the
     * conversation with the first message sent in it, not when the app
     * opens (an opened-and-closed app left an empty untitled chat in the
     * computer's sidebar). One draft id per computer, kept for the run,
     * so a rebuilt home (pairing, window size) finds the same draft.
     */
    private val drafts = HashMap<String, String>()

    fun draftId(pairingId: String?): String =
        drafts.getOrPut(key(pairingId)) { "draft-${java.util.UUID.randomUUID().toString().uppercase()}" }

    /** Drafts the computer has made, to their real ids. */
    private val made = HashMap<String, String>()

    /** [id]'s model; a draft's stores its real id once it is made, and a
     *  page that still holds the draft's id after that (its model let go
     *  with a tab switch) gets the real conversation, not a new draft. */
    fun model(app: AppModel, id: String): ThreadModel {
        if (!id.startsWith("draft-")) return app.threadModel(id)
        made[id]?.let { return app.openThreadModel(id) ?: app.threadModel(it) }
        return app.lazyDraftModel(id, "Alma") { m ->
            m.onCreated = { t -> made[id] = t.id; store(t.id, m.pairingId) }
        }
    }
}

/**
 * Her face over the conversation: a contact photo's size, not a portrait,
 * so the header (and the fade under it) leaves the rows room.
 */
val PersonalBadgeSize = 72.dp

/**
 * Header: 2 top + the 72dp face + the 34dp Chat | Today | Routines switch
 * right under it. The switch used to tuck 4dp up over her disc, but here
 * its glass cannot blur the face behind it (iOS's material does), so it
 * cut the bottom of the circle off flat; she is shown whole now.
 */
val PersonalHeaderHeight = 108.dp

/** Companion persona off: no face, the switch alone on the side buttons'
 *  line (2 top + the 44dp buttons + 4). */
val PersonalHeaderHeightPlain = 50.dp

/**
 * [onSearch] is null beside the list (a tablet, a book-open foldable): the
 * list is already on show. The page keeps its own Chat | Routines there too.
 */
@Composable
fun PersonalHomeView(
    app: AppModel,
    onSearch: (() -> Unit)?,
    onMemory: () -> Unit,
    /** Beside a page, the way back to a list the reader put away (it has no
     *  navigation bar of its own: the header carries it). */
    columnButton: Boolean = false,
    /** The inbox, where the list with its tab isn't on show. */
    onInbox: (() -> Unit)? = null,
) {
    var tab by androidx.compose.runtime.saveable.rememberSaveable { mutableStateOf(PersonalTab.Chat) }
    val setTab: (PersonalTab) -> Unit = { t -> tab = t }
    var threadId by androidx.compose.runtime.saveable.rememberSaveable {
        mutableStateOf(PersonalThread.devThread ?: PersonalThread.stored(app.pairing?.id))
    }
    var failed by remember { mutableStateOf<String?>(null) }
    val scope = rememberCoroutineScope()
    val runs = remember { PersonalRunsModel() }
    // Kept above the tabs, so coming back to Today shows the last answer at once.
    val today = remember { TodayModel() }
    var showRuns by androidx.compose.runtime.saveable.rememberSaveable { mutableStateOf(false) }
    var showBots by androidx.compose.runtime.saveable.rememberSaveable { mutableStateOf(false) }
    // A state change from the computer (a run started, waits or ended) or
    // coming back online reloads the list behind the header's entry.
    PersonalRunsLoader(app, runs)

    /**
     * Open the stored conversation straight away; once the thread list is
     * in, make sure it still exists, and create it the first time.
     */
    suspend fun resolve() {
        val pairing = app.pairing?.id
        PersonalThread.devThread?.let { threadId = it; failed = null; return }
        val stored = PersonalThread.stored(pairing)
        if (threadId == null && stored != null) threadId = stored
        if (!app.threadsLoaded) return
        if (stored != null && app.threads.any { it.id == stored }) {
            threadId = stored
            return
        }
        val api = app.api
        if (!app.status.isOnline || api == null) return
        if (stored != null) {
            // Only the computer saying "no such thread" means it is gone;
            // any other failure keeps the conversation we have.
            when (api.probeThread(stored)) {
                true -> { threadId = stored; return }
                null -> return
                false -> {}
            }
            if (PersonalThread.stored(pairing) != stored) return resolve()
            threadId = null
        }
        // The computer may already have a main conversation: use it rather
        // than starting a second one.
        val main = runCatching { api.personalOverview()?.threadId }.getOrNull()
        if (main != null && main != stored && api.threadExists(main)) {
            PersonalThread.store(main, pairing)
            failed = null
            threadId = main
            return
        }
        if (PersonalThread.readOnly) {
            failed = "A debug launch doesn't create the conversation. Pass ALMA_DEV_PERSONAL_THREAD to open one."
            return
        }
        failed = null
        threadId = PersonalThread.draftId(pairing)
    }

    /**
     * The computer's personal agent reports background results into one
     * main conversation; it should be this one. If the computer already has
     * a main conversation that still exists (set from another phone or the
     * computer itself), home follows it, so every device reads the same
     * place. A computer without the personal agent (404) is left alone.
     */
    suspend fun syncMain(id: String?) {
        if (id == null || id.startsWith("draft-") || !app.status.isOnline) return
        val api = app.api ?: return
        val overview = runCatching { api.personalOverview() }.getOrNull() ?: return
        val pairing = app.pairing?.id
        val main = overview.threadId
        if (main != null && main != id && PersonalThread.devThread == null) {
            var exists = app.threads.any { it.id == main }
            if (!exists) exists = api.threadExists(main)
            if (exists) {
                PersonalThread.store(main, pairing)
                threadId = main
                return
            }
        }
        if (PersonalThread.readOnly) return
        if (overview.threadId != id) runCatching { api.setPersonalMain(id) }
    }

    LaunchedEffect(app.threadsLoaded, app.status.isOnline, app.pairing?.id) { resolve() }
    // New Chat from her menu (here or on the list's card): home follows.
    LaunchedEffect(AlmaMain.switches) {
        if (AlmaMain.switches == 0 || PersonalThread.devThread != null) return@LaunchedEffect
        PersonalThread.stored(app.pairing?.id)?.let { threadId = it; failed = null }
    }
    // A draft's model takes its real id with the first send: that id is
    // the one to register as the main conversation.
    val liveId = threadId?.let { id -> if (id.startsWith("draft-")) PersonalThread.model(app, id).threadId else id }
    LaunchedEffect(liveId, app.status.isOnline) { syncMain(liveId) }
    // Missing from a list is not proof it was deleted: a refresh that
    // started before it was created comes back without it. resolve() asks
    // the computer about this one thread first.
    // Watched here, not read by the page: the list changes many times a
    // second with agents at work, and each change built the whole page again
    // (postmortem/414).
    LaunchedEffect(app) {
        var last = app.threads
        snapshotFlow { app.threads }.collect { now ->
            val before = last
            last = now
            val id = threadId ?: return@collect
            if (before !== now && app.threadsLoaded && PersonalThread.leftList(id, before.map { it.id }, now.map { it.id })) resolve()
        }
    }
    // A launcher shortcut or widget wants Alma's conversation: off Routines
    // and the runs sheet, onto the chat.
    LaunchedEffect(app.composerIntent) {
        val intent = app.composerIntent ?: return@LaunchedEffect
        if (intent.expired || !intent.action.targetsPersonal) return@LaunchedEffect
        showRuns = false
        if (tab != PersonalTab.Chat) setTab(PersonalTab.Chat)
    }
    LaunchedEffect(Unit) {
        when (DevFlags.env("ALMA_DEV_SCREEN")) {
            "routines", "routine", "rules" -> setTab(PersonalTab.Routines)
            "today" -> setTab(PersonalTab.Today)
            "memory" -> onMemory()
            "runs" -> showRuns = true
            "chats" -> onSearch?.invoke()
        }
    }

    // The header is laid over whichever page shows, once: Alma is a WebView,
    // and one built per page meant two loading at once (and a blank face on
    // some GPUs). The chat gets an empty slot of the same height, so its
    // first row starts below the header. The controls float over the rows
    // like a messenger's: no bar, no band, no grey tint under them; rows
    // blur out progressively toward the screen's top edge (iOS's soft
    // scroll edge, as Muse does), while Alma and the switch stay sharp.
    val headerHeight = if (app.settings.companion) PersonalHeaderHeight else PersonalHeaderHeightPlain

    /**
     * A Today row's tap: the message it was reported in, in the
     * conversation (paging back until it is there, then scrolled to and lit
     * up); else the herdr chat or the run's own conversation, over the page.
     */
    fun openToday(r: TodayRow) {
        val msg = r.messageId
        val thread = r.threadId
        val home = liveId
        when {
            msg != null && thread != null && (thread == home || thread == threadId) -> {
                setTab(PersonalTab.Chat)
                scope.launch { revealMessage(PersonalThread.model(app, threadId ?: return@launch), msg) }
            }
            msg != null && thread != null -> {
                app.open(thread, push = true)
                scope.launch { revealMessage(app.threadModel(thread), msg) }
            }
            r.herdrPaneId != null -> app.open(me.yetone.alma.agents.AgentRoute.pane(r.herdrPaneId), push = true)
            r.runThreadId != null -> app.open(r.runThreadId, push = true)
        }
    }
    val slot: @Composable () -> Unit = { Spacer(Modifier.fillMaxWidth().height(headerHeight)) }
    val statusTop = WindowInsets.statusBars.asPaddingValues().calculateTopPadding()
    val focusManager = LocalFocusManager.current
    LaunchedEffect(tab) {
        if (tab != PersonalTab.Chat) focusManager.clearFocus()
    }

    // The Chat tab is a conversation: the white chat canvas under the header too.
    CompositionLocalProvider(LocalApp provides app, me.yetone.alma.design.LocalChatCanvas provides (tab == PersonalTab.Chat)) {
        Box(Modifier.fillMaxSize().background(Theme.Personal.page)) {
            // Keep ChatView mounted across Today/Routines switches so returning
            // to Chat is instant and preserves scroll/composer state.
            val chatVisible = tab == PersonalTab.Chat
            val outerLayerActive = LocalLayerActive.current
            val currentThreadId = threadId
            if (currentThreadId != null) {
                key(currentThreadId) {
                    Box(
                        Modifier.fillMaxSize()
                            .graphicsLayer { alpha = if (chatVisible) 1f else 0f }
                            .pointerInput(chatVisible) {
                                if (!chatVisible) {
                                    awaitPointerEventScope {
                                        while (true) {
                                            awaitPointerEvent(androidx.compose.ui.input.pointer.PointerEventPass.Initial)
                                                .changes.forEach { it.consume() }
                                        }
                                    }
                                }
                            },
                    ) {
                        CompositionLocalProvider(
                            LocalPersonalChat provides true,
                            LocalLayerActive provides (outerLayerActive && chatVisible),
                        ) {
                            ChatView(app, PersonalThread.model(app, currentThreadId), header = slot, headerHeight = headerHeight)
                        }
                    }
                }
            } else if (chatVisible) {
                Starting(failed) { scope.launch { resolve() } }
            }
            AnimatedContent(
                tab.takeIf { it != PersonalTab.Chat },
                transitionSpec = { fadeIn(Motion.snappy()) togetherWith fadeOut(Motion.snappy()) },
                label = "personal-tab",
            ) { overlay ->
                when (overlay) {
                    PersonalTab.Today -> Box(Modifier.fillMaxSize().background(Theme.Personal.page)) {
                        TodayView(app, today, top = statusTop + headerHeight, open = ::openToday)
                    }
                    PersonalTab.Routines -> Box(Modifier.fillMaxSize().background(Theme.Personal.page)) {
                        RoutinesView(top = statusTop + headerHeight) { setTab(PersonalTab.Chat) }
                    }
                    else -> Unit
                }
            }
            SoftTopEdge(statusTop + headerHeight)
            // Registered while on top, so the reconnecting note sits under it.
            val nav = LocalNav.current
            val onTop = nav == null || nav.ids.isEmpty() || nav.ids.lastOrNull() == PersonalRoute.HOME
            Box(Modifier.fillMaxWidth().statusBarsPadding().topChromeHeader(onTop)) {
                PersonalHeader(app, tab, threadId, onSearch, onMemory, runs = runs, onRuns = { showRuns = true }, onBots = { showBots = true }, setTab = setTab, columnButton = columnButton, onInbox = onInbox)
            }
            AlmaMain.movedFrom?.let { from ->
                LaunchedEffect(from) {
                    kotlinx.coroutines.delay(6_000)
                    if (AlmaMain.movedFrom == from) AlmaMain.movedFrom = null
                }
                if (chatVisible) UndoToast(
                    "New topic, new chat",
                    Modifier.align(Alignment.TopCenter).padding(top = statusTop + headerHeight + 8.dp).padding(horizontal = 16.dp),
                    label = "Earlier chat",
                ) {
                    AlmaMain.movedFrom = null
                    app.open(from, push = true)
                }
            }
            if (showRuns) PersonalRunsSheet(app, runs) { showRuns = false }
            if (showBots) BotsDirectorySheet(app) { showBots = false }
        }
    }
}

/**
 * The page's top edge: the rows under it blur, fully at the screen edge and
 * fading out toward [height], with no tint. Without a glass source or
 * RenderEffect (before Android 12) the edge is left plain rather than drawn
 * as a band.
 */
@Composable
private fun SoftTopEdge(height: androidx.compose.ui.unit.Dp) {
    val state = LocalHaze.current ?: return
    if (android.os.Build.VERSION.SDK_INT < android.os.Build.VERSION_CODES.S) return
    val page = Theme.Personal.page
    val style = remember(page) {
        HazeStyle(
            // A list records only its glyphs; the blur sits on the page.
            backgroundColor = page,
            blurRadius = 10.dp,
            noiseFactor = 0f,
            tints = emptyList(),
        )
    }
    val prog = remember { HazeProgressive.verticalGradient(startIntensity = 1f, endIntensity = 0f) }
    Box(
        Modifier.fillMaxWidth().height(height).hazeEffect(state, style) {
            progressive = prog
        },
    )
}

@Composable
private fun Starting(failed: String?, retry: () -> Unit) {
    Column(
        Modifier.fillMaxSize().padding(32.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp, Alignment.CenterVertically),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        if (failed != null) {
            T("Couldn't start the conversation", IosFont.headline, Theme.Personal.ink)
            T(failed, IosFont.subheadline, Theme.Personal.muted, align = TextAlign.Center)
            Spacer(Modifier.height(6.dp))
            PrimaryCapsule("Try Again", 44.dp, Modifier.padding(horizontal = 0.dp).widthIn(min = 120.dp), onClick = retry)
        } else {
            Spinner(20.dp, Theme.Personal.muted)
        }
    }
}

@Composable
internal fun PersonalHeader(
    app: AppModel,
    tab: PersonalTab,
    threadId: String?,
    onSearch: (() -> Unit)?,
    onMemory: () -> Unit,
    runs: PersonalRunsModel,
    onRuns: () -> Unit,
    onBots: () -> Unit = {},
    setTab: (PersonalTab) -> Unit,
    columnButton: Boolean,
    onInbox: (() -> Unit)? = null,
) {
    val scope = rememberCoroutineScope()
    val companion = app.settings.companion
    var lastPat by remember { mutableLongStateOf(0L) }
    /**
     * A double tap on her face: she checks in now, the same turn as her
     * "Check in" routine (Discord: Alex, "在主页双击 alma 的头像可以触发一次
     * check in"). One at a time: taps while one is starting only get the face.
     */
    fun pat() {
        // The line in the conversation comes at once, whatever she then does.
        val now = System.currentTimeMillis()
        threadId?.let { id ->
            PersonalPats.add(id, java.time.Instant.ofEpochMilli(now))
            app.api?.let { api -> scope.launch { try { api.pat(id, now) } catch (e: kotlinx.coroutines.CancellationException) { throw e } catch (_: Throwable) {} } }
        }
        if (now - lastPat < 15_000) return
        val api = app.api ?: return
        if (!app.status.isOnline || threadId?.let { PersonalThread.model(app, it).isGenerating } == true) return
        lastPat = now
        scope.launch {
            // Check-ins switched off: no routine to run, a pat is just a pat.
            val job = try { api.routines().firstOrNull { it.checkIn } } catch (e: kotlinx.coroutines.CancellationException) { throw e } catch (_: Throwable) { null }
                ?: return@launch
            try {
                api.runRoutineNow(job.id)
            } catch (e: kotlinx.coroutines.CancellationException) {
                throw e
            } catch (_: Throwable) {
                lastPat = 0L
                Haptics.notify(Haptics.Notify.Warning)
            }
        }
    }
    Box(
        Modifier.fillMaxWidth().height(if (companion) PersonalHeaderHeight else PersonalHeaderHeightPlain)
            .padding(horizontal = Theme.Spacing.gutter).padding(top = 2.dp),
    ) {
        // Level with her face.
        Row(Modifier.fillMaxWidth().padding(top = if (companion) (PersonalBadgeSize - 44.dp) / 2 else 0.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            if (columnButton) {
                val split = me.yetone.alma.design.LocalSplitSidebar.current
                if (split != null && split.hidden) {
                    GlassCircleButton("sidebar.left", "Show Sidebar", action = { Haptics.selection(); split.toggle() })
                    Spacer(Modifier.width(2.dp))
                }
            }
            if (onSearch != null) SearchButton(app, onSearch)
            if (onInbox != null) InboxButton(app, onInbox)
            Spacer(Modifier.weight(1f))
            if (companion) PersonalRunsButton(app, runs, onRuns)
            PersonalMoreButton(
                app = app,
                runs = runs,
                includeRuns = !companion,
                showWorkspace = tab == PersonalTab.Chat && threadId != null,
                onRuns = onRuns,
                onWorkspace = { threadId?.let { PersonalThread.model(app, it).workspace.sheetRequested = true } },
                onBots = onBots,
                onMemory = onMemory,
            )
        }
        // She is the top of the page and the switch sits right under her
        // disc, touching it but never over it, so the header is her face
        // plus the switch and nothing else.
        Column(
            Modifier.align(Alignment.TopCenter),
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            // Companion persona off on the computer: no face and no pat, the
            // switch alone on the side buttons' line (Discord: flydreamu2).
            if (companion) {
                val model = threadId?.let { PersonalThread.model(app, it) }
                var menu by remember { mutableStateOf(false) }
                Box {
                    MascotBadge(model, size = PersonalBadgeSize, onPat = { pat() }, onLongPress = { menu = true })
                    // Her conversation's menu, as desktop's card has (X: @iamforu_).
                    AlmaThreadMenu(
                        app, menu, { menu = false }, threadId,
                        onNewChat = { setTab(PersonalTab.Chat) },
                        offset = DpOffset(0.dp, PersonalBadgeSize + 6.dp),
                        alignment = Alignment.TopCenter,
                    )
                    // Bottom left on her disc's top right rim, clear of her hair.
                    PersonalMurmurBubble(
                        active = model?.isGenerating ?: false,
                        modifier = Modifier.align(Alignment.TopStart).offset(x = PersonalBadgeSize * 0.8f, y = PersonalBadgeSize * 0.2f),
                    )
                }
            } else {
                Spacer(Modifier.height(5.dp))
            }
            PersonalTabSwitch(tab, setTab)
        }
    }
}

/**
 * Search reads herdr's live state (a badge when a chat needs you) here, in
 * a composable of its own: the computer sends a new snapshot every couple
 * of seconds while an agent works, and read in the header each one would
 * rebuild the whole header, Alma's face included.
 */
@Composable
private fun SearchButton(app: AppModel, onSearch: () -> Unit) {
    // Every conversation, as on iOS — not just a search box.
    GlassCircleButton("bubble.left.and.bubble.right", "Chats and search", badge = app.anyAgentBlocked, action = onSearch)
}

/** What waits for the user, everywhere. Its mark is read here for the same
 *  reason as the one above. */
@Composable
private fun InboxButton(app: AppModel, onInbox: () -> Unit) {
    Box {
        GlassCircleButton("tray", InboxL.title, action = onInbox)
        InboxDot(app, Modifier.align(Alignment.TopEnd).offset(x = (-6).dp, y = 6.dp))
    }
}

/**
 * Brings [messageId] into [model]'s list (an earlier page at a time, up to
 * fifteen) once the conversation has loaded, then asks the chat to scroll
 * to it and light it up.
 */
internal suspend fun revealMessage(model: ThreadModel, messageId: String) {
    snapshotFlow { model.loaded }.first { it }
    var pages = 0
    while (!model.isListed(messageId) && model.earlierCount > 0 && pages < 15) {
        if (model.loadEarlier() == 0 && !model.isListed(messageId)) {
            // Busy with another page: give it a moment rather than give up.
            kotlinx.coroutines.delay(150)
        }
        pages++
    }
    if (!model.isListed(messageId)) return
    // The chat is laid out again after the tab's fade; jump once it is there.
    kotlinx.coroutines.delay(250)
    model.jump(messageId)
}

/** Chat | Today | Routines: one frosted capsule, the current page a raised chip. */
@Composable
private fun PersonalTabSwitch(tab: PersonalTab, setTab: (PersonalTab) -> Unit) {
    // Where each item sits, so the chip can slide from one to the other.
    val bounds = remember { mutableStateMapOf<PersonalTab, Pair<Float, Float>>() }
    val b = bounds[tab]
    val xState = animateFloatAsState(b?.first ?: 0f, Motion.snappy(), label = "tab-chip-x")
    val wState = animateFloatAsState(b?.second ?: 0f, Motion.snappy(), label = "tab-chip-w")
    Box(Modifier.personalGlass(CircleShape).padding(2.dp)) {
        if (b != null) {
            Box(
                Modifier
                    .layout { measurable, constraints ->
                        val wPx = wState.value.roundToInt().coerceAtLeast(0)
                        val hPx = 30.dp.roundToPx()
                        val placeable = measurable.measure(constraints.copy(minWidth = wPx, maxWidth = wPx, minHeight = hPx, maxHeight = hPx))
                        layout(wPx, hPx) { placeable.place(0, 0) }
                    }
                    .graphicsLayer { translationX = xState.value }
                    .personalChip(CircleShape),
            )
        }
        Row(horizontalArrangement = Arrangement.spacedBy(2.dp)) {
            for (t in PersonalTab.entries) {
                val title = t.title
                val on = tab == t
                Box(
                    Modifier.height(30.dp)
                        .onPlaced { c -> bounds[t] = c.positionInParent().x to c.size.width.toFloat() }
                        .clip(CircleShape)
                        .pressable(scale = 1f, dim = 1f) {
                            if (tab == t) return@pressable
                            Haptics.selection()
                            setTab(t)
                        }
                        .padding(horizontal = 14.dp)
                        .semantics { selected = on },
                    contentAlignment = Alignment.Center,
                ) {
                    T(title, sysFont(14, if (on) FontWeight.SemiBold else FontWeight.Medium), if (on) Theme.Personal.ink else Theme.Personal.muted, maxLines = 1)
                }
            }
        }
    }
}

/**
 * Groups secondary home-header actions into one glass circle matching iOS so
 * the trailing controls stay uniform and never crowd Alma's avatar or the
 * plain-mode tab switch (Discord: QC). Reads live proposal/run counts here so
 * updates do not recompose the full header.
 */
@Composable
private fun PersonalMoreButton(
    app: AppModel,
    runs: PersonalRunsModel,
    includeRuns: Boolean,
    showWorkspace: Boolean,
    onRuns: () -> Unit,
    onWorkspace: () -> Unit,
    onBots: () -> Unit,
    onMemory: () -> Unit,
) {
    var expanded by remember { mutableStateOf(false) }
    val pending = app.bots.pendingProposals.size
    val activeRuns = if (includeRuns) runs.tasks(app.agents).filter { it.isActive } else emptyList()
    val badgeColor = when {
        pending > 0 -> Theme.accent
        activeRuns.isNotEmpty() -> if (activeRuns.any { it.status == BackgroundRun.Status.Waiting }) Theme.Status.waiting else Theme.Personal.teal
        else -> null
    }
    Box {
        Box(
            Modifier.size(44.dp)
                .pressable {
                    Haptics.selection()
                    expanded = true
                }
                .semantics { contentDescription = "More" },
        ) {
            Box(Modifier.size(44.dp).personalGlass(CircleShape), contentAlignment = Alignment.Center) {
                Sym("ellipsis", 17.dp, Theme.Personal.ink)
            }
            if (badgeColor != null) {
                Box(
                    Modifier.align(Alignment.TopEnd).offset(x = (-6).dp, y = 6.dp).size(8.dp).clip(CircleShape)
                        .background(badgeColor),
                )
            }
        }
        IosMenu(
            expanded = expanded,
            onDismiss = { expanded = false },
            alignment = Alignment.TopEnd,
            offset = DpOffset(0.dp, 50.dp),
            items = buildList {
                if (includeRuns) {
                    add(MenuItem("Running tasks", symbol = "timer", subtitle = if (activeRuns.isNotEmpty()) "${activeRuns.size}" else null) { onRuns() })
                }
                if (showWorkspace) {
                    add(MenuItem("Workspace", symbol = "folder") { onWorkspace() })
                }
                add(MenuItem("Bots & Rooms", symbol = "person.2", subtitle = if (pending > 0) "$pending" else null) { onBots() })
                add(MenuItem("About you", symbol = "person") { onMemory() })
            },
        )
    }
}
