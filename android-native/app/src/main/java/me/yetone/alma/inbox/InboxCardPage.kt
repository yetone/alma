// One chat of the inbox at a time: what the user asked for, what was said,
// and at the foot what it waits for. Once it is dealt with the next one takes
// its place, so a morning's worth goes by like a deck of cards.
// Port of Inbox/InboxCardPage.swift.

package me.yetone.alma.inbox

import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.Crossfade
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.slideOutHorizontally
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicText
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.launch
import me.yetone.alma.app.AppModel
import me.yetone.alma.design.*
import me.yetone.alma.lead.Lead
import me.yetone.alma.lead.LeadAskCard
import me.yetone.alma.lead.LeadPRRow
import me.yetone.alma.lead.Words
import me.yetone.alma.markdown.MarkdownText
import me.yetone.alma.networking.InboxAsk
import me.yetone.alma.networking.InboxItem
import me.yetone.alma.support.Haptics

/** Keeps a stack and the card in it together: the card's page gone, its chat
 *  is let go (a reply that was looked at is read); no chat left, its page goes. */
@Composable
internal fun InboxCardFollows(app: AppModel, path: NavPath) {
    LaunchedEffect(path) {
        var had = InboxRoute.CARD in path.ids
        snapshotFlow { path.ids to (app.inbox.current == null) }.collect { (ids, none) ->
            val has = InboxRoute.CARD in ids
            if (had && !has) app.inbox.close()
            else if (none && ids.lastOrNull() == InboxRoute.CARD) path.set(ids.dropLast(1))
            had = InboxRoute.CARD in path.ids
        }
    }
}

private data class Shown(val row: InboxRow, val ask: InboxAsk?) {
    val id get() = row.id + "|" + (ask?.id ?: "")
}

@Composable
internal fun InboxCardPage(app: AppModel) {
    val inbox = app.inbox
    val nav = LocalNav.current
    val reduce = LocalReduceMotion.current
    val now = inbox.current?.let { Shown(it, inbox.ask) }
    // The last one dealt with, while its page goes away.
    var held by remember { mutableStateOf(now) }
    val shown = now ?: held
    SideEffect { if (now != null) held = now }
    var back by remember { mutableStateOf(false) }
    // The card whose name was scrolled off the page: the bar has it then.
    var unnamed by remember { mutableStateOf<String?>(null) }
    val step = with(LocalDensity.current) { 36.dp.roundToPx() }
    // Back from the chat, which was read or answered there.
    LaunchedEffect(Unit) { inbox.skip() }

    Column(Modifier.fillMaxSize().background(Theme.Surface.background).testTag("inboxCard")) {
        NavBar(
            title = { CardPlace(inbox, shown?.takeIf { it.id == unnamed }?.row?.item?.name) },
            principal = true,
            leading = { if (nav?.canPop != false) NavCircleButton("chevron.left", "Back") { nav?.pop() } },
            trailing = { if (shown != null) CardButtons(app, shown.row) { back = it } },
        )
        Box(Modifier.weight(1f)) {
            if (shown != null) AnimatedContent(
                shown, contentKey = { it.id }, label = "inboxCard",
                transitionSpec = {
                    // The next one comes from the right, the one before from the left.
                    val by = if (back) -step else step
                    val fade = tween<Float>(220, easing = Motion.enter)
                    val move = tween<IntOffset>(260, easing = Motion.enter)
                    if (reduce) fadeIn(fade) togetherWith fadeOut(tween(150, easing = Motion.enter))
                    else (fadeIn(fade) + slideInHorizontally(move) { by }) togetherWith
                        (fadeOut(tween(150, easing = Motion.enter)) + slideOutHorizontally(move) { -by })
                },
            ) { InboxCard(app, it.row, it.ask) { left -> if (left) unnamed = it.id else if (unnamed == it.id) unnamed = null } }
            LaunchedEffect(shown?.id) { back = false }
            InboxToast(
                app,
                Modifier.align(Alignment.BottomCenter).windowInsetsPadding(WindowInsets.ime.union(iosBottomInsets))
                    .padding(bottom = if (shown?.row?.item?.group == InboxItem.Group.Review) 72.dp else 12.dp),
            )
        }
    }
}

