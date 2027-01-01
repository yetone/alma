// The top of Routines: what runs in the background for you right now.
// Requests waiting for your OK first, then today's spend against the
// budget with the way into the rules, then the latest background runs
// (routines, work dispatched from the chat, routed messages).
// Port of Personal/PersonalActivityView.swift.

package me.yetone.alma.personal

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.launch
import me.yetone.alma.app.AppModel
import me.yetone.alma.design.*
import me.yetone.alma.networking.AlmaApi
import me.yetone.alma.support.DevFlags
import me.yetone.alma.support.Haptics
import me.yetone.alma.support.JsonValue

class PersonalActivityModel {
    var overview by mutableStateOf<PersonalOverview?>(null); private set
    var runs by mutableStateOf<List<BackgroundRun>>(emptyList()); private set
    var approvals by mutableStateOf<List<PersonalApproval>>(emptyList()); private set
    /** False when the computer's Alma has no personal agent. */
    var available by mutableStateOf(false); private set
    /**
     * The computer answered 404: its Alma predates the personal agent, so
     * the section says to update it instead of silently showing nothing.
     */
    var needsMacUpdate by mutableStateOf(false); private set
    var deciding by mutableStateOf<String?>(null); private set

    suspend fun load(api: AlmaApi?) {
        api ?: return
        try {
            val o = api.personalOverview()
            if (o == null) {
                available = false
                needsMacUpdate = true
                return
            }
            needsMacUpdate = false
            overview = o
            val (r, a) = api.personalActivity(limit = 20)
            runs = r
            approvals = a
            available = true
        } catch (e: kotlinx.coroutines.CancellationException) {
            throw e
        } catch (_: Throwable) {
            // Keep what is shown; a pull to refresh tries again.
        }
    }

    suspend fun decide(a: PersonalApproval, approve: Boolean, api: AlmaApi?) {
        api ?: return
        deciding = a.id
        try {
            api.decidePersonal(a.id, approve)
            Haptics.notify(Haptics.Notify.Success)
        } catch (e: kotlinx.coroutines.CancellationException) {
            throw e
        } catch (_: Throwable) {
            Haptics.notify(Haptics.Notify.Error)
        } finally {
            deciding = null
        }
        load(api)
    }

    suspend fun update(patch: JsonValue, api: AlmaApi?) {
        api ?: return
        val o = runCatching { api.updatePersonalRules(patch) }.getOrNull()
        if (o != null) overview = o else Haptics.notify(Haptics.Notify.Error)
    }
}

/** The ink capsule a primary action wears. */
@Composable
internal fun PrimaryCapsule(title: String, height: androidx.compose.ui.unit.Dp, modifier: Modifier = Modifier, enabled: Boolean = true, busy: Boolean = false, onClick: () -> Unit) {
    Box(
        modifier.height(height).clip(CircleShape).background(Theme.Personal.primary).pressable(enabled = enabled && !busy, onClick = onClick),
        contentAlignment = Alignment.Center,
    ) {
        if (busy) Spinner(18.dp, Theme.Personal.onPrimary)
        else T(title, sysFont(16, FontWeight.SemiBold), Theme.Personal.onPrimary, maxLines = 1)
    }
}

@Composable
internal fun Hairline0() {
    Box(Modifier.fillMaxWidth().height(0.5.dp).background(Theme.Personal.hairline))
}

