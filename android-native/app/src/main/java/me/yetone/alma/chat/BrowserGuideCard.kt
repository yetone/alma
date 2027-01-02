// The guide under a turn that needed the user's browser: what will happen,
// in a picture, then the button that opens the extension in the Chrome Web
// Store on the computer, or the steps by hand, with the computer's screen a
// tap away for what takes a hand there. It sees by itself when the extension
// connects, and lets the chat go on. Mirrors iOS's BrowserGuideCard.swift.

package me.yetone.alma.chat

import androidx.compose.animation.animateContentSize
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.layout.Layout
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import kotlinx.coroutines.launch
import me.yetone.alma.app.LocalApp
import me.yetone.alma.design.IosFont
import me.yetone.alma.design.LocalReduceMotion
import me.yetone.alma.design.Motion
import me.yetone.alma.design.Spinner
import me.yetone.alma.design.SpinnerSize
import me.yetone.alma.design.Sym
import me.yetone.alma.design.T
import me.yetone.alma.design.Theme
import me.yetone.alma.design.pressable
import me.yetone.alma.support.Haptics
import me.yetone.alma.support.L10n

private val cardShape = RoundedCornerShape(16.dp)
private val capsule = RoundedCornerShape(50)

/** Where a step's words begin, past its dot. */
private val stepInset = 32.dp

@Composable
fun BrowserGuideCard(guide: BrowserGuideModel, model: ThreadModel, openScreen: () -> Unit, modifier: Modifier = Modifier) {
    val owner = LocalLifecycleOwner.current
    LaunchedEffect(guide, owner) { owner.repeatOnLifecycle(Lifecycle.State.RESUMED) { guide.watch() } }
    val state = guide.state
    val connected = remember(guide) { intArrayOf(guide.connectedHere) }
    LaunchedEffect(guide.connectedHere) {
        if (guide.connectedHere > connected[0]) Haptics.notify(Haptics.Notify.Success)
        connected[0] = guide.connectedHere
    }
    if (!guide.settled) return

    val reduce = LocalReduceMotion.current
    val shown = remember(guide) { Animatable(if (guide.entered) 1f else 0f) }
    LaunchedEffect(guide) {
        guide.entered = true
        shown.animateTo(1f, Motion.easeOut(260))
    }
    Column(
        modifier
            .graphicsLayer {
                alpha = shown.value
                translationY = if (reduce) 0f else (1f - shown.value) * 6.dp.toPx()
            }
            .widthIn(max = 468.dp)
            .fillMaxWidth()
            .clip(cardShape)
            .background(Theme.Palette.card)
            .border(0.5.dp, Theme.Palette.border, cardShape)
            .testTag("browserGuideCard"),
    ) {
        BrowserGuidePicture(live = state == BrowserGuide.Need.Ready)
        Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 14.dp).then(if (reduce) Modifier else Modifier.animateContentSize(Motion.snappySize))) {
            Heading(guide, state)
            if (state == BrowserGuide.Need.Install) {
                if (guide.canHelp && guide.viaStore) Store(guide)
                else if (guide.canHelp) Steps(guide)
                else T("Open this chat in Alma on your computer and add it there.", IosFont.subheadline, Theme.Text.primary, Modifier.padding(top = 12.dp))
            }
            if (guide.opened && guide.canHelp && state != BrowserGuide.Need.Ready) {
                val inset = if (state == BrowserGuide.Need.Install && !guide.viaStore) stepInset else 0.dp
                if (state == BrowserGuide.Need.Install && guide.otherWay != null) Waiting(guide, Modifier.padding(top = 14.dp, start = inset))
                // What is left takes a hand on the computer; this is one.
                GuideButton(
                    "Control the computer from here", filled = false, icon = "display", tag = "browserGuideScreen",
                    modifier = Modifier.padding(top = 14.dp, start = inset),
                    onClick = openScreen,
                )
            }
            val folder = guide.status?.folderError?.takeIf { state == BrowserGuide.Need.Install && guide.canHelp && it.isNotEmpty() }
            (guide.failure ?: folder)?.let { T(it, IosFont.footnote, Theme.Text.destructive, Modifier.padding(top = 10.dp)) }
        }
        Hairline()
        Footer(guide, model, state)
    }
}

@Composable
private fun Hairline() = Box(Modifier.fillMaxWidth().height(0.5.dp).background(Theme.P.line2.value))

// MARK: words