/** Which of how many. The chat's name has the page to itself, not the room two
 *  groups of buttons leave; once scrolled off the page it is here instead. */
@Composable
private fun CardPlace(inbox: InboxModel, name: String?) {
    val said = name ?: inbox.position?.let { (at, of) -> "$at / $of" } ?: return
    Crossfade(name != null, animationSpec = tween(180, easing = Motion.enter), label = "inboxBar") { named ->
        // What fades out keeps the look it had.
        val words = remember { mutableStateOf(said) }
        if (named == (name != null)) words.value = said
        Words(
            words.value,
            IosFont.subheadline.copy(fontWeight = FontWeight.Medium, fontFeatureSettings = "tnum"),
            if (named) Theme.Text.primary else Theme.Text.secondary,
            Modifier.testTag(if (named) "inboxBarTitle" else "inboxPosition"), maxLines = 1,
        )
    }
}

@Composable
private fun CardButtons(app: AppModel, row: InboxRow, back: (Boolean) -> Unit) {
    val inbox = app.inbox
    var menu by remember { mutableStateOf(false) }
    fun move(n: Int) {
        Haptics.selection()
        back(n < 0)
        inbox.move(n)
    }
    NavButtonGroup {
        Box(Modifier.testTag("inboxOpenChat")) {
            NavGroupIcon("arrow.up.right", contentDescription = "Open Chat", width = 48.dp) {
                Haptics.selection()
                app.openInboxChat(row, inbox.ask)
            }
        }
        Box(Modifier.testTag("inboxMore")) {
            NavGroupIcon("ellipsis", contentDescription = "More", width = 48.dp) { menu = true }
            IosMenu(
                menu, { menu = false },
                buildList {
                    if (!menu) return@buildList
                    add(MenuItem(InboxL.previous, "chevron.left", enabled = inbox.canMove(-1)) { move(-1) })
                    add(MenuItem(InboxL.next, "chevron.right", enabled = inbox.canMove(1)) { move(1) })
                    if (inbox.canAct(row) && !inbox.elsewhere) {
                        add(MenuItem.Divider)
                        add(
                            if (row.item.later > 0) MenuItem("Back to List", "arrow.uturn.backward") { inbox.wake(row) }
                            else laterMenu(inbox, row),
                        )
                        if (row.item.group == InboxItem.Group.Review) {
                            add(MenuItem(InboxL.keepUnread, "envelope.badge") { back(false); inbox.keepUnread(row) })
                        }
                    }
                },
            )
        }
    }
}

/** Lines longer than this are hard to read, on a tablet's page. */
private val PAGE = 720.dp
private val GAP = 16.dp