@Composable
fun PersonalActivitySection(app: AppModel, model: PersonalActivityModel) {
    val o = model.overview
    if (!model.available || o == null) {
        if (model.needsMacUpdate) UpdateMacCard()
        return
    }
    var showRules by remember { mutableStateOf(false) }
    LaunchedEffect(Unit) { if (DevFlags.env("ALMA_DEV_SCREEN") == "rules") showRules = true }
    val scope = rememberCoroutineScope()

    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        model.approvals.forEach { a ->
            key(a.id) {
                Column(
                    Modifier.fillMaxWidth().personalGlass(RoundedCornerShape(24.dp)).padding(14.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    Row(horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.CenterVertically) {
                        PersonalTile("hand.raised.fill", Theme.Status.waiting)
                        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            T("Waiting for your OK", sysFont(13, FontWeight.Medium), Theme.Personal.muted)
                            T(PersonalRules.label(a.category), sysFont(16, FontWeight.SemiBold), Theme.Personal.ink)
                        }
                    }
                    T(
                        a.action, sysFont(14, mono = true), Theme.Personal.ink, maxLines = 4,
                        modifier = Modifier.fillMaxWidth().clip(RoundedCornerShape(14.dp)).background(Theme.Personal.well)
                            .padding(horizontal = 12.dp, vertical = 10.dp),
                    )
                    val enabled = model.deciding != a.id && app.status.isOnline
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        PrimaryCapsule("Approve", 44.dp, Modifier.weight(1f), enabled) {
                            scope.launch { model.decide(a, true, app.api) }
                        }
                        Box(
                            Modifier.weight(1f).height(44.dp).personalChip(CircleShape)
                                .pressable(enabled = enabled) { scope.launch { model.decide(a, false, app.api) } },
                            contentAlignment = Alignment.Center,
                        ) { T("Decline", sysFont(16, FontWeight.SemiBold), Theme.Personal.ink) }
                    }
                }
            }
        }

        // Summary: today's spend, what runs, the way into the rules.
        Row(
            Modifier.fillMaxWidth().heightIn(min = 76.dp)
                .pressable {
                    Haptics.selection()
                    showRules = true
                }
                .personalGlass(RoundedCornerShape(22.dp))
                .padding(start = 12.dp, end = 14.dp),
            horizontalArrangement = Arrangement.spacedBy(12.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            PersonalTile(
                if (o.overBudget) "pause.fill" else "gauge.with.dots.needle.33percent",
                if (o.overBudget) Theme.Personal.coral else Theme.Personal.teal,
            )
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
                val spend = o.budgetUsd?.let { "Today ${PersonalMoney.format(o.spentUsd)} of ${PersonalMoney.format(it)}" }
                    ?: "Today ${PersonalMoney.format(o.spentUsd)}"
                T(spend, sysFont(16, FontWeight.SemiBold), Theme.Personal.ink, maxLines = 1)
                val status = when {
                    o.overBudget -> "Background runs are paused until tomorrow."
                    o.running == 0 -> "Nothing running in the background"
                    else -> "${o.running} running in the background"
                }
                T(status, sysFont(13), Theme.Personal.muted, maxLines = 1)
            }
            Box(Modifier.height(32.dp).personalChip(CircleShape).padding(horizontal = 12.dp), contentAlignment = Alignment.Center) {
                T("Rules", sysFont(14, FontWeight.SemiBold), Theme.Personal.ink)
            }
        }

        if (model.runs.isNotEmpty()) {
            Column(
                Modifier.fillMaxWidth().personalGlass(RoundedCornerShape(24.dp)).padding(14.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                T("Background runs", sysFont(13, FontWeight.Medium), Theme.Personal.muted)
                Column(
                    Modifier.fillMaxWidth().clip(RoundedCornerShape(14.dp)).background(Theme.Personal.well)
                        .padding(horizontal = 12.dp, vertical = 2.dp),
                ) {
                    val shown = model.runs.take(6)
                    shown.forEachIndexed { i, run ->
                        Column(
                            Modifier.fillMaxWidth()
                                .pressableRow(enabled = run.threadId != null) {
                                    val id = run.threadId ?: return@pressableRow
                                    Haptics.selection()
                                    app.requestedThreadId = id
                                }
                                .padding(vertical = 9.dp),
                            verticalArrangement = Arrangement.spacedBy(3.dp),
                        ) {
                            Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                                T(run.title, sysFont(15, FontWeight.Medium), Theme.Personal.ink, Modifier.weight(1f), maxLines = 1, verbatim = true)
                                T(
                                    run.statusLabel, sysFont(13),
                                    when {
                                        run.stopped -> Theme.Personal.muted
                                        run.status == BackgroundRun.Status.Failed -> Theme.Text.destructive
                                        run.status == BackgroundRun.Status.Waiting -> Theme.Status.waiting
                                        else -> Theme.Personal.muted
                                    },
                                )
                            }
                            T(detail(run), sysFont(13), Theme.Personal.muted, Modifier.fillMaxWidth(), maxLines = 2)
                        }
                        if (i < shown.size - 1) Hairline0()
                    }
                }
            }
        }
    }

    if (showRules) {
        IosSheet(onDismiss = { showRules = false }, background = Theme.Personal.page) {
            PersonalRulesView(app, model)
        }
    }
}

@Composable
private fun UpdateMacCard() {
    Row(
        Modifier.fillMaxWidth().personalGlass(RoundedCornerShape(22.dp))
            .padding(start = 12.dp, end = 14.dp, top = 14.dp, bottom = 14.dp),
        horizontalArrangement = Arrangement.spacedBy(12.dp),
        verticalAlignment = Alignment.Top,
    ) {
        PersonalTile("arrow.down.circle.fill", Theme.Personal.teal)
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
            T("Update Alma on your Mac", sysFont(16, FontWeight.SemiBold), Theme.Personal.ink)
            T(
                "Background runs, requests waiting for your OK and their rules show here with Alma v0.4.408 or later on your Mac.",
                sysFont(13), Theme.Personal.muted,
            )
        }
    }
}