@Composable
private fun Heading(guide: BrowserGuideModel, state: BrowserGuide.Need) {
    val name = guide.browserName ?: L10n.tr("your browser")
    val title = when (state) {
        BrowserGuide.Need.Install -> "Let Alma use your browser"
        BrowserGuide.Need.Away -> "Open $name to go on"
        BrowserGuide.Need.Outdated -> "Reload the extension once"
        BrowserGuide.Need.Ready -> "Connected to $name"
    }
    val text = when (state) {
        BrowserGuide.Need.Install -> "Add its extension on your computer, once. Alma works in a tab group of its own and leaves your tabs alone."
        BrowserGuide.Need.Away -> "Alma's extension is in it and connects by itself."
        BrowserGuide.Need.Outdated -> "Press the reload button on Alma's card. After that it updates by itself."
        BrowserGuide.Need.Ready -> null
    }
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        if (state == BrowserGuide.Need.Ready) GuideDot(null)
        T(title, IosFont.callout.copy(fontWeight = FontWeight.SemiBold), Theme.Text.primary)
    }
    if (text != null) T(text, IosFont.footnote, Theme.Text.secondary, Modifier.padding(top = 3.dp))
}

// MARK: the store

@Composable
private fun Store(guide: BrowserGuideModel) {
    if (guide.noBrowser) {
        T("Get Chrome on your computer, or another browser built on it", IosFont.subheadline, Theme.Text.primary, Modifier.padding(top = 12.dp))
    } else if (guide.browsers.size > 1) {
        Picker(guide, Modifier.padding(top = 12.dp))
    }
}

/** What is left once the page is open there. */
@Composable
private fun Waiting(guide: BrowserGuideModel, modifier: Modifier) {
    Row(modifier, verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Spinner(SpinnerSize.mini, Theme.Text.secondary)
        T(if (guide.viaStore) "Add Alma Browser on the page that opened on your computer" else "Waiting for the extension…", IosFont.subheadline, Theme.Text.primary)
    }
}

// MARK: steps

