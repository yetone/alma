// When Alma makes a routine in the chat, the reply ends with it: a card
// with what it is, when it next runs and what it asks each time. Tapped,
// the routine itself opens. Found in the turn's own tool output
// (`alma cron add` prints "✅ Job created: <id> "<name>" [<type>:<schedule>]").
// Port of Personal/PersonalRoutineCard.swift.

package me.yetone.alma.personal

import android.text.format.DateUtils
import androidx.compose.foundation.background
import androidx.compose.foundation.text.BasicText
import androidx.compose.foundation.text.TextAutoSize
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.onClick
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import me.yetone.alma.app.LocalApp
import me.yetone.alma.chat.Part
import me.yetone.alma.chat.PartKind
import me.yetone.alma.design.*
import me.yetone.alma.support.Haptics
import me.yetone.alma.support.Iso
import me.yetone.alma.support.JsonValue
import java.time.ZoneId
import java.time.ZonedDateTime
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle
import java.time.format.TextStyle as JTextStyle
import java.time.temporal.ChronoUnit
import java.util.Locale

data class RoutineMade(val id: String, val name: String, val kind: Routine.Kind, val schedule: String) {
    /** What the chat's output said, before the Mac's copy arrives. */
    fun routine() = Routine(id, name, kind, schedule, enabled = true, prompt = "", timezone = null, lastRunAt = null, lastRunResult = null, runCount = 0)

    companion object {
        /** The last routine the turn created, if any. */
        fun find(parts: List<Part>): RoutineMade? {
            for (p in parts.asReversed()) {
                if (p.kind != PartKind.Tool) continue
                parse(text(p.output))?.let { return it }
            }
            return null
        }

        fun parse(s: String): RoutineMade? {
            val at = s.indexOf("Job created: ")
            if (at < 0) return null
            val line = s.substring(at + "Job created: ".length).substringBefore('\n')
            // <id> "<name>" [<type>:<schedule>]
            val sp = line.indexOf(' ')
            if (sp <= 0) return null
            val id = line.substring(0, sp)
            val rest = line.substring(sp)
            val q1 = rest.indexOf('"'); if (q1 < 0) return null
            val q2 = rest.indexOf('"', q1 + 1); if (q2 < 0) return null
            val b1 = rest.indexOf('[', q2); if (b1 < 0) return null
            val b2 = rest.lastIndexOf(']'); if (b2 <= b1) return null
            val sched = rest.substring(b1 + 1, b2)
            val colon = sched.indexOf(':'); if (colon < 0) return null
            val kind = when (sched.substring(0, colon)) {
                "at" -> Routine.Kind.At; "every" -> Routine.Kind.Every; "cron" -> Routine.Kind.Cron
                else -> return null
            }
            return RoutineMade(id, rest.substring(q1 + 1, q2), kind, sched.substring(colon + 1))
        }

        private fun text(v: JsonValue): String = when (v) {
            is JsonValue.Str -> v.value
            is JsonValue.Arr -> v.value.joinToString("\n") { text(it) }
            is JsonValue.Obj -> v.value.values.joinToString("\n") { text(it) }
            else -> ""
        }
    }
}

@Composable
fun PersonalRoutineCard(made: RoutineMade) {
    val app = LocalApp.current ?: return
    val model = remember { RoutinesModel() }
    var open by remember { mutableStateOf<Routine?>(null) }
    LaunchedEffect(app.connectionGeneration) { model.load(app.api) }

    // The Mac's copy once it has loaded; until then what the output said.
    val routine = model.routines.firstOrNull { it.id == made.id }
    val gone = model.loaded && model.error == null && routine == null
    val shown = routine ?: made.routine()
    val look = RoutineLook.of(shown)
    val status = if (gone) "Routine · Removed" else if (shown.enabled) "Routine · Just made" else "Routine · Paused"
    val title = "${shown.name}. ${RoutineSchedule.describe(shown)}."
    val next = RoutineSchedule.next(shown)

    Box(Modifier.fillMaxWidth().padding(end = 40.dp)) {
        Column(
            Modifier.fillMaxWidth()
                .alpha(if (gone) 0.6f else 1f)
                .personalGlass(RoundedCornerShape(20.dp), GlassWeight.Regular, shadow = false)
                .pressable(enabled = routine != null) { Haptics.impact(Haptics.Impact.Light); open = routine }
                .clearAndSetSemantics {
                    contentDescription = listOfNotNull("$status.", title, next?.let { "Next, $it." }, shown.prompt.ifEmpty { null }?.let { "Each time, $it" }).joinToString(" ")
                    if (routine != null) onClick("Opens the routine") { open = routine; true }
                }
                .padding(13.dp),
        ) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                Box(Modifier.size(20.dp).background(look.tint, CircleShape), contentAlignment = Alignment.Center) {
                    Sym(look.symbol, 10.dp, Color.White)
                }
                T(status, sysFont(13), Theme.Personal.muted, Modifier.weight(1f), maxLines = 1)
                if (routine != null) Sym("chevron.right", 12.dp, Theme.Personal.muted)
            }
            T(
                title, sysFont(16, FontWeight.SemiBold).copy(fontSize = 16.5.sp), Theme.Personal.ink,
                Modifier.padding(top = 7.dp, bottom = 11.dp),
            )
            if (next != null || shown.prompt.isNotEmpty()) {
                Row(Modifier.height(IntrinsicSize.Min), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    if (next != null) Tile("Next", next, big = true)
                    if (shown.prompt.isNotEmpty()) Tile("Each time", shown.prompt, big = false)
                }
            }
        }
    }

    open?.let { r ->
        IosSheet({ open = null }, rememberSheetState(skipPartiallyExpanded = false), twoDetents = true, background = Theme.Personal.page) {
            RoutineDetailView(app, r, model) { open = null }
        }
    }
}

