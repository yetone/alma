// The Christmas egg, as on iOS (Chat/Christmas.swift) and desktop
// (chatview_christmas.go): from 18:30 on Christmas Eve the computer asks the
// model to begin its answer to a greeting with a marker. Where the marker
// is, a stocking hangs; and while it is Christmas it snows over that chat.
// A herdr agent isn't Alma's to ask for a marker: there, someone saying Merry
// Christmas does it (hdc_xmas.go). The music is ChristmasMusic's.

package me.yetone.alma.chat

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.size
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.toggleableState
import androidx.compose.ui.state.ToggleableState
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.compose.currentStateAsState
import java.time.Instant
import java.time.LocalDateTime
import java.time.ZoneId
import kotlin.math.cos
import kotlin.math.sin
import kotlin.random.Random
import me.yetone.alma.R
import me.yetone.alma.agents.HerdrChatItem
import me.yetone.alma.design.Ambient
import me.yetone.alma.design.IosFont
import me.yetone.alma.design.LocalDark
import me.yetone.alma.design.LocalLayerActive
import me.yetone.alma.design.Motion
import me.yetone.alma.design.Theme
import me.yetone.alma.design.plainEffects
import me.yetone.alma.design.pressable
import me.yetone.alma.design.rememberAmbient
import me.yetone.alma.support.Defaults
import me.yetone.alma.support.DevFlags
import me.yetone.alma.support.Haptics
import me.yetone.alma.support.L10n
import me.yetone.alma.support.sharedStateOf

object Christmas {
    private const val SNOW = "christmas-effect-enabled"

    /** Whether the snow falls, on this phone. */
    var snow by sharedStateOf(runCatching { !Defaults.contains(SNOW) || Defaults.bool(SNOW) }.getOrDefault(true))
        private set

    fun set(v: Boolean) { snow = v; Defaults.set(SNOW, v) }

    /** The tag computers ask for since 0.4.3014, and the arrow older ones do. */
    private val marker = Regex("""<span\s+christmas\s*/?>(?:\s*</span>)?|<!?--\s*christmas\s*-->""", RegexOption.IGNORE_CASE)

    /** Where a text's stocking hangs. */
    enum class Place { Above, Below }

    fun place(text: String): Place? {
        if (!text.contains("hristmas")) return null
        val m = marker.find(text) ?: return null
        return if (text.substring(0, m.range.first).isBlank()) Place.Above else Place.Below
    }

    /** A reply's text without the marker, or the start of one still being
     *  written: it opens the reply. That one is looked for at Christmas only,
     *  as a whole answer may be "<". */
    fun words(text: String, near: () -> Boolean = { isNear() }): String = when {
        text.contains("hristmas") && marker.containsMatchIn(text) -> marker.replace(text, "").trim()
        opens(text) && near() -> ""
        else -> text
    }

    private fun opens(text: String): Boolean {
        if (text.length >= 24 || !text.contains('<')) return false
        val t = text.trim().lowercase()
        return t.isNotEmpty() && ("<span christmas>".startsWith(t) || "<--christmas-->".startsWith(t))
    }

    fun marked(m: ChatMessage): Boolean = m.role == MessageRole.Assistant &&
        m.parts.any { place((if (it.kind == PartKind.Text) it.text else it.completionResult) ?: "") != null }

    /** Christmas Eve from 18:30, and Christmas Day, where the reader is. */
    fun isOn(now: LocalDateTime = now()): Boolean = now.monthValue == 12 &&
        (now.dayOfMonth == 25 || now.dayOfMonth == 24 && now.hour * 60 + now.minute >= 18 * 60 + 30)

    /** The days a chat is watched for the marker: one open since the morning
     *  still snows in the evening. */
    fun isNear(now: LocalDateTime = now()): Boolean = now.monthValue == 12 && now.dayOfMonth in 24..25

    /** ALMA_DEV_CHRISTMAS (seconds since 1970): to see the egg on another day. */
    private fun now(): LocalDateTime = DevFlags.env("ALMA_DEV_CHRISTMAS")?.toLongOrNull()
        ?.let { LocalDateTime.ofInstant(Instant.ofEpochSecond(it), ZoneId.systemDefault()) } ?: LocalDateTime.now()

    /** Whether a chat has the marker, looked through again only when its
     *  messages change; once found it stays found. */
    class Scan {
        private var signature = 0
        private var found = false

        fun finds(messages: List<ChatMessage>): Boolean {
            if (found) return true
            val s = messages.lastOrNull()?.parts.orEmpty().fold(messages.size) { a, p -> a * 31 + p.text.length }
            if (s == signature) return false
            signature = s
            found = messages.any(::marked)
            return found
        }
    }

