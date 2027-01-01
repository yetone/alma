// A thread opened in the lead's panel (docs/lead.md, The thread's ask): how
// it is getting on, what it waits on the person for, answered right here,
// its pull request and the last thing it said. Its chat is one tap away.
// Port of Lead/LeadDetail.swift.

package me.yetone.alma.lead

import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.SizeTransform
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.snap
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicText
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.input.key.KeyEventType
import androidx.compose.ui.input.key.isAltPressed
import androidx.compose.ui.input.key.isCtrlPressed
import androidx.compose.ui.input.key.isMetaPressed
import androidx.compose.ui.input.key.isShiftPressed
import androidx.compose.ui.input.key.key
import androidx.compose.ui.input.key.onPreviewKeyEvent
import androidx.compose.ui.input.key.type
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.lifecycle.repeatOnLifecycle
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import me.yetone.alma.agents.HerdrPR
import me.yetone.alma.agents.PRBadge
import me.yetone.alma.agents.PromptCommand
import me.yetone.alma.agents.prTint
import me.yetone.alma.design.IosFont
import me.yetone.alma.design.LocalNav
import me.yetone.alma.design.LocalReduceMotion
import me.yetone.alma.design.Motion
import me.yetone.alma.design.NavBar
import me.yetone.alma.design.NavCircleButton
import me.yetone.alma.design.NavTextButton
import me.yetone.alma.design.NavTitle
import me.yetone.alma.design.Spinner
import me.yetone.alma.design.SpinnerSize
import me.yetone.alma.design.Sym
import me.yetone.alma.design.Sys
import me.yetone.alma.design.T
import me.yetone.alma.design.Theme
import me.yetone.alma.design.isFromHardwareKeyboard
import me.yetone.alma.design.medium
import me.yetone.alma.design.pressable
import me.yetone.alma.design.semibold
import me.yetone.alma.markdown.MarkdownText
import me.yetone.alma.networking.ApiError
import me.yetone.alma.networking.LeadApi
import me.yetone.alma.networking.LeadAsk
import me.yetone.alma.networking.LeadAskAnswer
import me.yetone.alma.networking.LeadDetail
import me.yetone.alma.networking.LeadOpen
import me.yetone.alma.support.ErrorText
import me.yetone.alma.support.Haptics
import me.yetone.alma.support.L10n
import me.yetone.alma.support.PollBackoff

/** The open thread ([ref]), read while its page is on screen, and the
 *  answer sent. */
class LeadDetailModel(val ref: String) {
    /** Why the page has nothing to show and goes. */
    enum class End {
        /** An Alma from before this: its chat opens instead. */
        Unsupported,
        /** The thread left the lead. */
        Gone,
    }

    var detail by mutableStateOf<LeadDetail?>(null); private set
    var end by mutableStateOf<End?>(null); private set
    /** The option being sent, 0 for Submit. */
    var sending by mutableStateOf<Int?>(null); private set
    /** Why the last answer didn't go. */
    var failure by mutableStateOf<String?>(null); private set
    private val kick = Channel<Unit>(Channel.CONFLATED)
    private var sentAt = Long.MIN_VALUE

    /** Polls the thread as the links are, until cancelled. */
    suspend fun run(api: LeadApi, links: LeadLinksModel) {
        val backoff = PollBackoff(2_000, 8_000)
        while (currentCoroutineContext().isActive) {
            val asked = System.nanoTime()
            val wait = try {
                val d = api.detail(links.leadRef, ref)
                // Read before an answer went: the thread as it was.
                val stale = sending != null || asked < sentAt
                val changed = !stale && d != detail
                if (changed) {
                    detail = d
                    links.take(d.child)
                }
                backoff.next(changed)
            } catch (e: CancellationException) {
                throw e
            } catch (e: ApiError) {
                if (e.status == 404) {
                    end = if (e.message == "Route not found") End.Unsupported else End.Gone
                    return
                }
                6_000L
            } catch (_: Throwable) {
                6_000L
            }
            if (withTimeoutOrNull(wait) { kick.receive() } != null) backoff.reset()
        }
    }