@Composable
private fun RowScope.Tile(key: String, value: String, big: Boolean) {
    Column(
        Modifier.weight(1f).fillMaxHeight()
            .personalChip(RoundedCornerShape(12.dp))
            .padding(horizontal = 11.dp, vertical = 8.dp),
        verticalArrangement = Arrangement.spacedBy(2.dp),
    ) {
        T(key, sysFont(12), Theme.Personal.muted, maxLines = 1)
        if (big) {
            // `.minimumScaleFactor(0.8)`: "Tomorrow 10:00 AM" shrinks before it cuts.
            BasicText(
                value,
                style = sysFont(17, FontWeight.SemiBold).copy(fontFeatureSettings = "tnum", color = Theme.Personal.ink),
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                autoSize = TextAutoSize.StepBased(minFontSize = 13.6.sp, maxFontSize = 17.sp, stepSize = 0.2.sp),
            )
        } else {
            T(value, sysFont(14, FontWeight.Medium), Theme.Personal.ink, maxLines = 2)
        }
    }
}

/** "Today 10:00", "Tomorrow 07:30", "Mon 09:00", "in 2 hours": when it runs next. Null for schedules this doesn't read. */
fun RoutineSchedule.next(r: Routine, now: ZonedDateTime = ZonedDateTime.now()): String? {
    val zone = ZoneId.systemDefault()
    var at: ZonedDateTime? = null
    when (r.kind) {
        Routine.Kind.At -> at = Iso.parse(r.schedule)?.atZone(zone)
        Routine.Kind.Every -> {
            val unit = r.schedule.lastOrNull() ?: return null
            val n = r.schedule.dropLast(1).toDoubleOrNull() ?: return null
            val secs = when (unit) { 's' -> 1.0; 'm' -> 60.0; 'h' -> 3600.0; 'd' -> 86400.0; else -> 0.0 } * n
            if (secs <= 0) return null
            val nowMs = now.toInstant().toEpochMilli()
            return DateUtils.getRelativeTimeSpanString(nowMs + (secs * 1000).toLong(), nowMs, DateUtils.MINUTE_IN_MILLIS).toString()
        }
        Routine.Kind.Cron -> at = CronExpr.parse(r.schedule)?.next(now.withZoneSameInstant(zone))
    }
    val t = at ?: return null
    val time = DateTimeFormatter.ofLocalizedTime(FormatStyle.SHORT).withLocale(Locale.getDefault()).format(t)
    val today = now.toLocalDate()
    val day = t.withZoneSameInstant(zone).toLocalDate()
    if (day == today) return "Today $time"
    if (day == today.plusDays(1)) return "Tomorrow $time"
    if (ChronoUnit.DAYS.between(now, t) < 7 && t.isAfter(now)) return t.dayOfWeek.getDisplayName(JTextStyle.SHORT, Locale.getDefault()) + " " + time
    return DateTimeFormatter.ofPattern("MMM d", Locale.getDefault()).format(t) + " " + time
}

/**
 * What a routine had to say, posted into the conversation after it ran
 * out of sight: one card, the routine named on top, the message below.
 */
@Composable
fun PersonalRoutineReply(notice: PersonalNotice, text: String, at: java.time.Instant?) {
    val routine = RoutineMade(notice.jobId ?: "", notice.title ?: "", Routine.Kind.At, "").routine()
    val look = RoutineLook.of(routine)
    Box(Modifier.fillMaxWidth().padding(end = 40.dp)) {
        Column(
            Modifier.fillMaxWidth()
                .personalGlass(RoundedCornerShape(20.dp), GlassWeight.Regular, shadow = false)
                .padding(13.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                Box(Modifier.size(20.dp).background(look.tint, CircleShape), contentAlignment = Alignment.Center) {
                    Sym(look.symbol, 10.dp, Color.White)
                }
                T(
                    notice.title?.takeIf { it.isNotEmpty() } ?: "Routine",
                    sysFont(13, FontWeight.Medium), Theme.Personal.muted,
                    Modifier.weight(1f), maxLines = 1,
                )
                at?.let {
                    T(
                        it.atZone(ZoneId.systemDefault()).format(DateTimeFormatter.ofLocalizedTime(FormatStyle.SHORT)),
                        sysFont(12).copy(fontFeatureSettings = "tnum"), Theme.Personal.muted,
                    )
                }
            }
            androidx.compose.runtime.CompositionLocalProvider(androidx.compose.material3.LocalContentColor provides Theme.Personal.ink) {
                me.yetone.alma.markdown.MarkdownText(text)
            }
        }
    }
}