    /** A Christmas greeting, in the languages Alma speaks and a few more: the
     *  desktop's hdcXmasGreetRe. */
    private val greeting = Regex(
        """(?<![a-z0-9_])(merry|happy)\s+(christmas|xmas|x-mas)(?![a-z0-9_])|圣诞快乐|聖誕快樂|聖诞快乐|メリー\s*クリスマス|メリクリ|메리\s*크리스마스|feliz\s+navidad|joyeux\s+no[eë]l|frohe\s+weihnachten|buon\s+natale|feliz\s+natal|<!?--\s*christmas\s*-->|<span\s+christmas\s*/?>""",
        RegexOption.IGNORE_CASE,
    )

    fun greets(text: String): Boolean = greeting.containsMatchIn(text)

    /** What a herdr chat has of Christmas: whether the person or the agent
     *  said it, and the first reply from there on, which the stocking hangs
     *  under. */
    data class Greeting(val said: Boolean = false, val reply: String? = null)

    /** Looks a herdr chat through again only when it changes, and then reads
     *  only the words that are new: a long chat's agent writes all day. */
    class GreetingScan {
        private var items: List<HerdrChatItem>? = null
        private var sending: List<HerdrChatItem> = emptyList()
        private var greeting = Greeting()
        private val read = HashMap<String, Pair<Int, Boolean>>()

        fun find(items: List<HerdrChatItem>, sending: List<HerdrChatItem> = emptyList()): Greeting {
            if (items === this.items && sending === this.sending) return greeting
            this.items = items
            this.sending = sending
            greeting = look(items, sending)
            return greeting
        }

        private fun look(items: List<HerdrChatItem>, sending: List<HerdrChatItem>): Greeting {
            var said = false
            for (item in items) {
                if (item.kind != HerdrChatItem.Kind.User && item.kind != HerdrChatItem.Kind.Assistant) continue
                val text = item.text ?: continue
                if (!said) said = greets(item.id, text)
                if (said && item.kind == HerdrChatItem.Kind.Assistant && text.isNotBlank()) return Greeting(true, item.id)
            }
            return Greeting(said || sending.any { greets(it.id, it.text ?: "") })
        }

        private fun greets(id: String, text: String): Boolean {
            read[id]?.let { (length, found) -> if (length == text.length) return found }
            return greets(text).also { read[id] = text.length to it }
        }
    }
}

/** A text part's words, with the stocking where its marker is. */
@Composable
internal fun ChristmasText(text: String, words: @Composable (String) -> Unit) {
    val place = remember(text) { Christmas.place(text) }
    val said = remember(text) { ReplySuggestions.stripInline(Christmas.words(text)) }
    if (place == null) {
        words(said)
        return
    }
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        if (place == Christmas.Place.Above) ChristmasStocking()
        if (said.isNotEmpty()) words(said)
        if (place == Christmas.Place.Below) ChristmasStocking()
    }
}

/** The stocking in a herdr chat, there while it is Christmas: a chat where
 *  someone said it last year hangs none in July. */
@Composable
internal fun ChristmasGreetingStocking() {
    val state by LocalLifecycleOwner.current.lifecycle.currentStateAsState()
    if (state.isAtLeast(Lifecycle.State.STARTED) && Christmas.isOn()) ChristmasStocking()
}