/** One chat, and one of its asks. */
@Composable
private fun InboxCard(app: AppModel, row: InboxRow, ask: InboxAsk?, nameLeft: (Boolean) -> Unit) {
    val inbox = app.inbox
    val decides = row.item.group == InboxItem.Group.Decide
    val gone = inbox.elsewhere && inbox.current?.id == row.id
    val foot = !decides || gone
    Column(Modifier.fillMaxSize()) {
        BoxWithConstraints(Modifier.weight(1f).fillMaxWidth().imePadding()) {
            val room = maxHeight
            val density = LocalDensity.current
            // Counted from the foot where it waits for an answer: that is
            // where the thumb is, and it stays there while the words above
            // are still coming in.
            val scroll = rememberScrollState()
            var askHeight by remember { mutableIntStateOf(0) }
            var nameHeight by remember { mutableIntStateOf(0) }
            val top = with(density) { 8.dp.roundToPx() }
            LaunchedEffect(scroll) {
                snapshotFlow {
                    val up = if (decides) scroll.maxValue - scroll.value else scroll.value
                    nameHeight > 0 && scroll.maxValue != Int.MAX_VALUE && up >= top + nameHeight
                }.collect { nameLeft(it) }
            }
            val end = if (foot) 16.dp else 16.dp + iosBottomInset
            val over = if (decides) with(density) { askHeight - (room - end).roundToPx() } else 0
            // An ask longer than the page is read from its top.
            LaunchedEffect(over > 0) { if (over > 0) scroll.scrollTo(over) }
            Column(
                Modifier.fillMaxSize().interactiveKeyboardDismiss()
                    .verticalScroll(scroll, reverseScrolling = decides)
                    .heightIn(min = room)
                    .wrapContentWidth().widthIn(max = PAGE)
                    .padding(horizontal = 20.dp).padding(top = 8.dp, bottom = end),
                verticalArrangement = Arrangement.SpaceBetween,
            ) {
                CardWords(app, row, ask, decides, gone) { nameHeight = it }
                if (decides) Box(Modifier.padding(top = GAP).onSizeChanged { askHeight = it.height }) { Waits(app, row, ask, gone) }
            }
        }
        if (foot) Foot(inbox, row, gone)
    }
}

// ---- What was said ----

@Composable
private fun CardWords(app: AppModel, row: InboxRow, ask: InboxAsk?, decides: Boolean, gone: Boolean, nameHeight: (Int) -> Unit) {
    val inbox = app.inbox
    val uri = LocalUriHandler.current
    val quiet = Theme.Text.secondary
    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(GAP)) {
        val other = if (inbox.feeds.size > 1 && row.computer != app.pairing?.id) app.inboxComputer(row.computer) else null
        Column(verticalArrangement = Arrangement.spacedBy(3.dp)) {
            Words(row.item.name, IosFont.title3.copy(fontWeight = FontWeight.SemiBold), Theme.Text.primary, Modifier.testTag("inboxTitle").onSizeChanged { nameHeight(it.height) }, maxLines = 2)
            Words(
                listOfNotNull(InboxText.from(app, row), other, Lead.ago(row.item.at, halfMinute())).joinToString(" · "),
                IosFont.footnote.copy(fontFeatureSettings = "tnum"), quiet, maxLines = 1,
            )
        }
        if (gone) T(InboxL.gone, IosFont.footnote, quiet)
        else if (!inbox.canAct(row)) Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            Sym("wifi.slash", IosFont.footnote, quiet, Modifier.padding(top = 1.dp))
            Words(InboxL.unreachable(app.inboxComputer(row.computer)), IosFont.footnote, quiet)
        }
        // The question itself is on the card below: not twice.
        val asked = ask?.ask?.takeIf { decides }?.line.orEmpty()
        val detail = inbox.detail(row, ask)
        val said = detail?.value
        val why = detail?.failed
        when {
            said != null -> {
                if (said.you.isNotEmpty()) Yours(said.you)
                if (said.says.isNotEmpty() && InboxText.flat(said.says) != asked) Box { MarkdownText(said.says) }
                // A turn that ended without a word says so: a blank page
                // looks like one that is still to come.
                if (said.says.isEmpty() && !decides) T(
                    if (row.item.kind == InboxItem.Kind.Failed) InboxL.failed else InboxL.silent,
                    IosFont.body, quiet, Modifier.testTag("inboxSilent"),
                )
                said.pr?.takeIf { it.number > 0 }?.let { pr -> LeadPRRow(pr, false, Modifier.width(IntrinsicSize.Max)) { runCatching { uri.openUri(pr.url) } } }
            }
            why != null -> {
                if (row.item.preview.isNotEmpty()) Early(app, row, asked)
                Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    Words(why, IosFont.footnote, quiet, Modifier.weight(1f, fill = false))
                    T(
                        "Retry", IosFont.footnote.copy(fontWeight = FontWeight.SemiBold), Theme.accent,
                        Modifier.pressable { inbox.loadDetail(row, ask, again = true) }, maxLines = 1,
                    )
                }
            }
            else -> Early(app, row, asked)
        }
    }
}

