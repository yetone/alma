// The inbox's list on the phone: what waits for the user's answer, then what
// there is to read, one row a chat, from every paired computer. A tap brings
// up its card (InboxCardPage.kt); a swipe to the left puts a chat off, to the
// right is done with it.
// Port of Inbox/InboxListView.swift.

package me.yetone.alma.inbox

import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.*
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.repeatOnLifecycle
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import me.yetone.alma.agents.LaterChoice
import me.yetone.alma.agents.UndoToast
import me.yetone.alma.app.AppModel
import me.yetone.alma.design.*
import me.yetone.alma.lead.Lead
import me.yetone.alma.lead.LeadL
import me.yetone.alma.lead.LeadAgentMark
import me.yetone.alma.lead.Words
import me.yetone.alma.networking.InboxItem
import me.yetone.alma.personal.BotAvatarCircle
import me.yetone.alma.support.L10n
import me.yetone.alma.support.Haptics
import me.yetone.alma.threads.ChatHome
import me.yetone.alma.threads.LocalChatHomeLook
import java.time.Instant

object InboxRoute {
    /** The list, as the page under the cards where the inbox has no tab. */
    const val HOME = "inbox:home"

    /** The card being dealt with. Which one it is is in InboxModel: the next
     *  takes its place without a page being pushed. */
    const val CARD = "inbox:card"

    fun isInbox(id: String) = id == HOME || id == CARD
}

/** The colour of the inbox's mark: something waits for an answer, or there is
 *  only something to read. Null with neither. */
@Composable
internal fun InboxBadge.color(): Color? = when {
    count > 0 -> Theme.Status.waiting
    dot -> Theme.Personal.blue
    else -> null
}

/** Beside the tab's word: how many wait for an answer, or a dot. Of its own:
 *  the switch isn't laid out again as they come and go. */
@Composable
internal fun InboxTabMark(app: AppModel) {
    val badge = app.inbox.badge
    val color = badge.color() ?: return
    if (badge.count > 0) Words(
        "${badge.count}", IosFont.footnote.copy(fontSize = 12.sp, fontWeight = FontWeight.SemiBold, fontFeatureSettings = "tnum"),
        color, Modifier.padding(start = 4.dp), maxLines = 1,
    ) else Box(Modifier.padding(start = 5.dp).size(6.dp).background(color, CircleShape))
}

/** The inbox's button in a bar, with a dot in its colour while it holds
 *  something. */
@Composable
internal fun InboxGlyph(app: AppModel, tint: Color, size: Dp = toolbarSymbolSize("tray")) {
    Box {
        Sym("tray", size, tint)
        InboxDot(app, Modifier.align(Alignment.TopEnd).offset(3.dp, (-2).dp))
    }
}

@Composable
internal fun InboxDot(app: AppModel, modifier: Modifier = Modifier) {
    val color = app.inbox.badge.color() ?: return
    Box(modifier.size(8.dp).background(color, CircleShape))
}

/** One line of the list. */
internal sealed interface InboxLine {
    val key: String

    data class Head(val part: InboxPart, val count: Int, val open: Boolean, val first: Boolean) : InboxLine {
        override val key get() = "#$part"
    }

    /** Not keyed by its part: a chat answered and then with a reply to read
     *  moves down, it doesn't leave and come back. */
    data class Row(val row: InboxRow, val part: InboxPart) : InboxLine {
        override val key get() = row.chat
    }

    data class Skeleton(val n: Int) : InboxLine {
        override val key get() = "#s$n"
    }

    /** Nothing waits and there is nothing new to read. What was put off or is
     *  old stays in reach under it. */
    data object Empty : InboxLine {
        override val key get() = "#empty"
    }

    companion object {
        fun of(inbox: InboxModel): List<InboxLine> {
            if (!inbox.loaded) return List(5, ::Skeleton)
            val out = mutableListOf<InboxLine>()
            if (inbox.parts[InboxPart.Decide].isEmpty() && inbox.parts[InboxPart.Review].isEmpty()) out += Empty
            for (p in InboxPart.entries) {
                val rows = inbox.parts[p]
                if (rows.isEmpty()) continue
                val open = inbox.isOpen(p)
                // Work that was looked at stays, and isn't counted as new.
                // What was read isn't counted at all: nobody is behind on it.
                out += Head(p, if (p == InboxPart.Review || p == InboxPart.Past) inbox.news(p) else rows.size, open, out.isEmpty())
                if (open) rows.mapTo(out) { Row(it, p) }
            }
            return out
        }
    }
}

