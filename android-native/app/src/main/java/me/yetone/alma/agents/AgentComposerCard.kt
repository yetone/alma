package me.yetone.alma.agents

import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.preferKeepClear
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import me.yetone.alma.chat.ComposerBar
import me.yetone.alma.chat.ComposerBarLayout
import me.yetone.alma.chat.ComposerTools
import me.yetone.alma.chat.christmasPile
import me.yetone.alma.design.*
import me.yetone.alma.design.Ambient
import me.yetone.alma.design.ambientSwing
import me.yetone.alma.design.rememberAmbient
import me.yetone.alma.personal.personalGlass

// An agent's composer, the same card Alma's own conversations have: the
// field on top at full width, the tools and send in a row under it. The
// loose +, brain, field and send it had squeezed the words into a narrow
// column between them (Discord: 许浩然).

/** The card. Its children are the field first, then the tools' row
 *  (`ComposerBar`'s layout ids say which side each is on). A tap on the
 *  card itself is a tap on the field. */
@Composable
internal fun AgentComposerCard(
    onTap: () -> Unit,
    modifier: Modifier = Modifier,
    /** Someone in the chat said Merry Christmas. */
    greeted: () -> Boolean = { false },
    content: @Composable () -> Unit,
) {
    ComposerBar(
        true,
        modifier.fillMaxWidth().padding(horizontal = Theme.Spacing.gutter)
            // Android moves a computer's Picture in Picture off it.
            .preferKeepClear()
            .christmasPile(ComposerBarLayout.cardRadius, greeted)
            .personalGlass(RoundedCornerShape(ComposerBarLayout.cardRadius))
            .clickable(interactionSource = remember { MutableInteractionSource() }, indication = null, onClick = onTap)
            .padding(8.dp),
        content,
    )
}

/** Where the words sit in the card. */
internal fun Modifier.agentCardField(end: androidx.compose.ui.unit.Dp = 0.dp): Modifier =
    padding(start = 12.dp, end = 4.dp + end, top = 7.dp, bottom = 7.dp)

/** The card's +. */
@Composable
internal fun AgentAttachButton(menu: MenuToggle, enabled: Boolean = true) {
    Box(
        Modifier.size(ComposerTools.size).pressable(enabled = enabled) { menu.toggle() }
            .semantics { contentDescription = "Attach" },
        contentAlignment = Alignment.Center,
    ) { Sym("plus", sysFont(18), if (enabled) Theme.Personal.ink else Theme.Personal.ink.copy(alpha = 0.35f)) }
}

/** The card's send: always filled, dimmed while there is nothing to send,
 *  breathing while a message is on its way. */
@Composable
internal fun AgentSendButton(canSend: Boolean, sending: Boolean, onSend: () -> Unit) {
    val at = rememberAmbient(Ambient.Fade, running = sending)
    Box(
        Modifier.size(ComposerTools.sendSize).clip(CircleShape)
            .background(Theme.Personal.primary.copy(alpha = if (canSend || sending) 1f else 0.35f))
            .pressable(enabled = canSend, onClick = onSend)
            .semantics { contentDescription = "Send" },
        contentAlignment = Alignment.Center,
    ) {
        Sym("arrow.up.bold", sysFont(15, FontWeight.Bold), Theme.Personal.onPrimary, Modifier.graphicsLayer { alpha = 1f - 0.6f * FastOutSlowInEasing.transform(ambientSwing(at.longValue, 700)) })
    }
}