private fun detail(run: BackgroundRun): String {
    val bits = mutableListOf(run.kindLabel)
    run.startedAt?.let { bits += me.yetone.alma.threads.relative(it.toEpochMilli()) }
    if (run.costUsd > 0) bits += PersonalMoney.format(run.costUsd)
    val head = bits.joinToString(" · ")
    val err = if (run.stopped && run.error == "Stopped") null else run.error
    val text = err ?: run.summary
    return if (!text.isNullOrEmpty()) "$head — $text" else head
}

/**
 * What background runs may do, the daily budget, reporting and routing.
 * The same settings as the computer's Settings → Personal agent.
 */
@Composable
fun PersonalRulesView(app: AppModel, model: PersonalActivityModel) {
    val rules = model.overview?.rules ?: PersonalRules.from(null)
    val scope = rememberCoroutineScope()
    val focus = LocalFocusManager.current
    fun trim(v: Double) = if (v == Math.rint(v)) v.toLong().toString() else "%.2f".format(v)
    var budget by remember { mutableStateOf(model.overview?.rules?.dailyBudgetUsd?.let { trim(it) } ?: "") }
    var budgetFocused by remember { mutableStateOf(false) }

    fun update(patch: JsonValue) { scope.launch { model.update(patch, app.api) } }

    fun commitBudget() {
        val raw = budget.trim().replace(",", ".")
        val current = model.overview?.rules?.dailyBudgetUsd
        if (raw.isEmpty()) {
            if (current != null) update(JsonValue.of("dailyBudgetUsd" to JsonValue.Null))
            return
        }
        val v = raw.toDoubleOrNull()
        if (v == null || v < 0) {
            budget = current?.let { trim(it) } ?: ""
            return
        }
        if (v != current) update(JsonValue.of("dailyBudgetUsd" to v))
    }

    @Composable
    fun Card(content: @Composable ColumnScope.() -> Unit) {
        Column(
            Modifier.fillMaxWidth().personalGlass(RoundedCornerShape(22.dp)).padding(horizontal = 14.dp, vertical = 6.dp),
            content = content,
        )
    }

    @Composable
    fun Labels(title: String, hint: String, modifier: Modifier) {
        Column(modifier, verticalArrangement = Arrangement.spacedBy(2.dp)) {
            T(title, sysFont(15, FontWeight.Medium), Theme.Personal.ink)
            T(hint, sysFont(13), Theme.Personal.muted)
        }
    }

    @Composable
    fun Toggle(title: String, hint: String, on: Boolean, patch: (Boolean) -> JsonValue) {
        Row(Modifier.fillMaxWidth().padding(vertical = 10.dp), horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically) {
            Labels(title, hint, Modifier.weight(1f))
            IosToggle(on, { v ->
                Haptics.selection()
                update(patch(v))
            })
        }
    }

    Column(
        Modifier.fillMaxWidth().verticalScroll(rememberScrollState())
            .padding(horizontal = Theme.Spacing.gutter).padding(bottom = 24.dp),
        verticalArrangement = Arrangement.spacedBy(14.dp),
    ) {
        Column(Modifier.padding(top = 22.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            T("Rules", sysFont(22, FontWeight.SemiBold), Theme.Personal.ink)
            T(
                "What routines, dispatched work and routed messages may do in the background. “Ask first” holds the step and asks you here and in the chat.",
                sysFont(14), Theme.Personal.muted,
            )
        }

        Card {
            PersonalRules.categories.forEachIndexed { i, c ->
                Row(Modifier.fillMaxWidth().padding(vertical = 8.dp), horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically) {
                    Labels(PersonalRules.label(c), PersonalRules.hint(c), Modifier.weight(1f))
                    val mode = rules.permissions[c] ?: PersonalRules.Mode.Allow
                    var open by remember { mutableStateOf(false) }
                    Box {
                        Row(
                            Modifier.pressableRow { open = true }.padding(vertical = 6.dp),
                            horizontalArrangement = Arrangement.spacedBy(4.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            T(modeTitle(mode), sysFont(15), Theme.Personal.ink, maxLines = 1)
                            Sym("chevron.up.chevron.down", 11.dp, Theme.Personal.ink)
                        }
                        IosMenu(
                            open, { open = false },
                            PersonalRules.Mode.entries.map { m ->
                                MenuItem(modeTitle(m), checked = m == mode) {
                                    Haptics.selection()
                                    update(JsonValue.of("permissions" to JsonValue.of(c to m.raw)))
                                }
                            },
                            alignment = Alignment.TopEnd,
                            width = 180.dp,
                            tint = Theme.Personal.ink,
                        )
                    }
                }
                if (i < PersonalRules.categories.size - 1) Hairline0()
            }
        }

        Card {
            Row(Modifier.fillMaxWidth().padding(vertical = 8.dp), horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically) {
                Labels("Daily budget", "Model costs of background runs. Empty for no limit.", Modifier.weight(1f))
                Row(
                    Modifier.height(36.dp).clip(RoundedCornerShape(10.dp)).background(Theme.Personal.well).padding(horizontal = 10.dp),
                    horizontalArrangement = Arrangement.spacedBy(2.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    T("$", sysFont(16), Theme.Personal.muted)
                    Box(Modifier.width(72.dp), contentAlignment = Alignment.CenterEnd) {
                        if (budget.isEmpty()) T("No limit", sysFont(16), Sys.tertiaryLabel, maxLines = 1)
                        BasicTextField(
                            budget, { budget = it },
                            Modifier.fillMaxWidth().onFocusChanged { f ->
                                if (budgetFocused && !f.isFocused) commitBudget()
                                budgetFocused = f.isFocused
                            },
                            textStyle = sysFont(16).copy(color = Theme.Personal.ink, textAlign = TextAlign.End),
                            singleLine = true,
                            cursorBrush = SolidColor(Theme.Personal.ink),
                            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Decimal, imeAction = ImeAction.Done),
                            keyboardActions = KeyboardActions(onDone = { focus.clearFocus() }),
                        )
                    }
                }
            }
        }

        Card {
            Toggle("Text you first", "A few times a day Alma looks around and texts you when something is worth saying.", rules.proactive) {
                JsonValue.of("proactive" to it)
            }
            Hairline0()
            Toggle("Report results to the chat", "What came of work Alma did on the side, as a message from her.", rules.reportResults) {
                JsonValue.of("reportResults" to it)
            }
            Hairline0()
            Toggle("Start a new chat when the topic changes", "The earlier chat goes to Past Chats.", rules.newTopics) {
                JsonValue.of("newTopics" to it)
            }
            Hairline0()
            Toggle("Route new email through the chat", "Alma decides whether to tell you, and hands real work to a thread.", rules.routeEmail) {
                JsonValue.of("routing" to JsonValue.of("email" to it))
            }
            Hairline0()
            Toggle("Route Telegram messages through the chat", "Messages the Alma bot won’t answer itself: DMs from others, and group replies or @-mentions for you.", rules.routeTelegram) {
                JsonValue.of("routing" to JsonValue.of("telegram" to it))
            }
            Hairline0()
            val isLinux = model.overview?.notificationPlatform == "linux"
            Toggle(
                if (isLinux) "Route system notifications through the chat" else "Route Mac notifications through the chat",
                if (isLinux) "Other apps’ notifications on your computer, batched per app. Most are only noted." else "Other apps’ notifications on your Mac, batched per app. Most are only noted.",
                rules.routeNotifications,
            ) {
                JsonValue.of("routing" to JsonValue.of("notifications" to it))
            }
            val status = model.overview?.notificationStatus
            if (rules.routeNotifications && (status == "needs_access" || status == "dbus_unavailable" || status == "error")) {
                val notice = when (status) {
                    "needs_access" -> "Alma on your Mac needs Full Disk Access to read notifications. Turn it on in System Settings → Privacy & Security → Full Disk Access."
                    "dbus_unavailable" -> "Alma couldn’t connect to the desktop D-Bus session bus on your computer."
                    else -> if (isLinux) "Alma on your computer couldn’t read notifications. It will keep trying." else "Alma on your Mac couldn’t read notifications. It will keep trying."
                }
                T(
                    notice,
                    sysFont(13), Theme.Status.waiting, Modifier.padding(bottom = 10.dp),
                )
            }
            Hairline0()
            Toggle("Let routed messages start work", "When off, messages are only noted.", rules.autoHandle) {
                JsonValue.of("routing" to JsonValue.of("autoHandle" to it))
            }
        }
    }
}

private fun modeTitle(m: PersonalRules.Mode) = when (m) {
    PersonalRules.Mode.Allow -> "Allow"
    PersonalRules.Mode.Ask -> "Ask first"
    PersonalRules.Mode.Never -> "Never"
}