/** The stocking, and the switches for the snow and the music. */
@Composable
internal fun ChristmasStocking() {
    Row(
        Modifier.height(48.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        Image(painterResource(R.drawable.christmas_stocking), null, Modifier.size(width = (48f * 37 / 56).dp, height = 48.dp))
        Text("Merry Christmas", color = Theme.Text.primary, style = IosFont.footnote.copy(fontSize = 13.sp, fontWeight = FontWeight.Medium))
        // Once Christmas is over there is nothing to switch.
        if (Christmas.isOn()) {
            Row(Modifier.offset(x = (-12).dp)) {
                // Nothing falls without animations.
                if (!plainEffects) {
                    ChristmasToggle("Snow", Christmas.snow, { Christmas.set(!Christmas.snow) }) { line ->
                        // The desktop's snow icon: four lines through a 24dp square.
                        line(12f, 2f, 12f, 22f)
                        line(2f, 12f, 22f, 12f)
                        line(6f, 6f, 18f, 18f)
                        line(18f, 6f, 6f, 18f)
                    }
                }
                val music = ChristmasMusic.shared
                val plays = music.isOn
                ChristmasToggle("Christmas music", plays, music::toggle) { line ->
                    // Its sound icon: a speaker, and a wave or a cross.
                    line(11f, 5f, 6f, 9f)
                    line(6f, 9f, 2f, 9f)
                    line(2f, 9f, 2f, 15f)
                    line(2f, 15f, 6f, 15f)
                    line(6f, 15f, 11f, 19f)
                    line(11f, 19f, 11f, 5f)
                    if (plays) {
                        for (i in 0 until 8) {
                            val (a, b) = listOf(i, i + 1).map { Math.toRadians(-45.0 + 90.0 * it / 8) }
                            line(12 + 5 * cos(a).toFloat(), 12 + 5 * sin(a).toFloat(), 12 + 5 * cos(b).toFloat(), 12 + 5 * sin(b).toFloat())
                        }
                    } else {
                        line(22f, 9f, 16f, 15f)
                        line(16f, 9f, 22f, 15f)
                    }
                }
            }
        }
    }
}

/** One of the stocking's switches: [icon] draws lines in a 24dp square. */
@Composable
private fun ChristmasToggle(name: String, on: Boolean, toggle: () -> Unit, icon: ((Float, Float, Float, Float) -> Unit) -> Unit) {
    val label = L10n.tr(name)
    val ink = Theme.Text.secondary
    Box(
        Modifier
            .size(width = 40.dp, height = 48.dp)
            .semantics {
                contentDescription = label
                toggleableState = if (on) ToggleableState.On else ToggleableState.Off
            }
            .pressable(scale = 0.97f) {
                Haptics.selection()
                toggle()
            },
        contentAlignment = Alignment.Center,
    ) {
        // Off, the whole icon is faint, not each line over the next.
        Canvas(Modifier.size(15.dp).graphicsLayer { alpha = if (on) 1f else 0.45f }) {
            val u = size.width / 24
            icon { x0, y0, x1, y1 -> drawLine(ink, Offset(x0 * u, y0 * u), Offset(x1 * u, y1 * u), 1.4.dp.toPx(), StrokeCap.Round) }
        }
    }
}

/** The snow over a chat with a stocking in it, while it is Christmas, and
 *  the music. It takes no touches. */
@Composable
internal fun ChristmasSnow(model: ThreadModel) {
    ChristmasSnow { model.hasStocking }
}

/** Whether it snows now over a chat; [found]: it has something to snow for. */
@Composable
internal fun christmasFalls(found: () -> Boolean): Boolean {
    // Read so that coming back to the app looks at the clock again.
    val state by LocalLifecycleOwner.current.lifecycle.currentStateAsState()
    return state.isAtLeast(Lifecycle.State.STARTED) && Christmas.snow && !plainEffects && Christmas.isNear() &&
        // The messages first: read, they bring this back when a reply lands.
        found() && Christmas.isOn()
}

@Composable
internal fun ChristmasSnow(found: () -> Boolean) {
    // Read as in christmasFalls. A page behind another is composed, too.
    val state by LocalLifecycleOwner.current.lifecycle.currentStateAsState()
    if (LocalLayerActive.current && state != Lifecycle.State.DESTROYED && Christmas.isNear() && found()) ChristmasPlays()
    AnimatedVisibility(christmasFalls(found), enter = fadeIn(tween(250, easing = Motion.enter)), exit = fadeOut(tween(160, easing = Motion.enter))) {
        Snowfall(LocalDark.current)
    }
}

/** One flake, with the desktop's numbers (cvNewFlake): the larger it is the
 *  faster it falls. Places are 0..1 of the screen; the rest is in dp. */
private class Flake(r: Random) {
    val radius = r.nextFloat().let { if (r.nextFloat() < 0.7f) it * 2 + 1 else it * 3 + 2 }
    val speed = (radius * 0.4f + r.nextFloat() * 0.5f) * 60
    val alpha = 0.5f + r.nextFloat() * 0.5f
    val x = r.nextFloat()
    val y = r.nextFloat()
    val reach = 4 + r.nextFloat() * 10
    val turn = 0.65f + r.nextFloat() * 0.65f
    val phase = r.nextFloat() * 6.28f
}

@Composable
private fun Snowfall(dark: Boolean) {
    // White on the dark page; on the light one more of them, and bluer.
    val flakes = remember(dark) { Random(System.nanoTime()).let { r -> List(if (dark) 55 else 80) { Flake(r) } } }
    val clock = rememberAmbient(Ambient.Move)
    val start = remember { LongArray(1) }
    Canvas(Modifier.fillMaxSize()) {
        // Only this draw reads the beat: nothing recomposes as it snows.
        val now = clock.longValue
        if (start[0] == 0L) start[0] = now
        val t = (now - start[0]) / 1e9f
        for (f in flakes) {
            val r = f.radius.dp.toPx()
            val span = size.height + 4 * r
            val y = (f.y * span + t * f.speed.dp.toPx()) % span - 2 * r
            val x = f.x * size.width + sin(t * f.turn + f.phase) * f.reach.dp.toPx()
            if (dark) {
                drawCircle(Color.White, r, Offset(x, y), f.alpha)
            } else {
                drawCircle(Shade, r + 0.75.dp.toPx(), Offset(x, y + 0.5.dp.toPx()), f.alpha)
                drawCircle(Pale, r, Offset(x, y), f.alpha)
            }
        }
    }
}

private val Pale = Color(225, 236, 250)
private val Shade = Color(80, 110, 150, 56)
