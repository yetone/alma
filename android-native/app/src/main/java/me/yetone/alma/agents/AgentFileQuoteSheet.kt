// Picking a passage of a file in an agent's folder for the agent's
// composer (AgentFileQuote): the file as it is on disk, so the lines a
// selection covers are the file's own. The menu over a selection opens
// with Quote and Add as Reference, then the system's own (Copy, Translate,
// Share…), as the desktop's dock opens its popup with them.
// Port of Agents/FileQuoteSheet.swift; a page pushed in the Files sheet.

package me.yetone.alma.agents

import android.graphics.Typeface
import android.util.TypedValue
import android.widget.TextView
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import me.yetone.alma.chat.KeepSelection
import me.yetone.alma.chat.SelectableScrollText
import me.yetone.alma.design.IosFont
import me.yetone.alma.design.LocalNav
import me.yetone.alma.design.NavBar
import me.yetone.alma.design.NavCircleButton
import me.yetone.alma.design.NavTitle
import me.yetone.alma.design.Sym
import me.yetone.alma.design.Sys
import me.yetone.alma.design.T
import me.yetone.alma.design.Theme
import me.yetone.alma.design.pressable
import me.yetone.alma.support.L10n
import me.yetone.alma.support.Haptics

private const val FILE_QUOTE_ID = 0x51A1
private const val FILE_REFERENCE_ID = 0x51A2

/** [text] of [path], selectable; [onPick] takes a passage for the composer. */
@Composable
internal fun AgentFileQuotePage(path: String, text: String, onPick: (AgentFileQuote) -> Unit) {
    val nav = LocalNav.current
    var sel by remember(text) { mutableStateOf(0 to 0) }
    val picked = remember(sel, text) {
        val (a, b) = sel
        if (a < b && b <= text.length) text.substring(a, b).trim() else ""
    }
    val pick: (AgentFileQuote.Kind) -> Unit = pick@{ kind ->
        val (a, b) = sel
        val passage = if (a < b && b <= text.length) text.substring(a, b).trim() else ""
        if (passage.isEmpty()) return@pick
        val (start, end) = AgentFileQuote.lines(text, a, b)
        Haptics.selection()
        onPick(AgentFileQuote(kind, path, start, end, passage))
    }
    Column(Modifier.fillMaxSize().background(Theme.Surface.background)) {
        NavBar(
            title = { NavTitle(path.substringAfterLast('/'), verbatim = true) },
            leading = { if (nav != null) NavCircleButton("chevron.left", "Back") { nav.pop() } },
        )
        FileSelectableText(text, Modifier.fillMaxWidth().weight(1f), onSelection = { a, b -> sel = a to b }, onPick = pick)
        Row(
            Modifier.fillMaxWidth().navigationBarsPadding().padding(horizontal = Theme.Spacing.gutter, vertical = 8.dp),
            horizontalArrangement = Arrangement.spacedBy(10.dp, Alignment.CenterHorizontally),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            if (picked.isEmpty()) {
                Box(Modifier.padding(vertical = 11.dp)) { T("Select a passage", IosFont.body, Sys.secondaryLabel) }
            } else {
                PickButton("paperclip", "Add as Reference", "fileQuote.reference") { pick(AgentFileQuote.Kind.Reference) }
                PickButton("text.quote", "Quote", "fileQuote.quote") { pick(AgentFileQuote.Kind.Quote) }
            }
        }
    }
}