/** The list as a page of its own: from the bot's home, and beside the card on
 *  a wide screen. */
@Composable
internal fun InboxListPage(app: AppModel, beside: Boolean = false, open: () -> Unit) {
    val nav = LocalNav.current
    Column(Modifier.fillMaxSize().background(Theme.Surface.background)) {
        NavBar(
            title = { NavTitle(InboxL.title) },
            leading = {
                if (nav?.canPop != false) NavCircleButton("chevron.left", "Back") { nav?.pop() }
                if (beside) SidebarHideButton() else SidebarBackButton()
            },
        )
        InboxList(app, beside, Modifier.weight(1f), open)
    }
}

/** What waits and what there is to read, under whatever head the page has. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun InboxList(app: AppModel, beside: Boolean, modifier: Modifier = Modifier, open: () -> Unit) {
    val inbox = app.inbox
    val scope = rememberCoroutineScope()
    val lines = InboxLine.of(inbox)
    var refreshing by remember { mutableStateOf(false) }
    var putOff by remember { mutableStateOf<InboxRow?>(null) }
    // The daily reminder has done its job once the list is seen. The list is
    // built ahead behind the other tabs, and is still there after a while away.
    val seen = me.yetone.alma.design.rememberOnScreen()
    val lifecycle = androidx.lifecycle.compose.LocalLifecycleOwner.current.lifecycle
    LaunchedEffect(lifecycle) {
        lifecycle.repeatOnLifecycle(androidx.lifecycle.Lifecycle.State.RESUMED) {
            snapshotFlow { seen.value }.collect { if (it) me.yetone.alma.app.PushCenter.removeReminder() }
        }
    }

    Box(modifier.fillMaxSize()) {
        PullToRefreshBox(
            isRefreshing = refreshing,
            onRefresh = {
                refreshing = true
                scope.launch { try { inbox.refresh() } finally { refreshing = false } }
            },
            modifier = Modifier.fillMaxSize(),
        ) {
            LazyColumn(
                Modifier.fillMaxSize().testTag("inboxList"),
                state = rememberLazyListState(),
                contentPadding = PaddingValues(bottom = 72.dp + iosBottomInset),
            ) {
                items(lines, key = { it.key }, contentType = { it::class }) { line ->
                    Box(if (LocalReduceMotion.current) Modifier else Modifier.animateItem()) {
                        when (line) {
                            is InboxLine.Head -> Head(inbox, line)
                            is InboxLine.Row -> InboxRowView(app, line.row, line.part, beside, { putOff = it }, open)
                            is InboxLine.Skeleton -> Skeleton(line.n)
                            InboxLine.Empty -> Nothing(alone = lines.size == 1)
                        }
                    }
                }
            }
        }
        InboxToast(app, Modifier.align(Alignment.BottomCenter).iosBottomSafeArea().padding(bottom = 8.dp))
    }
    putOff?.let { r ->
        IosConfirmationDialog(
            "Later",
            buttons = LaterChoice.all(Instant.now()).map { c -> AlertButton(c.title) { inbox.later(r, c.date) } } +
                AlertButton("Cancel", AlertButton.Role.Cancel),
            onDismiss = { putOff = null },
        )
    }
}

@Composable
private fun Nothing(alone: Boolean) {
    Column(
        Modifier.fillMaxWidth().padding(top = if (alone) 180.dp else 96.dp, bottom = 72.dp).testTag("inboxEmpty"),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Sym("cup.and.saucer", 30.dp, Theme.Text.tertiary)
        Column(
            Modifier.padding(horizontal = 24.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(3.dp),
        ) {
            T(InboxL.empty, IosFont.subheadline.copy(fontWeight = FontWeight.Medium), Theme.Text.primary, align = TextAlign.Center)
            T(InboxL.tea, IosFont.footnote, Theme.Text.secondary, align = TextAlign.Center)
        }
    }
}

@Composable
private fun Head(inbox: InboxModel, line: InboxLine.Head) {
    val folds = line.part != InboxPart.Decide && line.part != InboxPart.Review
    val color = Theme.Text.tertiary
    val style = IosFont.footnote.copy(fontSize = 12.5.sp, fontWeight = FontWeight.Medium)
    Row(
        (if (folds) Modifier.pressableRow { Haptics.selection(); inbox.fold(line.part) } else Modifier)
            .fillMaxWidth()
            .padding(horizontal = ChatHome.margin)
            .padding(top = if (line.first) 12.dp else 16.dp, bottom = 3.dp)
            .heightIn(min = 18.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        T(
            when (line.part) {
                InboxPart.Decide -> InboxL.decide
                InboxPart.Review -> InboxL.review
                InboxPart.Older -> InboxL.older
                InboxPart.Later -> InboxL.later
                InboxPart.Past -> InboxL.past
            },
            style, color, Modifier.semantics { heading() }, maxLines = 1,
        )
        if (line.count > 0) Words("${line.count}", style.copy(fontWeight = FontWeight.Normal, fontFeatureSettings = "tnum"), color, maxLines = 1)
        if (!line.open) Sym("chevron.right", 9.dp, color)
        Spacer(Modifier.weight(1f))
        if (line.part == InboxPart.Review && line.count > 1) {
            T(
                InboxL.readAll, style, color,
                Modifier.pressable { Haptics.selection(); inbox.readAll() }.testTag("inboxReadAll"), maxLines = 1,
            )
        }
    }
}

private val skeletonWidths = listOf(210.dp, 150.dp, 240.dp, 180.dp, 200.dp)

/** The list before a computer has answered. */
@Composable
private fun Skeleton(i: Int) {
    val fill = LocalChatHomeLook.current?.disc ?: Theme.Personal.mascotDisc
    Column(
        Modifier.fillMaxWidth().padding(horizontal = ChatHome.margin, vertical = 13.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        Box(Modifier.width(skeletonWidths[i % skeletonWidths.size]).height(11.dp).background(fill, RoundedCornerShape(5.dp)))
        Box(Modifier.width(skeletonWidths[(i + 2) % skeletonWidths.size]).height(9.dp).background(fill, RoundedCornerShape(5.dp)))
    }
}

/** A row that was read: back to those that wait. */
internal fun backMenu(inbox: InboxModel, row: InboxRow) =
    MenuItem(InboxL.putBack, "arrow.uturn.backward") { Haptics.selection(); inbox.putBack(row) }

/** "Later ▸ when", for a row's menu and the card's. */
internal fun laterMenu(inbox: InboxModel, row: InboxRow) = MenuItem(
    "Later", "clock",
    children = LaterChoice.all(Instant.now()).map { c -> MenuItem(c.title) { Haptics.selection(); inbox.later(row, c.date) } },
)

@Composable
private fun InboxRowView(app: AppModel, r: InboxRow, part: InboxPart, beside: Boolean, putOff: (InboxRow) -> Unit, open: () -> Unit) {
    val inbox = app.inbox
    val anchor = rememberContextMenuAnchor()
    var menu by remember { mutableStateOf(false) }
    val uri = LocalUriHandler.current
    val acts = inbox.canAct(r)
    val review = r.item.group == InboxItem.Group.Review
    val away = part == InboxPart.Later
    val past = r.item.group == InboxItem.Group.Read
    Box(Modifier.contextMenuAnchor(anchor).testTag("inboxRow-${r.item.key}")) {
        SwipeRow(
            leading = listOfNotNull(
                if (acts && review) SwipeAction(r.item.doneTitle, "checkmark", Theme.Swipe.neutral) { Haptics.selection(); inbox.done(r) } else null,
            ),
            trailing = listOfNotNull(
                when {
                    !acts || past && !r.item.back -> null
                    past -> SwipeAction(InboxL.putBackShort, "arrow.uturn.backward", Theme.Swipe.neutral) { Haptics.selection(); inbox.putBack(r) }
                    away -> SwipeAction("Back to List", "arrow.uturn.backward", Theme.Swipe.neutral) { Haptics.selection(); inbox.wake(r) }
                    // It stays until a time is picked.
                    else -> SwipeAction("Later", "clock", Theme.Swipe.neutral, stays = true) { Haptics.selection(); putOff(r) }
                },
            ),
        ) {
            InboxRowContent(
                app, r, !acts,
                Modifier
                    .pressableRow(onLongClick = { Haptics.impact(Haptics.Impact.Medium); menu = true }) {
                        Haptics.selection()
                        inbox.open(r)
                        open()
                    }
                    .then(if (beside && inbox.current?.id == r.id) Modifier.picked(Theme.Surface.composer) else Modifier),
            )
        }
        IosContextMenu(
            menu, { menu = false },
            if (menu || anchor.nearing) listOfNotNull(
                MenuItem(r.item.openTitle, "arrow.up.right") { app.openInboxChat(r) },
                r.item.pr?.let { pr -> MenuItem(InboxL.openPR(pr.number), "arrow.triangle.pull") { runCatching { uri.openUri(pr.url) } } },
                if (acts && review) MenuItem(r.item.doneTitle, "checkmark") { inbox.done(r) } else null,
                when {
                    !acts || past && !r.item.back -> null
                    past -> backMenu(inbox, r)
                    away -> MenuItem("Back to List", "arrow.uturn.backward") { inbox.wake(r) }
                    else -> laterMenu(inbox, r)
                },
            ) else emptyList(),
            anchor,
            previewBackground = Theme.Surface.background,
        ) { InboxRowContent(app, r, !acts) }
    }
}

/** Beside the list: the row whose card is on show. */
private fun Modifier.picked(fill: Color) = drawBehind {
    val inset = (ChatHome.margin - 10.dp).toPx()
    drawRoundRect(fill, Offset(inset, 0f), Size(size.width - inset * 2, size.height), CornerRadius(10.dp.toPx()))
}

/** A chat's row: its title and since when it waits, and under them what it
 *  asks or how its reply begins, with whose it is at the end of that line. */
@Composable
private fun InboxRowContent(app: AppModel, r: InboxRow, offline: Boolean, modifier: Modifier = Modifier) {
    // What was read is quieter than what waits, and still easy to read.
    val past = r.item.group == InboxItem.Group.Read
    Column(
        modifier.fillMaxWidth()
            .padding(horizontal = ChatHome.margin, vertical = 9.dp)
            .alpha(if (offline || r.item.later > 0 || r.item.seen) 0.6f else 1f),
        verticalArrangement = Arrangement.spacedBy(3.dp),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(11.dp)) {
            Words(
                r.item.name, IosFont.callout.copy(fontWeight = if (r.item.seen || past) FontWeight.Normal else FontWeight.Medium),
                if (past) Theme.Text.secondary else Theme.Text.primary, Modifier.weight(1f), maxLines = 1,
            )
            Words(
                if (r.item.later > 0) LaterChoice.`when`(Instant.ofEpochMilli(r.item.later)) else Lead.ago(if (past) r.item.readAt else r.item.at, halfMinute()),
                IosFont.footnote.copy(fontSize = 12.5.sp, fontFeatureSettings = "tnum"), Theme.Text.tertiary, maxLines = 1,
            )
        }
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(11.dp)) {
            Words(InboxText.line(app, r, offline), IosFont.footnote.copy(fontSize = 13.5.sp), if (past) Theme.Text.tertiary else Theme.Text.secondary, Modifier.weight(1f), maxLines = 1)
            Box(Modifier.alpha(if (past) 0.6f else 1f)) { InboxMark(app, r, 16.dp) }
        }
    }
}