    /** Sends the person's answers to what the thread asks; whether they went. */
    suspend fun answer(ask: LeadAsk, answers: List<LeadAskAnswer>, option: Int, api: LeadApi, links: LeadLinksModel): Boolean {
        if (sending != null) return false
        sending = option
        failure = null
        try {
            // Leaving the page doesn't take an answer back.
            val row = withContext(NonCancellable) { api.answer(links.leadRef, ref, ask.id, answers) }
            sentAt = System.nanoTime()
            detail = detail?.copy(child = row)
            links.answered(ask, row)
            return true
        } catch (e: CancellationException) {
            throw e
        } catch (e: Throwable) {
            failure = if (e is ApiError && e.status == 409) LeadL.askChanged else LeadL.notSent(ErrorText.of(e, e.message ?: e.toString()))
            return false
        } finally {
            sending = null
            kick.trySend(Unit)
            links.refresh()
        }
    }
}

/** The answer being made: what is picked and written, per question. */
data class LeadAskDraft(val picks: List<Set<Int>>, val texts: List<String>) {
    fun text(i: Int): String = texts.getOrNull(i)?.trim() ?: ""

    fun picked(n: Int, i: Int): Boolean = picks.getOrNull(i)?.contains(n) == true

    /** Option [n] (from 1) tapped. */
    fun pick(n: Int, i: Int, multi: Boolean): LeadAskDraft {
        val was = picks.getOrNull(i) ?: return this
        return if (multi) copy(picks = picks.with(i, if (n in was) was - n else was + n))
        else LeadAskDraft(picks.with(i, setOf(n)), texts.with(i, ""))
    }

    /** Words written; where one answer is wanted, they are it. */
    fun write(text: String, i: Int, multi: Boolean): LeadAskDraft {
        if (texts.getOrNull(i) == null || texts[i] == text) return this
        return LeadAskDraft(if (multi) picks else picks.with(i, emptySet()), texts.with(i, text))
    }

    fun isAnswered(i: Int, ask: LeadAsk): Boolean {
        val q = ask.questions.getOrNull(i) ?: return false
        val p = picks.getOrNull(i) ?: return false
        // Nothing ticked is an answer too, where the screen has boxes.
        return p.isNotEmpty() || text(i).isNotEmpty() || (q.multi && ask.source == LeadAsk.Source.Screen)
    }

    /** Every question's answer; null while one has none. */
    fun answers(ask: LeadAsk): List<LeadAskAnswer>? =
        if (ask.questions.indices.all { isAnswered(it, ask) }) ask.questions.indices.map { LeadAskAnswer(picks[it].sorted(), text(it)) }
        else null

    companion object {
        /** Starts with what is ticked on the agent's screen. */
        fun of(ask: LeadAsk) = LeadAskDraft(
            ask.questions.map { q -> if (q.multi) q.options.indices.filter { q.options[it].checked }.map { it + 1 }.toSet() else emptySet() },
            ask.questions.map { "" },
        )

        private fun <T> List<T>.with(i: Int, v: T): List<T> = mapIndexed { j, old -> if (j == i) v else old }
    }
}

private const val RECOMMENDED = "(recommended)"

val LeadAsk.Option.recommended: Boolean get() = label.length > RECOMMENDED.length && label.endsWith(RECOMMENDED, ignoreCase = true)

/** Its words, in the person's language where they are Alma's own (an
 *  approval's); "(Recommended)" is told apart. */
val LeadAsk.Option.title: String
    get() = when {
        kind == LeadAsk.Kind.AllowOnce && label == "Allow" -> LeadL.allow
        kind == LeadAsk.Kind.AllowAlways -> LeadL.allowInChat
        kind == LeadAsk.Kind.Deny && label == "Deny" -> LeadL.deny
        kind == LeadAsk.Kind.Raise -> LeadL.raise
        kind == LeadAsk.Kind.End -> LeadL.end
        kind == LeadAsk.Kind.OnceMore -> LeadL.onceMore
        kind == LeadAsk.Kind.Withdraw -> LeadL.withdraw
        kind == LeadAsk.Kind.Resume -> L10n.tr("Resume")
        kind == LeadAsk.Kind.Stop -> L10n.tr("Stop")
        recommended -> label.dropLast(RECOMMENDED.length).trim()
        else -> label
    }