/** What the person asked, in the chat's own bubble. */
@Composable
private fun Yours(text: String) {
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
        Spacer(Modifier.width(48.dp))
        Box(
            Modifier.weight(1f, fill = false).testTag("inboxYou")
                .background(Theme.Bubble.user, RoundedCornerShape(Theme.Radius.bubble)).padding(horizontal = 14.dp, vertical = 9.dp),
        ) { Words(text, IosFont.subheadline, Theme.Bubble.userText, maxLines = 3) }
    }
}

/** The list's words, until the chat's come. */
@Composable
private fun Early(app: AppModel, row: InboxRow, asked: String) {
    if (row.item.preview.isEmpty() && row.item.group == InboxItem.Group.Review) {
        Box(Modifier.fillMaxWidth().padding(top = 48.dp), contentAlignment = Alignment.Center) { Spinner(SpinnerSize.small) }
    } else InboxText.about(app, row).takeIf { it != asked }?.let { Words(it, IosFont.body, Theme.Text.secondary) }
}

// ---- What it waits for ----

@Composable
private fun Waits(app: AppModel, row: InboxRow, k: InboxAsk?, gone: Boolean) {
    val inbox = app.inbox
    val focus = LocalFocusManager.current
    val acts = inbox.canAct(row)
    val a = k?.ask

    fun send(go: suspend () -> Boolean) {
        // The second tap of a double tap isn't meant for the card that just
        // came up.
        if (!inbox.armed || inbox.sending != null) return
        focus.clearFocus()
        Haptics.impact(Haptics.Impact.Rigid)
        // The page's scope: this card is gone once its answer is on its way.
        app.scope.launch { Haptics.notify(if (go()) Haptics.Notify.Success else Haptics.Notify.Error) }
    }

    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(10.dp)) {
        if (k != null) Whose(inbox, row, k)
        if (k != null && a != null && !k.readOnly) {
            if (k.expired) Note(InboxL.turnOver)
            // Another way out is on its way: the card is still, with no spinner.
            val sending = inbox.sending?.let { s -> if (s.ask == k.id) s.option else InboxModel.NO_ANSWER }
            Box(Modifier.alpha(if (acts && !gone) 1f else 0.5f)) {
                LeadAskCard(
                    a, sending,
                    start = remember(k.id) { inbox.draft(k, row) },
                    sendTitle = if (inbox.hasMore) InboxL.sendNext else InboxL.send,
                    enabled = acts && !gone,
                    kept = { inbox.keep(it, k, row) },
                ) { answers, n -> send { inbox.answer(k, answers, n) } }
            }
        } else {
            Note(if (k?.readOnly == true) InboxL.readOnly else InboxL.chatOnly)
            Capsule("Open Chat", filled = false) {
                Haptics.selection()
                app.openInboxChat(row, k)
            }
        }
        inbox.failure?.let { why ->
            Row(Modifier.testTag("inboxFailure"), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                Sym("exclamationmark.triangle.fill", IosFont.caption, Theme.Text.destructive, Modifier.padding(top = 1.dp))
                Words(why, IosFont.caption, Theme.Text.destructive)
            }
        }
        if (!gone) Ways(inbox, k, acts) { ask -> send { inbox.dismiss(ask) } }
    }
}

/** The thread that asks, when it isn't the chat itself, and which of several
 *  asks this is. */