/** The time, read again every half minute: an age on show grows. */
@Composable
internal fun halfMinute(): Long {
    val now by produceState(System.currentTimeMillis()) {
        while (true) {
            delay(30_000)
            value = System.currentTimeMillis()
        }
    }
    return now
}

/** What a row says of itself. */
internal object InboxText {
    fun line(app: AppModel, r: InboxRow, offline: Boolean): String {
        val name = when {
            offline -> InboxL.offline(app.inboxComputer(r.computer))
            app.inbox.feeds.size > 1 && r.computer != app.pairing?.id -> app.inboxComputer(r.computer)
            else -> null
        }
        return listOfNotNull(name, about(app, r)).joinToString(" · ")
    }

    /** The words it has, or what it wants, or where it is from. */
    fun about(app: AppModel, r: InboxRow): String {
        if (r.item.kind == InboxItem.Kind.Pr) r.item.pr?.let { return InboxL.need(it.need) + " · " + it.line }
        if (r.item.preview.isNotEmpty()) return flat(r.item.preview)
        return when (r.item.kind) {
            InboxItem.Kind.Approval -> InboxL.approval
            InboxItem.Kind.Question, InboxItem.Kind.Screen, InboxItem.Kind.Expired,
            InboxItem.Kind.Legion, InboxItem.Kind.Run -> InboxL.question
            InboxItem.Kind.Failed -> InboxL.failed
            InboxItem.Kind.Card -> InboxL.waitsCard
            InboxItem.Kind.Reply, InboxItem.Kind.Pr -> from(app, r)
        }
    }