// ---- The page ----

@Composable
internal fun LeadDetailPage(model: LeadLinksModel, api: LeadApi, ref: String, onOpen: (LeadOpen) -> Unit) {
    val nav = LocalNav.current
    val page = remember(ref) { LeadDetailModel(ref) }
    val scope = rememberCoroutineScope()
    val focus = LocalFocusManager.current
    val uri = LocalUriHandler.current
    val reduce = LocalReduceMotion.current
    // The list's row and the page's agree: each answer to either is put in
    // the list (LeadLinksModel.take).
    val child = model.links?.children?.firstOrNull { it.ref == ref } ?: page.detail?.child
    val ask = child?.let(model::ask)

    val lifecycle = androidx.lifecycle.compose.LocalLifecycleOwner.current.lifecycle
    LaunchedEffect(page, model) {
        lifecycle.repeatOnLifecycle(androidx.lifecycle.Lifecycle.State.STARTED) { if (page.end == null) page.run(api, model) }
    }
    LaunchedEffect(page.end) {
        when (page.end) {
            LeadDetailModel.End.Unsupported -> {
                model.detailUnsupported()
                nav?.pop()
                child?.let { onOpen(it.open) }
            }
            LeadDetailModel.End.Gone -> {
                nav?.pop()
                model.refresh()
            }
            null -> {}
        }
    }

    fun send(answers: List<LeadAskAnswer>, option: Int, to: LeadAsk) {
        focus.clearFocus()
        Haptics.impact(Haptics.Impact.Rigid)
        scope.launch {
            val sent = page.answer(to, answers, option, api, model)
            Haptics.notify(if (sent) Haptics.Notify.Success else Haptics.Notify.Error)
        }
    }

    Column(Modifier.fillMaxSize().background(Theme.Surface.background)) {
        NavBar(
            title = { NavTitle(child?.let(Lead::numbered) ?: Lead.titleOf("")) },
            leading = { NavCircleButton("chevron.left", LeadL.back) { nav?.pop() } },
            trailing = {
                if (child != null) NavTextButton(LeadL.open) {
                    Haptics.selection()
                    onOpen(child.open)
                }
            },
        )
        if (child != null) Column(
            Modifier.weight(1f).fillMaxWidth().imePadding().verticalScroll(rememberScrollState())
                .padding(start = 20.dp, end = 20.dp, top = 8.dp, bottom = 28.dp),
        ) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                LeadAgentMark(child.agent, Theme.Palette.foreground)
                LeadMeta(child, Modifier.weight(1f))
                LeadDot(child.stands)
            }
            // The last one stays while it fades.
            var failure by remember { mutableStateOf("") }
            page.failure?.let { failure = it }
            val fade = tween<Float>(220, easing = Motion.enter)
            AnimatedVisibility(page.failure != null, enter = fadeIn(fade), exit = fadeOut(tween(150, easing = Motion.enter))) {
                Row(Modifier.padding(top = 16.dp), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    Sym("exclamationmark.triangle.fill", IosFont.caption, Theme.Text.destructive, Modifier.padding(top = 1.dp))
                    Words(failure, IosFont.caption, Theme.Text.destructive)
                }
            }
            AnimatedContent(
                ask, contentKey = { it?.id }, label = "lead-ask",
                transitionSpec = {
                    fadeIn(fade) togetherWith fadeOut(tween(150, easing = Motion.enter)) using
                        SizeTransform(clip = false) { _, _ -> if (reduce) snap() else tween(220, easing = Motion.enter) }
                },
            ) { a ->
                if (a != null) Box(Modifier.padding(top = 16.dp)) {
                    LeadAskCard(a, page.sending) { answers, option -> send(answers, option, a) }
                }
            }
            (child.pr ?: page.detail?.pr)?.let { pr -> LeadPRRow(pr, child.ciFailed, Modifier.padding(top = 16.dp)) { runCatching { uri.openUri(pr.url) } } }
            (page.detail?.says ?: child.lastReply)?.let { says ->
                Box(Modifier.padding(top = 16.dp)) { MarkdownText(says) }
            }
            // It waits, and what for can't be told from here: its chat can.
            if (child.state == "needs_you" && child.ask == null && page.detail != null) {
                Box(
                    Modifier.padding(top = 16.dp).fillMaxWidth().height(40.dp)
                        .pressable { onOpen(child.open) }
                        .clip(CircleShape).background(Theme.Text.primary.copy(alpha = 0.08f)),
                    contentAlignment = Alignment.Center,
                ) { T(LeadL.open, IosFont.subheadline.semibold, Theme.Text.primary, maxLines = 1) }
            }
        }
    }
}