@Composable
private fun Steps(guide: BrowserGuideModel) {
    Column(Modifier.padding(top = 14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
        if (guide.noBrowser) {
            Step(1, "Get Chrome on your computer, or another browser built on it")
        } else {
            val page = guide.browser?.page
            if (page != null) {
                // The address stays in one piece, so the button goes under it.
                Step(1, "Paste $page into the address bar", done = guide.opened)
                Box(Modifier.padding(start = stepInset)) { OpenButton(guide, filled = !guide.opened) }
            } else {
                Step(1, "Open the extensions page", done = guide.opened) { OpenButton(guide, filled = !guide.opened) }
            }
            if (guide.browsers.size > 1) Picker(guide, Modifier.padding(start = stepInset))
        }
        Step(2, "Turn on Developer mode, top right") { SwitchPicture() }
        Step(3, "Drag the floating folder onto that page") {
            Box(Modifier.width(28.dp), contentAlignment = Alignment.Center) { Sym("folder", 17.dp, tint = Theme.Text.secondary) }
        }
    }
}

@Composable
private fun Step(n: Int, label: String, done: Boolean = false, right: @Composable RowScope.() -> Unit = {}) {
    Row(Modifier.fillMaxWidth().heightIn(min = 32.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
        GuideDot(if (done) null else n)
        T(label, IosFont.subheadline, Theme.Text.primary, Modifier.weight(1f))
        right()
    }
}

@Composable
private fun Picker(guide: BrowserGuideModel, modifier: Modifier = Modifier) {
    Row(
        modifier.horizontalScroll(rememberScrollState()),
        horizontalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        for (b in guide.browsers) {
            val on = b.id == guide.browser?.id
            Box(
                Modifier
                    .height(30.dp).clip(capsule)
                    .background(if (on) Theme.Text.primary.copy(alpha = 0.08f) else Color.Transparent)
                    .then(if (on) Modifier else Modifier.border(0.5.dp, Theme.Palette.border, capsule))
                    .pressable { Haptics.selection(); guide.pick(b.id) }
                    .semantics { selected = on }
                    .padding(horizontal = 11.dp),
                contentAlignment = Alignment.Center,
            ) {
                T(b.name, IosFont.footnote.copy(fontWeight = if (on) FontWeight.SemiBold else FontWeight.Normal), if (on) Theme.Text.primary else Theme.Text.secondary, maxLines = 1)
            }
        }
    }
}

/** Developer mode's switch, on. */
@Composable
private fun SwitchPicture() {
    Box(Modifier.size(28.dp, 16.dp).background(Theme.Text.primary, capsule).padding(end = 2.dp), contentAlignment = Alignment.CenterEnd) {
        Box(Modifier.size(12.dp).background(Theme.Palette.card, CircleShape))
    }
}

// MARK: buttons

@Composable
private fun OpenButton(guide: BrowserGuideModel, filled: Boolean) {
    val app = LocalApp.current
    val b = guide.browser ?: return
    GuideButton(if (b.page == null) "Open in ${b.name}" else "Copy and Open ${b.name}", filled, tag = "browserGuideOpen", busy = guide.pressing) {
        app?.scope?.launch { if (!guide.openExtensions()) Haptics.notify(Haptics.Notify.Error) }
    }
}

@Composable
private fun AddButton(guide: BrowserGuideModel) {
    val app = LocalApp.current
    val b = guide.browser ?: return
    GuideButton("Add to ${b.name}", filled = !guide.opened, tag = "browserGuideAdd", busy = guide.pressing) {
        app?.scope?.launch { if (!guide.openStore()) Haptics.notify(Haptics.Notify.Error) }
    }
}

@Composable
private fun GuideButton(title: String, filled: Boolean, modifier: Modifier = Modifier, icon: String? = null, tag: String, busy: Boolean = false, onClick: () -> Unit) {
    val ink = if (filled) Theme.Palette.background else Theme.Text.primary
    Row(
        modifier
            .height(32.dp).clip(capsule)
            .background(if (filled) Theme.Text.primary else Color.Transparent)
            .then(if (filled) Modifier else Modifier.border(1.dp, Theme.Palette.border, capsule))
            .pressable(enabled = !busy) { Haptics.impact(Haptics.Impact.Light); onClick() }
            .graphicsLayer { alpha = if (busy) 0.5f else 1f }
            .testTag(tag)
            .padding(horizontal = 13.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        if (icon != null) Sym(icon, IosFont.footnote, tint = ink)
        T(title, IosFont.footnote.copy(fontWeight = FontWeight.SemiBold), ink, maxLines = 1)
    }
}

@Composable
private fun QuietButton(title: String, tag: String, onClick: () -> Unit) {
    Box(Modifier.height(36.dp).pressable { Haptics.selection(); onClick() }.testTag(tag), contentAlignment = Alignment.Center) {
        T(title, IosFont.subheadline, Theme.Text.secondary, maxLines = 1)
    }
}

@Composable
private fun Footer(guide: BrowserGuideModel, model: ThreadModel, state: BrowserGuide.Need) {
    val app = LocalApp.current
    Ends(
        Modifier.fillMaxWidth().heightIn(min = 48.dp).padding(horizontal = 16.dp, vertical = 6.dp),
        left = {
            val other = guide.otherWay
            if (state == BrowserGuide.Need.Away && guide.canHelp) {
                QuietButton("Add It Again", "browserGuideAgain") { guide.addAgain() }
            } else if (state == BrowserGuide.Need.Install && guide.canHelp && other != null) {
                QuietButton(if (other == BrowserGuideModel.Way.Store) "Web Store" else "Add by Hand", "browserGuideOtherWay") { guide.turn(other) }
            } else if (state != BrowserGuide.Need.Ready && (state != BrowserGuide.Need.Outdated || guide.opened || !guide.canHelp)) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(7.dp)) {
                    Spinner(SpinnerSize.mini, Theme.Text.secondary)
                    T("Waiting for the extension…", IosFont.footnote, Theme.Text.secondary, maxLines = 1)
                }
            }
        },
        right = {
            QuietButton("Not Now", "browserGuideNotNow") { app?.scope?.launch { guide.close() } }
            if (state == BrowserGuide.Need.Ready && !model.isGenerating) {
                GuideButton("Continue", filled = true, tag = "browserGuideContinue") {
                    app?.scope?.launch { model.send(L10n.tr("The browser extension is connected now. Please go on."), emptyList()) }
                }
            } else if (state == BrowserGuide.Need.Away && guide.canHelp && guide.browser != null) {
                GuideButton("Open", filled = true, tag = "browserGuideStart", busy = guide.pressing) {
                    app?.scope?.launch { if (!guide.openBrowser()) Haptics.notify(Haptics.Notify.Error) }
                }
            } else if (state == BrowserGuide.Need.Outdated && guide.canHelp) {
                OpenButton(guide, filled = !guide.opened)
            } else if (state == BrowserGuide.Need.Install && guide.canHelp && guide.viaStore) {
                AddButton(guide)
            }
        },
    )
}

/** One thing at each end of a line, or the right one under the left where
 *  the line is too short for both. */
@Composable
private fun Ends(modifier: Modifier, left: @Composable () -> Unit, right: @Composable () -> Unit) {
    Layout(
        content = {
            Box { left() }
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(14.dp)) { right() }
        },
        modifier = modifier,
    ) { parts, c ->
        val loose = c.copy(minWidth = 0, minHeight = 0)
        val (l, r) = parts.map { it.measure(loose) }
        val oneLine = l.width == 0 || l.width + 14.dp.roundToPx() + r.width <= c.maxWidth
        val top = 6.dp.roundToPx()
        val h = maxOf(c.minHeight, if (oneLine) maxOf(l.height, r.height) else top + l.height + 4.dp.roundToPx() + r.height)
        layout(c.maxWidth, h) {
            if (oneLine) {
                l.placeRelative(0, (h - l.height) / 2)
                r.placeRelative(c.maxWidth - r.width, (h - r.height) / 2)
            } else {
                l.placeRelative(0, top)
                r.placeRelative(c.maxWidth - r.width, h - r.height)
            }
        }
    }
}