    /** `Herdr · Codex · alma`. */
    fun from(app: AppModel, r: InboxRow): String {
        val i = r.item
        val parts = when (i.source) {
            InboxItem.Source.Herdr -> mutableListOf(if (i.open.pane.startsWith("rx:")) "Rex" else "Herdr", LeadL.agent(i.agent))
            InboxItem.Source.Bot -> mutableListOf(app.inboxBot(r)?.name?.takeIf { it != i.name } ?: InboxL.bot)
            InboxItem.Source.Alma -> mutableListOf("Alma").apply { if (i.scheduled) add(L10n.tr("Routine")) }
            InboxItem.Source.Board -> mutableListOf(L10n.tr("Boards"))
        }
        if (i.lead) parts += "Lead"
        if (i.project != i.title) parts += i.project
        return parts.filter { it.isNotEmpty() }.joinToString(" · ")
    }

    fun flat(s: String) = s.split('\n', '\r').filter { it.isNotEmpty() }.joinToString(" ")
}

/** A bot's face, or whose agent it is. */
@Composable
internal fun InboxMark(app: AppModel, r: InboxRow, size: Dp) {
    val bot = if (r.item.source == InboxItem.Source.Bot) app.inboxBot(r) else null
    Box(Modifier.size(size), contentAlignment = Alignment.Center) {
        when {
            bot != null -> BotAvatarCircle(
                bot.avatar, bot.color, size = size, seed = bot.slug,
                modifier = Modifier.semantics { contentDescription = bot.name },
            )
            r.item.scheduled -> Sym("alarm", size * 0.72f, Theme.Text.tertiary, contentDescription = "Routine")
            r.item.source == InboxItem.Source.Board -> Sym("rectangle.split.3x1", size * 0.72f, Theme.Text.tertiary, contentDescription = "Boards")
            else -> LeadAgentMark(if (r.item.source == InboxItem.Source.Herdr) r.item.agent else "alma", Theme.Text.secondary, size * 0.8f)
        }
    }
}

/** What was just done, and the way back. */
@Composable
internal fun InboxToast(app: AppModel, modifier: Modifier = Modifier) {
    val reduce = LocalReduceMotion.current
    AnimatedContent(
        app.inbox.undo, modifier.padding(horizontal = 16.dp),
        transitionSpec = {
            (if (reduce) fadeIn(tween(150, easing = Motion.enter)) else fadeIn(tween(150, easing = Motion.enter)) + slideInVertically(tween(200, easing = Motion.enter)) { it / 4 }) togetherWith
                fadeOut(tween(120, easing = Motion.enter))
        },
        contentAlignment = Alignment.BottomCenter,
        contentKey = { it?.id }, label = "inboxUndo",
    ) { u -> if (u != null) UndoToast(u.text, undo = u.undo) else Spacer(Modifier.size(0.dp)) }
}