/** What a thread wrote, as it wrote it: [T] would put a word Alma knows
 *  into the app's language. */
@Composable
internal fun Words(text: String, style: TextStyle, color: Color, modifier: Modifier = Modifier, maxLines: Int = Int.MAX_VALUE) =
    BasicText(text, modifier, style = style.copy(color = color), maxLines = maxLines, overflow = TextOverflow.Ellipsis)

/** The pull request of the thread's branch; a tap opens it. [failed]: its
 *  CI is why the thread waits. */
@Composable
internal fun LeadPRRow(pr: HerdrPR, failed: Boolean, modifier: Modifier = Modifier, onOpen: () -> Unit) {
    Row(
        modifier.fillMaxWidth().testTag("leadPR")
            .pressable(scale = 0.98f) { Haptics.selection(); onOpen() }
            .clip(RoundedCornerShape(14.dp)).background(Theme.Text.primary.copy(alpha = 0.05f))
            .heightIn(min = 44.dp).padding(horizontal = 12.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Sym("arrow.triangle.pull", IosFont.footnote, prTint(pr))
        PRBadge(pr)
        Words(pr.title, IosFont.subheadline, Theme.Text.primary, Modifier.weight(1f), maxLines = 1)
        if (failed) Words(LeadL.ciFailed, IosFont.caption.medium, Theme.Text.destructive, maxLines = 1)
    }
}

// ---- The ask ----

private val askRow = RoundedCornerShape(14.dp)
private val plainRow = RoundedCornerShape(12.dp)

/** What the thread asks, answered here: an approval by its buttons, a
 *  question or the choice on an agent's screen by its options. One question
 *  with one answer goes at a tap. [sending]: the option on its way, 0 for
 *  Submit.
 *
 *  [sendTitle]: what the button that sends says, where a tap on an option
 *  only picks it (the inbox: the next card comes up as this one goes).
 *  [kept] is told of each change, to keep what was picked and written; it
 *  comes back as [start]. [known]: the page's own title, not said again.
 *  [aboutRoom]: the most of the card that what it is about may take; past it
 *  that scrolls by itself, and the answers stay where they can be tapped. */
@Composable
internal fun LeadAskCard(
    ask: LeadAsk,
    sending: Int?,
    start: LeadAskDraft? = null,
    sendTitle: String? = null,
    enabled: Boolean = true,
    kept: ((LeadAskDraft) -> Unit)? = null,
    known: String = "",
    aboutRoom: Dp? = null,
    onSend: (List<LeadAskAnswer>, Int) -> Unit,
) {
    val title = if (ask.title == known) "" else ask.title
    var draft by remember(ask.id) { mutableStateOf(start ?: LeadAskDraft.of(ask)) }
    fun change(d: LeadAskDraft) { draft = d; kept?.invoke(d) }
    // A tap on an option is the answer.
    val atOnce = ask.atOnce && sendTitle == null
    val still = sending != null || !enabled
    val fields = remember(ask.id) { ask.questions.map { FocusRequester() } }
    val focus = LocalFocusManager.current
    val approval = ask.source == LeadAsk.Source.Approval
    // The one thing on its page (the inbox): a hairline round it, and the
    // options are rows of a list, not grey plates on a grey plate.
    val plain = sendTitle != null
    val shape = RoundedCornerShape(if (plain) 24.dp else 16.dp)
    val inset = if (plain) Modifier.padding(horizontal = 10.dp) else Modifier

    // Return: the answers go once there is one for each question, else on to
    // the next to answer.
    fun returned(i: Int) {
        val all = draft.answers(ask)
        if (draft.text(i).isNotEmpty() && all != null) {
            onSend(all, 0)
        } else if (draft.isAnswered(i, ask)) {
            val next = ask.questions.indices.firstOrNull { !draft.isAnswered(it, ask) } ?: return
            if (ask.questions[next].custom) runCatching { fields[next].requestFocus() } else focus.clearFocus()
        }
    }

    Column(
        Modifier.fillMaxWidth().testTag("leadAsk").clip(shape).background(if (plain) Theme.Surface.background else Theme.Surface.code)
            .border(1.dp, if (plain) Theme.Text.primary.copy(alpha = 0.12f) else Theme.accent.copy(alpha = 0.35f), shape)
            .padding(if (plain) 12.dp else 14.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        if (title.isNotEmpty() || ask.detail.isNotEmpty() || ask.code.isNotEmpty()) {
            val scroll = rememberScrollState()
            Column(
                if (aboutRoom == null) Modifier else Modifier.heightIn(max = aboutRoom).testTag("leadAskAbout").verticalScroll(scroll),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                if (title.isNotEmpty()) {
                    Row(inset.padding(top = if (plain) 4.dp else 0.dp), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        if (approval) {
                            if (!plain) Sym("hand.raised.fill", IosFont.subheadline, if (ask.danger) Theme.Text.destructive else Theme.Status.waiting, Modifier.padding(top = 1.dp))
                            // The server words it in English; a known one reads in
                            // the app's language.
                            T(title, IosFont.subheadline.semibold, Theme.Text.primary)
                        } else Words(title, IosFont.subheadline.semibold, Theme.Text.primary)
                    }
                }
                if (ask.detail.isNotEmpty()) Words(ask.detail, IosFont.footnote, Theme.Text.secondary, inset)
                if (ask.code.isNotEmpty()) PromptCommand(ask.code, cutAbove = false, showAll = null)
            }
        }
        if (approval) {
            LeadApproval(ask.questions[0].options, sending, enabled, danger = plain && ask.danger) { n -> onSend(listOf(LeadAskAnswer(listOf(n))), n) }
        } else {
            ask.questions.forEachIndexed { i, q ->
                val own = q.options.indexOfFirst { it.kind == LeadAsk.Kind.Text }
                Column(verticalArrangement = Arrangement.spacedBy(if (plain) 2.dp else 6.dp)) {
                    if (q.text.isNotEmpty()) Words(
                        q.text, if (plain && title.isEmpty()) IosFont.subheadline.semibold else IosFont.subheadline.medium, Theme.Text.primary,
                        if (plain) inset.padding(top = 4.dp, bottom = 6.dp) else Modifier.padding(bottom = 2.dp),
                    )
                    q.options.forEachIndexed { j, o ->
                        if (j != own) LeadAskOption(o, j + 1, q.multi, draft.picked(j + 1, i), still, atOnce && sending == j + 1, plain) {
                            Haptics.selection()
                            focus.clearFocus()
                            change(draft.pick(j + 1, i, q.multi))
                            if (atOnce) draft.answers(ask)?.let { onSend(it, j + 1) }
                        }
                    }
                    if (q.custom || own >= 0) {
                        LeadOwnWords(
                            q, (if (own >= 0) own else q.options.size) + 1, draft.texts.getOrElse(i) { "" }, !still, fields[i], plain,
                            onChange = { change(draft.write(it, i, q.multi)) }, onReturn = { returned(i) },
                        )
                    }
                }
            }
            // Words written for the one question need sending too.
            if (!atOnce || draft.text(0).isNotEmpty()) {
                val answers = draft.answers(ask)
                val ink = Theme.Text.primary
                // Nothing picked yet: a quiet place to look at, not a grey slab.
                val off = answers == null
                val fill by animateColorAsState(ink.copy(alpha = if (!off) 1f else if (plain) 0.06f else 0.3f), tween(160), label = "ask-send")
                val words by animateColorAsState(if (off && plain) Theme.Text.tertiary else Theme.Surface.background, tween(160), label = "ask-send-words")
                Row(
                    Modifier.fillMaxWidth().height(if (plain) 44.dp else 40.dp).testTag("leadAskSubmit")
                        .pressable(enabled = answers != null && !still) { answers?.let { onSend(it, 0) } }
                        .clip(CircleShape).background(fill),
                    horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.CenterHorizontally),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    if (sending == 0) Spinner(SpinnerSize.mini, Theme.Surface.background)
                    if (sendTitle != null) Words(sendTitle, IosFont.subheadline.semibold, words, maxLines = 1)
                    else T(LeadL.submit, IosFont.subheadline.semibold, Theme.Surface.background, maxLines = 1)
                }
            }
        }
    }
}

@Composable
private fun LeadAskOption(o: LeadAsk.Option, n: Int, multi: Boolean, picked: Boolean, busy: Boolean, sending: Boolean, plain: Boolean, onPick: () -> Unit) {
    val fill by animateColorAsState(askFill(picked && (plain || !multi), plain), Motion.snappy(), label = "lead-option")
    Row(
        Modifier.fillMaxWidth()
            .pressable(enabled = !busy, scale = 0.98f, onClick = onPick)
            .semantics { selected = picked }
            .clip(if (plain) plainRow else askRow).background(fill).padding(horizontal = if (plain) 10.dp else 12.dp, vertical = 10.dp),
        horizontalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        if (multi) {
            val box = RoundedCornerShape(5.dp)
            Box(
                Modifier.padding(top = 1.dp).size(18.dp).clip(box)
                    .background(if (picked) Theme.Text.primary else Color.Transparent)
                    .border(1.5.dp, if (picked) Theme.Text.primary else Theme.Text.tertiary, box),
                contentAlignment = Alignment.Center,
            ) { if (picked) Sym("checkmark", 10.dp, Theme.Surface.background) }
        } else LeadAskNumber(n, picked, plain)
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(if (plain) 2.dp else 3.dp)) {
            Words(o.title, if (plain) IosFont.subheadline.medium else IosFont.subheadline, Theme.Text.primary)
            if (o.detail.isNotEmpty()) Words(o.detail, if (plain) IosFont.footnote else IosFont.caption, Theme.Text.secondary)
            if (o.recommended) T(LeadL.recommended, IosFont.caption2, Theme.Text.tertiary)
        }
        if (sending) Spinner(SpinnerSize.mini, modifier = Modifier.align(Alignment.CenterVertically))
    }
}

