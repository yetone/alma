package me.yetone.alma.markdown

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.unit.dp
import me.yetone.alma.design.LocalDark
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test

class LateFaviconTest {
    @get:Rule val rule = createComposeRule()

    @Test fun anIconAfterTheLastStepLeavesTheLastLetterAlone() {
        val host = "late${System.nanoTime()}.invalid"
        val line = "这些是官方特定测试环境下的数据。[查看性能测试](https://$host/)"
        val icon = Bitmap.createBitmap(32, 32, Bitmap.Config.ARGB_8888).apply { eraseColor(android.graphics.Color.RED) }
        val clock = WritingClock().apply { now = 1_000L }
        val fresh = mutableStateOf(false)
        rule.setContent {
            CompositionLocalProvider(LocalDark provides false, LocalMarkdownSelectable provides false,
                LocalWritingClock provides if (fresh.value) null else clock) {
                key(fresh.value) {
                    Box(Modifier.width(330.dp).background(Color.White)) { MarkdownText("$line\n\n$line。") }
                }
            }
            // Compose once without the icon. Finish the fade and fill the cache before the loader runs.
            SideEffect {
                if (Favicons.cached(host) == null) {
                    clock.now += Growth.FADE_MS
                    Favicons.put(host, icon.asImageBitmap())
                }
            }
        }
        fun shot() = rule.onRoot().captureToImage().asAndroidBitmap().copy(Bitmap.Config.ARGB_8888, false)
        val late = shot()
        rule.runOnIdle { fresh.value = true }
        assertTrue("A late icon should look the same as a cached one", late.sameAs(shot()))
    }
}
