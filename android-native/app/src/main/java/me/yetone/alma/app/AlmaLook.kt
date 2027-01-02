// What everything Alma draws stands on, in whichever of its windows: the
// theme and its Material roles, text size, motion, the fold, and where links
// go. The app's own window (AlmaActivity) and a computer's screen in a window
// of its own (ScreenWindowActivity) both use it.

package me.yetone.alma.app

import android.graphics.Color as AColor
import android.provider.Settings
import android.view.WindowManager
import androidx.activity.ComponentActivity
import androidx.activity.SystemBarStyle
import androidx.activity.enableEdgeToEdge
import androidx.compose.foundation.LocalIndication
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Typography
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.remember
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.platform.LocalUriHandler
import me.yetone.alma.artifacts.ScreenAwake
import me.yetone.alma.design.AtTextSize
import me.yetone.alma.design.Inter
import me.yetone.alma.design.IosIndication
import me.yetone.alma.design.LocalDark
import me.yetone.alma.design.LocalReduceMotion
import me.yetone.alma.design.PageBars
import me.yetone.alma.design.Theme
import me.yetone.alma.markdown.MarkdownAhead
import me.yetone.alma.support.LocalFold
import me.yetone.alma.support.rememberFold

/** [ground]: the window's own colour, under everything drawn in it. */
@Composable
internal fun AlmaLook(activity: ComponentActivity, app: AppModel, dark: Boolean, ground: Color, content: @Composable () -> Unit) {
    val window = activity.window
    val reduce = remember(activity) {
        runCatching {
            Settings.Global.getFloat(activity.contentResolver, Settings.Global.ANIMATOR_DURATION_SCALE, 1f) == 0f
        }.getOrDefault(false)
    }
    DisposableEffect(activity, dark, ground) {
        val bar = if (dark) SystemBarStyle.dark(AColor.TRANSPARENT)
        else SystemBarStyle.light(AColor.TRANSPARENT, AColor.TRANSPARENT)
        activity.enableEdgeToEdge(bar, bar)
        PageBars.page(window, dark)
        window.decorView.setBackgroundColor(ground.toArgb())
        onDispose {}
    }
    // A computer's screen in view: the phone doesn't dim and lock
    // under it while a build or a log runs with no hand on it.
    val awake = ScreenAwake.held
    DisposableEffect(awake) {
        if (awake) window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        else window.clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        onDispose {}
    }
    val scheme = remember(dark) {
        val base = if (dark) darkColorScheme() else lightColorScheme()
        // Magpie's tokens in every Material role, so no stock M3 tint
        // (lavender containers, tonal elevation) shows through.
        val pop = Theme.P.popover.resolve(dark)
        val pill = Theme.P.muted.resolve(dark)
        base.copy(
            primary = Theme.P.primary.resolve(dark),
            onPrimary = Theme.P.primaryForeground.resolve(dark),
            primaryContainer = pill,
            onPrimaryContainer = Theme.P.foreground.resolve(dark),
            secondary = Theme.P.primary.resolve(dark),
            onSecondary = Theme.P.primaryForeground.resolve(dark),
            secondaryContainer = pill,
            onSecondaryContainer = Theme.P.foreground.resolve(dark),
            tertiary = Theme.P.primary.resolve(dark),
            background = Theme.P.background.resolve(dark),
            surface = Theme.P.background.resolve(dark),
            onBackground = Theme.P.foreground.resolve(dark),
            onSurface = Theme.P.foreground.resolve(dark),
            surfaceVariant = pill,
            onSurfaceVariant = Theme.P.mutedForeground.resolve(dark),
            surfaceTint = Theme.P.background.resolve(dark),
            surfaceBright = pop,
            surfaceDim = Theme.P.grouped.resolve(dark),
            surfaceContainerLowest = pop,
            surfaceContainerLow = pop,
            surfaceContainer = pop,
            surfaceContainerHigh = pop,
            surfaceContainerHighest = pill,
            inverseSurface = Theme.P.foreground.resolve(dark),
            inverseOnSurface = Theme.P.background.resolve(dark),
            outline = Theme.P.border.resolve(dark),
            outlineVariant = Theme.P.line2.resolve(dark),
            error = Theme.P.destructive.resolve(dark),
            scrim = Color.Black,
        )
    }
    val typography = remember {
        Typography().let { t ->
            t.copy(
                bodyLarge = t.bodyLarge.copy(fontFamily = Inter),
                bodyMedium = t.bodyMedium.copy(fontFamily = Inter),
                labelLarge = t.labelLarge.copy(fontFamily = Inter),
            )
        }
    }
    val fold = rememberFold(activity)
    val uris = remember(activity) { appLinks(activity, app) }
    CompositionLocalProvider(
        LocalDark provides dark, LocalReduceMotion provides reduce, LocalFold provides fold, LocalUriHandler provides uris,
    ) {
        AtTextSize {
            MarkdownAhead.KeepLook()
            MaterialTheme(colorScheme = scheme, typography = typography) {
                // A tap dims what was tapped, as on iOS, instead of
                // MaterialTheme's ripple flashing over the hit area.
                CompositionLocalProvider(LocalIndication provides IosIndication, content = content)
            }
        }
    }
}