@Composable
private fun askFill(picked: Boolean, plain: Boolean) = when {
    plain -> Theme.Text.primary.copy(alpha = if (picked) 0.06f else 0f)
    picked -> Theme.accent.copy(alpha = 0.16f)
    else -> Theme.Text.primary.copy(alpha = 0.06f)
}

@Composable
private fun LeadAskNumber(n: Int, picked: Boolean, plain: Boolean) {
    if (!plain) return Words("$n", IosFont.subheadline.copy(fontFeatureSettings = "tnum"), Theme.Text.secondary)
    // The desktop's: a small key, dark once it is the one.
    val key = RoundedCornerShape(6.dp)
    val fill by animateColorAsState(Theme.Text.primary.copy(alpha = if (picked) 1f else 0f), Motion.snappy(), label = "ask-key")
    val edge by animateColorAsState(Theme.Text.primary.copy(alpha = if (picked) 1f else 0.16f), Motion.snappy(), label = "ask-key-edge")
    Box(
        Modifier.size(20.dp).clip(key).background(fill).border(1.dp, edge, key),
        contentAlignment = Alignment.Center,
    ) {
        Words(
            "$n", IosFont.caption2.copy(fontWeight = FontWeight.Medium, fontFeatureSettings = "tnum"),
            if (picked) Theme.Surface.background else Theme.Text.secondary,
        )
    }
}

