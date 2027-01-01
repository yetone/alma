// Ctrl+K (iOS ChatPalette, KeyCommands.swift): jump to any chat or start
// one, from the keyboard. A field over a short list; Up/Down pick, Enter
// opens, Esc closes.

package me.yetone.alma.threads

import me.yetone.alma.design.lift
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.input.key.KeyEventType
import androidx.compose.ui.input.key.key
import androidx.compose.ui.input.key.onPreviewKeyEvent
import androidx.compose.ui.input.key.type
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.unit.dp
import me.yetone.alma.chat.ChatThread
import me.yetone.alma.design.*
import me.yetone.alma.support.L10n

private sealed interface PaletteItem {
    val id: String
    data object NewChat : PaletteItem { override val id = "new" }
    data class Chat(val thread: ChatThread, val shortcut: Int?) : PaletteItem { override val id = thread.id }
}

private fun paletteItems(chats: List<ChatThread>, project: (ChatThread) -> String?, query: String): List<PaletteItem> {
    val q = query.trim()
    if (q.isEmpty()) return listOf(PaletteItem.NewChat) + chats.take(9).mapIndexed { i, t -> PaletteItem.Chat(t, i + 1) }
    val hits = chats.filter { t -> t.displayTitle.contains(q, ignoreCase = true) || (project(t)?.contains(q, ignoreCase = true) ?: false) }
    val new = if (L10n.tr("New Chat").contains(q, ignoreCase = true)) listOf(PaletteItem.NewChat) else emptyList()
    return new + hits.take(12).map { PaletteItem.Chat(it, null) }
}

@Composable
fun ChatPalette(
    chats: List<ChatThread>,
    project: (ChatThread) -> String?,
    onOpen: (String) -> Unit,
    onNewChat: () -> Unit,
    onClose: () -> Unit,
    modifier: Modifier = Modifier,
) {
    var query by remember { mutableStateOf("") }
    var selection by remember { mutableIntStateOf(0) }
    val items = remember(chats, query) { paletteItems(chats, project, query) }
    val field = remember { FocusRequester() }
    val list = rememberLazyListState()
    LaunchedEffect(Unit) { field.requestFocus() }

    fun move(by: Int) {
        val n = items.size
        if (n == 0) return
        selection = (selection + by + n) % n
    }
    fun pick() {
        when (val item = items.getOrNull(selection) ?: return) {
            PaletteItem.NewChat -> onNewChat()
            is PaletteItem.Chat -> onOpen(item.thread.id)
        }
    }
    // The "Recent" title sits over the first chat when nothing is typed.
    val titled = query.isEmpty() && items.getOrNull(1) is PaletteItem.Chat
    LaunchedEffect(selection, items) {
        if (selection !in items.indices) return@LaunchedEffect
        val at = if (titled && selection >= 1) selection + 1 else selection
        val seen = list.layoutInfo.visibleItemsInfo
        val whole = seen.any { it.index == at && it.offset >= list.layoutInfo.viewportStartOffset && it.offset + it.size <= list.layoutInfo.viewportEndOffset }
        if (!whole) list.animateScrollToItem(if (titled && selection == 1) 1 else at)
    }

    val shape = RoundedCornerShape(24.dp)
    Column(
        modifier.widthIn(max = 560.dp).fillMaxWidth()
            .lift(30.dp, shape, ambientColor = Color.Black.copy(alpha = 0.18f), spotColor = Color.Black.copy(alpha = 0.18f))
            .floatingChrome(shape)
            .onPreviewKeyEvent { e ->
                if (e.type != KeyEventType.KeyDown) return@onPreviewKeyEvent false
                when (e.key) {
                    Key.DirectionDown -> { move(1); true }
                    Key.DirectionUp -> { move(-1); true }
                    Key.Escape -> { onClose(); true }
                    Key.Enter, Key.NumPadEnter -> { pick(); true }
                    else -> false
                }
            },
    ) {
        Row(
            Modifier.fillMaxWidth().height(56.dp).padding(horizontal = 18.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Sym("magnifyingglass", IosFont.body.medium, Theme.Text.secondary)
            Box(Modifier.weight(1f)) {
                if (query.isEmpty()) T("Go to a chat", IosFont.title3, Sys.tertiaryLabel, maxLines = 1)
                BasicTextField(
                    query, { query = it; selection = 0 },
                    Modifier.fillMaxWidth().focusRequester(field).testTag("paletteField"),
                    singleLine = true, textStyle = IosFont.title3.copy(color = Theme.Text.primary),
                    cursorBrush = SolidColor(Theme.accent),
                    keyboardOptions = KeyboardOptions(imeAction = ImeAction.Go),
                    keyboardActions = KeyboardActions(onGo = { pick() }),
                )
            }
        }
        ListSeparator(Modifier.alpha(0.6f))
        if (items.isEmpty()) {
            Box(Modifier.fillMaxWidth().padding(vertical = 22.dp), contentAlignment = Alignment.Center) {
                T("No chats match", IosFont.subheadline, Theme.Text.secondary)
            }
        } else {
            LazyColumn(
                Modifier.heightIn(max = 420.dp).fillMaxWidth(),
                state = list,
                contentPadding = PaddingValues(8.dp),
                verticalArrangement = Arrangement.spacedBy(2.dp),
            ) {
                itemsIndexed(items, key = { _, it -> it.id }) { i, item ->
                    Column {
                        if (i == 1 && titled) {
                            T("Recent", IosFont.footnote.semibold, Theme.Text.secondary, maxLines = 1,
                                modifier = Modifier.padding(start = 12.dp, end = 12.dp, top = 10.dp, bottom = 4.dp))
                        }
                        PaletteRow(item, i == selection, project) { selection = i; pick() }
                    }
                }
            }
        }
    }
}

@Composable
private fun PaletteRow(item: PaletteItem, selected: Boolean, project: (ChatThread) -> String?, onClick: () -> Unit) {
    Row(
        Modifier.fillMaxWidth()
            .then(if (selected) Modifier.background(Theme.Surface.composer, RoundedCornerShape(12.dp)) else Modifier)
            .clickable(remember { MutableInteractionSource() }, null, onClick = onClick)
            .semantics { this.selected = selected }
            .testTag("paletteRow-${item.id}")
            .padding(horizontal = 12.dp, vertical = 9.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        when (item) {
            PaletteItem.NewChat -> {
                Box(Modifier.width(22.dp), contentAlignment = Alignment.Center) { Sym("square.and.pencil", 16.dp, Theme.accent) }
                Box(Modifier.weight(1f)) { T("New Chat", IosFont.body.medium, Theme.Text.primary, maxLines = 1) }
                KeyHint("Ctrl+N")
            }
            is PaletteItem.Chat -> {
                val t = item.thread
                Box(Modifier.width(22.dp), contentAlignment = Alignment.Center) {
                    Sym(if (t.isGenerating) "ellipsis.bubble" else "bubble.left", 15.dp, if (t.isGenerating) Theme.accent else Theme.Text.secondary)
                }
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(1.dp)) {
                    T(t.displayTitle, IosFont.body, Theme.Text.primary, maxLines = 1, verbatim = true)
                    project(t)?.let { T(it, IosFont.footnote, Theme.Text.secondary, maxLines = 1) }
                }
                item.shortcut?.let { KeyHint("Ctrl+$it") }
            }
        }
    }
}

/** A key's name, set quiet on the right of a row. */
@Composable
private fun KeyHint(keys: String) {
    Spacer(Modifier.width(8.dp))
    T(keys, IosFont.subheadline.copy(fontFeatureSettings = "tnum"), Theme.Text.tertiary, maxLines = 1)
}
