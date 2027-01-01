// The Mac's lock screen, from the phone: while the computer sits behind
// it, a card over the picture takes its login password and unlocks it,
// as remote-desktop apps do. Remembered (sealed in this phone's Keystore)
// it is typed for you the next time the phone finds the computer locked.

package me.yetone.alma.artifacts

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.Crossfade
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import me.yetone.alma.support.Haptics
import me.yetone.alma.design.IosFont
import me.yetone.alma.design.IosToggle
import me.yetone.alma.design.Motion
import me.yetone.alma.design.Spinner
import me.yetone.alma.design.Sym
import me.yetone.alma.design.Sys
import me.yetone.alma.design.T
import me.yetone.alma.design.Theme
import me.yetone.alma.design.floatingChrome
import me.yetone.alma.design.pressable
import me.yetone.alma.design.semibold
import me.yetone.alma.design.medium

@Composable
internal fun ScreenUnlockOverlay(live: ScreenLiveModel, modifier: Modifier = Modifier) {
    AnimatedVisibility(
        visible = live.locked && live.connected,
        modifier = modifier,
        enter = fadeIn(Motion.snappy()) + slideInVertically(Motion.snappy()) { it / 3 },
        exit = fadeOut(Motion.snappy()) + slideOutVertically(Motion.snappy()) { it / 3 },
    ) {
        ScreenUnlockCard(live)
    }
}

/**
 * Windows behind its lock screen, over the last picture: no app can see or
 * type into it, so the card says where to unlock it instead of taking a
 * password, and goes away by itself when the picture comes back.
 */
@Composable
internal fun ScreenUnlockAtComputerOverlay(live: ScreenLiveModel, modifier: Modifier = Modifier) {
    AnimatedVisibility(
        visible = live.unlockAtComputer && !live.locked && live.connected && live.hasPicture,
        modifier = modifier,
        enter = fadeIn(Motion.snappy()) + slideInVertically(Motion.snappy()) { it / 3 },
        exit = fadeOut(Motion.snappy()) + slideOutVertically(Motion.snappy()) { it / 3 },
    ) {
        Row(
            Modifier
                .padding(horizontal = Theme.Spacing.gutter)
                .padding(bottom = 12.dp)
                .widthIn(max = 440.dp)
                .fillMaxWidth()
                .floatingChrome(RoundedCornerShape(18.dp))
                .padding(16.dp),
            horizontalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Box(Modifier.size(20.dp), contentAlignment = Alignment.Center) {
                Sym("lock.fill", IosFont.subheadline.semibold, Theme.accent)
            }
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                T("The computer is locked", IosFont.subheadline.semibold, Theme.Text.primary)
                T(live.unlockHint, IosFont.footnote, Theme.Text.secondary)
            }
        }
    }
}

@Composable
private fun ScreenUnlockCard(live: ScreenLiveModel) {
    var password by remember { mutableStateOf("") }
    var remember by remember { mutableStateOf(true) }
    val focus = LocalFocusManager.current
    val state = live.unlockState
    val unlocking = state == ScreenUnlockState.Unlocking
    val failure = (state as? ScreenUnlockState.Failed)?.message

    LaunchedEffect(state) { if (state is ScreenUnlockState.Failed) password = "" }

    fun submit() {
        if (password.isEmpty() || unlocking) return
        Haptics.impact()
        focus.clearFocus()
        live.unlock(password, remember)
    }

    Column(
        Modifier
            .padding(horizontal = Theme.Spacing.gutter)
            .padding(bottom = 12.dp)
            .widthIn(max = 440.dp)
            .fillMaxWidth()
            .floatingChrome(RoundedCornerShape(18.dp))
            .padding(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            Box(Modifier.size(20.dp), contentAlignment = Alignment.Center) {
                Sym("lock.fill", IosFont.subheadline.semibold, Theme.accent)
            }
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                T("The computer is locked", IosFont.subheadline.semibold, Theme.Text.primary)
                Crossfade(targetState = failure ?: if (unlocking) "Unlocking…" else "Enter its login password to unlock it.", animationSpec = Motion.snappy(), label = "unlock") { text ->
                    T(text, IosFont.footnote, if (failure != null) Theme.Text.destructive else Theme.Text.secondary)
                }
            }
        }
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Box(
                Modifier.weight(1f).height(40.dp)
                    .clip(RoundedCornerShape(10.dp))
                    .background(Theme.Surface.composer)
                    .padding(horizontal = 12.dp),
                contentAlignment = Alignment.CenterStart,
            ) {
                if (password.isEmpty()) T("Login password", IosFont.body, Sys.tertiaryLabel, maxLines = 1)
                BasicTextField(
                    password, { password = it }, Modifier.fillMaxWidth(),
                    enabled = !unlocking,
                    singleLine = true,
                    textStyle = IosFont.body.copy(color = Theme.Text.primary),
                    cursorBrush = SolidColor(Theme.accent),
                    visualTransformation = PasswordVisualTransformation(),
                    keyboardOptions = KeyboardOptions(
                        capitalization = KeyboardCapitalization.None,
                        autoCorrectEnabled = false,
                        keyboardType = KeyboardType.Password,
                        imeAction = ImeAction.Go,
                    ),
                    keyboardActions = KeyboardActions(onGo = { submit() }),
                )
            }
            Box(
                Modifier.size(40.dp).clip(CircleShape).background(Theme.accent)
                    .alpha(if (password.isEmpty() && !unlocking) 0.45f else 1f)
                    .pressable(enabled = password.isNotEmpty() && !unlocking) { submit() }
                    .semanticsLabel("Unlock"),
                contentAlignment = Alignment.Center,
            ) {
                if (unlocking) Spinner(18.dp, Theme.Palette.primaryForeground)
                else Sym("arrow.right", IosFont.subheadline.semibold, Theme.Palette.primaryForeground)
            }
        }
        Row(
            Modifier.fillMaxWidth().clickable(remember { MutableInteractionSource() }, null) { remember = !remember },
            verticalAlignment = Alignment.CenterVertically,
        ) {
            T("Remember on this phone", IosFont.footnote, Theme.Text.secondary, modifier = Modifier.weight(1f))
            IosToggle(remember, { remember = it })
        }
    }
}