/** The answer in the person's own words, numbered after the options. */
@Composable
private fun LeadOwnWords(
    q: LeadAsk.Question, number: Int, text: String, enabled: Boolean, field: FocusRequester, plain: Boolean,
    onChange: (String) -> Unit, onReturn: () -> Unit,
) {
    val fill by animateColorAsState(askFill(text.isNotBlank(), plain), Motion.snappy(), label = "lead-own")
    Row(
        Modifier.fillMaxWidth()
            .pressable(enabled = enabled, scale = 1f, dim = 1f) { field.requestFocus() }
            .clip(if (plain) plainRow else askRow).background(fill)
            .padding(horizontal = if (plain) 10.dp else 12.dp, vertical = 10.dp),
        horizontalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        if (q.multi) Box(Modifier.size(18.dp), contentAlignment = Alignment.Center) { Sym("pencil.line", IosFont.footnote, Theme.Text.tertiary) }
        else LeadAskNumber(number, text.isNotBlank(), plain)
        Box(Modifier.weight(1f)) {
            if (text.isEmpty()) T(LeadL.typeSomething, IosFont.subheadline, Theme.Text.tertiary, maxLines = 1)
            BasicTextField(
                text, onChange,
                Modifier.fillMaxWidth().testTag("leadAskOwn").focusRequester(field)
                    // Return on a hardware keyboard answers; the on-screen
                    // keyboard's breaks the line, as in the composer.
                    .onHardwareReturn(onReturn),
                enabled = enabled,
                textStyle = IosFont.subheadline.copy(color = Theme.Text.primary),
                cursorBrush = SolidColor(Theme.accent),
                singleLine = q.secret,
                maxLines = if (q.secret) 1 else 6,
                visualTransformation = if (q.secret) PasswordVisualTransformation() else VisualTransformation.None,
                keyboardOptions = if (q.secret) KeyboardOptions(keyboardType = KeyboardType.Password, imeAction = ImeAction.Done)
                else KeyboardOptions(capitalization = KeyboardCapitalization.Sentences),
                keyboardActions = KeyboardActions(onDone = { onReturn() }),
            )
        }
    }
}