/** A step's number, or its check once done. */
@Composable
private fun GuideDot(number: Int?) {
    if (number != null) {
        Box(Modifier.size(22.dp).border(1.dp, Theme.Palette.border, CircleShape), contentAlignment = Alignment.Center) {
            T("$number", IosFont.caption.copy(fontWeight = FontWeight.Medium), Theme.Text.secondary, maxLines = 1)
        }
    } else {
        val done = L10n.tr("Done")
        Box(Modifier.size(22.dp).background(Theme.Text.primary, CircleShape).semantics { contentDescription = done }, contentAlignment = Alignment.Center) {
            Sym("checkmark", 11.dp, tint = Theme.Palette.card)
        }
    }
}

// MARK: the picture

/** What will happen, without a word of explanation: the user's own tab stays
 *  in front, Alma's sit in a group behind it. The group is a sketch until
 *  the extension is there. */
@Composable
private fun BrowserGuidePicture(live: Boolean) {
    val ink = Theme.Text.primary
    val group = animateFloatAsState(if (live) 1f else 0.42f, Motion.easeOut(280), label = "guideGroup")
    val window = RoundedCornerShape(topStart = 10.dp, topEnd = 10.dp)
    Column(Modifier.fillMaxWidth().clearAndSetSemantics {}) {
        Box(Modifier.fillMaxWidth().height(96.dp).background(Theme.Palette.muted.copy(alpha = 0.5f)).padding(horizontal = 20.dp), contentAlignment = Alignment.BottomCenter) {
            Column(Modifier.widthIn(max = 316.dp).fillMaxWidth().height(76.dp).clip(window).background(Theme.Palette.card).border(0.5.dp, Theme.Palette.border, window)) {
                Row(Modifier.fillMaxWidth().height(29.dp).background(Theme.Palette.muted).padding(horizontal = 10.dp), verticalAlignment = Alignment.Bottom) {
                    Row(Modifier.padding(end = 10.dp, bottom = 9.dp), horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                        repeat(3) { Dot(5.5.dp, ink.copy(alpha = 0.16f)) }
                    }
                    Row(
                        Modifier.height(23.dp).background(Theme.Palette.card, RoundedCornerShape(topStart = 7.dp, topEnd = 7.dp)).padding(start = 9.dp, end = 11.dp),
                        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        Dot(8.dp, ink.copy(alpha = 0.28f))
                        T("Your tab", small(10.5f), ink, maxLines = 1)
                    }
                    Row(
                        Modifier.padding(start = 10.dp).height(23.dp).graphicsLayer { alpha = group.value },
                        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(5.dp),
                    ) {
                        T(
                            "Alma", small(9.5f).copy(fontWeight = FontWeight.SemiBold), Theme.Palette.card,
                            Modifier.background(ink, RoundedCornerShape(5.dp)).padding(horizontal = 6.dp, vertical = 2.dp), maxLines = 1,
                        )
                        repeat(2) { GroupTab(ink) }
                    }
                }
                Column(Modifier.padding(start = 16.dp, top = 12.dp), verticalArrangement = Arrangement.spacedBy(7.dp)) {
                    Bar(118.dp, 5.dp, ink.copy(alpha = 0.16f))
                    Bar(226.dp, 4.dp, ink.copy(alpha = 0.08f))
                    Bar(184.dp, 4.dp, ink.copy(alpha = 0.08f))
                }
            }
        }
        Hairline()
    }
}

/** The picture's words don't grow with the reader's text size, as they are part of it. */
@Composable
private fun small(size: Float): TextStyle {
    val scale = androidx.compose.ui.platform.LocalDensity.current.fontScale
    return IosFont.caption2.copy(fontSize = (size / scale).sp, lineHeight = ((size + 3) / scale).sp)
}

@Composable
private fun Dot(size: Dp, color: Color) = Box(Modifier.size(size).background(color, CircleShape))

@Composable
private fun Bar(width: Dp, height: Dp, color: Color) = Box(Modifier.size(width, height).background(color, capsule))

@Composable
private fun GroupTab(ink: Color) {
    Column(Modifier.size(46.dp, 17.dp)) {
        Row(Modifier.height(14.dp).padding(horizontal = 4.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(5.dp)) {
            Dot(6.dp, ink.copy(alpha = 0.25f))
            Box(Modifier.weight(1f).height(3.dp).background(ink.copy(alpha = 0.16f), capsule))
        }
        Spacer(Modifier.weight(1f))
        Bar(46.dp, 1.5.dp, ink.copy(alpha = 0.75f))
    }
}