@Composable
private fun PickButton(symbol: String, label: String, tag: String, onClick: () -> Unit) {
    Row(
        Modifier
            .testTag(tag)
            .clip(RoundedCornerShape(50))
            .background(Sys.fill)
            .pressable { onClick() }
            .padding(horizontal = 18.dp, vertical = 11.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        Sym(symbol, 17.dp, Theme.accent)
        T(label, IosFont.body, Theme.accent)
    }
}

@Composable
private fun FileSelectableText(text: String, modifier: Modifier, onSelection: (Int, Int) -> Unit, onPick: (AgentFileQuote.Kind) -> Unit) {
    val label = Sys.label.toArgb()
    val currentSelection by rememberUpdatedState(onSelection)
    val currentPick by rememberUpdatedState(onPick)
    AndroidView(
        factory = { ctx ->
            val view = object : SelectableScrollText(ctx) {
                override fun onSelectionChanged(selStart: Int, selEnd: Int) {
                    super.onSelectionChanged(selStart, selEnd)
                    currentSelection(minOf(selStart, selEnd).coerceAtLeast(0), maxOf(selStart, selEnd).coerceAtLeast(0))
                }
            }
            view.apply {
                // Over a selection: the system's Copy, then Quote and Add as
                // Reference, then the rest of the system's own.
                customSelectionActionModeCallback = object : android.view.ActionMode.Callback {
                    override fun onCreateActionMode(mode: android.view.ActionMode, menu: android.view.Menu): Boolean {
                        menu.add(android.view.Menu.NONE, FILE_QUOTE_ID, me.yetone.alma.chat.AFTER_COPY, L10n.tr("Quote"))
                        menu.add(android.view.Menu.NONE, FILE_REFERENCE_ID, me.yetone.alma.chat.AFTER_COPY, L10n.tr("Add as Reference"))
                        return true
                    }
                    override fun onPrepareActionMode(mode: android.view.ActionMode, menu: android.view.Menu) = false
                    override fun onActionItemClicked(mode: android.view.ActionMode, item: android.view.MenuItem): Boolean {
                        val kind = when (item.itemId) {
                            FILE_QUOTE_ID -> AgentFileQuote.Kind.Quote
                            FILE_REFERENCE_ID -> AgentFileQuote.Kind.Reference
                            else -> return false
                        }
                        currentSelection(minOf(selectionStart, selectionEnd).coerceAtLeast(0), maxOf(selectionStart, selectionEnd).coerceAtLeast(0))
                        currentPick(kind)
                        mode.finish()
                        return true
                    }
                    override fun onDestroyActionMode(mode: android.view.ActionMode) {}
                }
                setTextIsSelectable(true)
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 15f)
                typeface = Typeface.MONOSPACE
                val d = ctx.resources.displayMetrics.density
                setPadding((16 * d).toInt(), (12 * d).toInt(), (16 * d).toInt(), (32 * d).toInt())
                setLineSpacing(3 * d, 1f)
                autoLinkMask = 0
                movementMethod = KeepSelection
                contentDescription = "fileQuote.text"
            }
            // A passage selected for a headless run, as a reader would
            // hold it: ALMA_DEV_FILE_QUOTE_SELECT (the UI test's selection).
            me.yetone.alma.support.DevFlags.env("ALMA_DEV_FILE_QUOTE_SELECT")?.takeIf { it.isNotEmpty() }?.let { want ->
                view.postDelayed({
                    val at = view.text.indexOf(want)
                    if (at >= 0) {
                        // As a screen reader selects text: the view engages
                        // its selection mode, so the menu over it comes up.
                        view.requestFocus()
                        view.performAccessibilityAction(
                            android.view.accessibility.AccessibilityNodeInfo.ACTION_SET_SELECTION,
                            android.os.Bundle().apply {
                                putInt(android.view.accessibility.AccessibilityNodeInfo.ACTION_ARGUMENT_SELECTION_START_INT, at)
                                putInt(android.view.accessibility.AccessibilityNodeInfo.ACTION_ARGUMENT_SELECTION_END_INT, at + want.length)
                            },
                        )
                        currentSelection(at, at + want.length)
                    }
                }, 600)
            }
            view
        },
        update = { view ->
            view.setTextColor(label)
            if (view.tag != text) {
                view.tag = text
                view.setText(text, TextView.BufferType.SPANNABLE)
            }
        },
        modifier = modifier,
    )
}