internal fun Modifier.onHardwareReturn(go: () -> Unit) = onPreviewKeyEvent { e ->
    if (e.key != Key.Enter && e.key != Key.NumPadEnter) return@onPreviewKeyEvent false
    if (!e.isFromHardwareKeyboard || e.isCtrlPressed || e.isAltPressed || e.isMetaPressed || e.isShiftPressed) return@onPreviewKeyEvent false
    if (e.type == KeyEventType.KeyDown) go()
    true
}

/** Deny, the grant for the chat, Allow: as on the chat's own card. */
@Composable
private fun LeadApproval(options: List<LeadAsk.Option>, sending: Int?, enabled: Boolean, danger: Boolean, onPick: (Int) -> Unit) {
    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        for (kind in listOf(LeadAsk.Kind.Deny, LeadAsk.Kind.AllowAlways, LeadAsk.Kind.AllowOnce)) {
            val j = options.indexOfFirst { it.kind == kind }
            if (j < 0) continue
            val filled = kind == LeadAsk.Kind.AllowOnce
            val ink = if (filled) Theme.Surface.background else Theme.Text.primary
            val fill = if (!filled) Theme.Text.primary.copy(alpha = 0.08f) else if (danger) Theme.Text.destructive else Theme.Text.primary
            Box(
                Modifier.weight(1f).height(38.dp)
                    .pressable(enabled = enabled && sending == null) { onPick(j + 1) }
                    .clip(CircleShape).background(fill),
                contentAlignment = Alignment.Center,
            ) {
                if (sending == j + 1) Spinner(SpinnerSize.mini, ink)
                else Words(options[j].title, IosFont.subheadline.semibold, ink, maxLines = 1)
            }
        }
    }
}