@Composable
private fun Whose(inbox: InboxModel, row: InboxRow, k: InboxAsk) {
    val n = row.item.asks.size
    if (k.from.isEmpty() && n < 2) return
    val style = IosFont.footnote.copy(fontWeight = FontWeight.Medium)
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        BasicText(
            k.from.joinToString(" › "), Modifier.weight(1f), style = style.copy(color = Theme.Text.secondary),
            maxLines = 1, overflow = TextOverflow.StartEllipsis,
        )
        if (n > 1) {
            val at = row.item.asks.indexOfFirst { it.id == k.id }.coerceAtLeast(0)
            Row(verticalAlignment = Alignment.CenterVertically) {
                Pager(inbox, "chevron.left", InboxL.previous, at - 1, n)
                Words("${at + 1} / $n", style.copy(fontFeatureSettings = "tnum"), Theme.Text.secondary, maxLines = 1)
                Pager(inbox, "chevron.right", InboxL.next, at + 1, n)
            }
        }
    }
}

@Composable
private fun Pager(inbox: InboxModel, symbol: String, says: String, to: Int, of: Int) {
    val on = to in 0 until of
    Box(
        Modifier.size(36.dp, 32.dp).alpha(if (on) 1f else 0.35f).pressable(on) { Haptics.selection(); inbox.pickAsk(to) },
        contentAlignment = Alignment.Center,
    ) { Sym(symbol, 12.dp, Theme.Text.secondary, contentDescription = says) }
}

@Composable
private fun Note(text: String) = T(text, IosFont.footnote, Theme.Text.secondary)

/** Leaving it for now, or without an answer. */
@Composable
private fun Ways(inbox: InboxModel, k: InboxAsk?, acts: Boolean, dismiss: (InboxAsk) -> Unit) {
    val still = inbox.sending == null
    Row(Modifier.fillMaxWidth().padding(horizontal = 22.dp), verticalAlignment = Alignment.CenterVertically) {
        // An approval is allowed or denied: there is no third way.
        if (k != null && !k.isApproval && acts) Row(
            Modifier.heightIn(min = 44.dp).pressable(still) { dismiss(k) }.testTag("inboxDismiss"),
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            if (inbox.sending == InboxModel.Sending(k.id, InboxModel.NO_ANSWER)) Spinner(SpinnerSize.mini)
            T(InboxL.dontAnswer, IosFont.subheadline, Theme.Text.secondary, maxLines = 1)
        }
        Spacer(Modifier.weight(1f).widthIn(min = 12.dp))
        if (inbox.canMove(1)) Box(
            Modifier.heightIn(min = 44.dp).pressable(still) { Haptics.selection(); inbox.move(1) }.testTag("inboxSkip"),
            contentAlignment = Alignment.Center,
        ) { T("Skip", IosFont.subheadline, Theme.Text.secondary, maxLines = 1) }
    }
}

// ---- Its foot, where there is only something to read ----

@Composable
private fun Foot(inbox: InboxModel, row: InboxRow, gone: Boolean) {
    Box(
        Modifier.fillMaxWidth().background(Theme.Surface.background).iosBottomSafeArea()
            .wrapContentWidth().widthIn(max = PAGE)
            .padding(start = 20.dp, end = 20.dp, top = 8.dp, bottom = 12.dp),
    ) {
        if (gone) Capsule(if (inbox.deck.isEmpty()) "Back to List" else InboxL.next, Modifier.testTag("inboxNext")) {
            Haptics.selection()
            inbox.skip()
        } else Capsule(if (inbox.hasMore) InboxL.doneNext else "Done", Modifier.testTag("inboxDone"), enabled = inbox.canAct(row)) {
            Haptics.selection()
            inbox.done(row)
        }
    }
}

@Composable
private fun Capsule(title: String, modifier: Modifier = Modifier, filled: Boolean = true, enabled: Boolean = true, action: () -> Unit) {
    val ink = Theme.Text.primary
    Box(
        modifier.fillMaxWidth().height(44.dp).alpha(if (enabled) 1f else 0.4f).pressable(enabled, onClick = action)
            .clip(CircleShape).background(if (filled) ink else ink.copy(alpha = 0.08f)),
        contentAlignment = Alignment.Center,
    ) { T(title, IosFont.subheadline.copy(fontWeight = FontWeight.SemiBold), if (filled) Theme.Surface.background else ink, maxLines = 1) }
}
