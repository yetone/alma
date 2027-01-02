// What a phone folds the strips over a herdr chat's composer into while
// there is more than one: the swarm, the squad or the threads it leads, and
// its tasks, each its glyph and its number, in one glass pill on the
// working bar's line. Four bars stood over the composer before, and took a
// third of the screen (GitHub: alma-releases#1177). iOS: AgentStripsPill.swift.

package me.yetone.alma.agents

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import me.yetone.alma.design.IosFont
import me.yetone.alma.design.Sym
import me.yetone.alma.design.T
import me.yetone.alma.design.Theme
import me.yetone.alma.design.floatingChrome
import me.yetone.alma.design.pressable
import me.yetone.alma.design.semibold
import me.yetone.alma.lead.Lead
import me.yetone.alma.lead.LeadL
import me.yetone.alma.legion.Legion
import me.yetone.alma.legion.LegionSummary
import me.yetone.alma.networking.LeadLinks
import me.yetone.alma.support.Haptics
import me.yetone.alma.networking.LegionView
import me.yetone.alma.support.L10n

object AgentStrips {
    enum class Kind { Tasks, Swarm, Legion, Lead }

    /** One thing the pill says: what it is, its number, how far it got (the
     *  tasks' ring), and whether it waits on the person. */
    data class Part(
        val kind: Kind,
        val words: String,
        val done: Int = 0,
        val total: Int = 0,
        val needsYou: Boolean = false,
        /** What TalkBack reads. */
        val label: String,
    )

    fun parts(plan: AgentPlan?, swarm: SwarmSnap?, legion: LegionView?, lead: LeadLinks?): List<Part> = buildList {
        if (plan != null && plan.steps.isNotEmpty()) {
            val n = plan.steps.size
            add(Part(Kind.Tasks, "${plan.done}/$n", plan.done, n, label = L10n.tr("Tasks, ${plan.done} of $n done")))
        }
        if (swarm != null) {
            add(
                Part(
                    Kind.Swarm, "${swarm.members.count { !it.killed }}",
                    needsYou = swarm.swarm.done == null && swarm.mentions + swarm.blocked > 0, label = swarm.title,
                ),
            )
        }
        if (legion != null) {
            val s = Legion.summary(legion)
            add(
                Part(
                    Kind.Legion, "${legion.op.members.size}",
                    needsYou = s.needsYou > 0 || s.stage == LegionSummary.Stage.ToConfirm, label = s.name,
                ),
            )
        } else if (lead != null && Lead.showsStrip(lead)) {
            val n = lead.shown.size
            add(
                Part(
                    Kind.Lead, if (n == 0) "" else "$n",
                    needsYou = Lead.needsYou(lead.shown) > 0, label = if (n == 0) LeadL.leadMode else Lead.counts(lead.children),
                ),
            )
        }
    }

    /** Folded: more bars than one would stand over the composer, on a
     *  phone. A tablet has the height to spare. */
    fun folds(parts: List<Part>, workingRow: Boolean, roomy: Boolean): Boolean =
        !roomy && parts.isNotEmpty() && parts.size + (if (workingRow) 1 else 0) > 1

    /** A tap shows them over the pill. One strip alone that opens a page of
     *  its own (the swarm, the squad, the threads) opens that at once. */
    fun opens(parts: List<Part>): Boolean = parts.size > 1 || parts.firstOrNull()?.kind == Kind.Tasks
}

@Composable
fun AgentStripsPill(parts: List<AgentStrips.Part>, onToggle: () -> Unit) {
    val needsYou = SwarmL.needsYou
    Row(
        Modifier.height(44.dp)
            .floatingChrome(CircleShape)
            .pressable {
                Haptics.selection()
                onToggle()
            }
            .semantics { contentDescription = parts.joinToString(", ") { if (it.needsYou) "${it.label}, $needsYou" else it.label } }
            .padding(horizontal = 14.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(9.dp),
    ) {
        parts.forEach { part ->
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                val grey = Theme.Text.secondary
                when (part.kind) {
                    AgentStrips.Kind.Tasks ->
                        if (part.done >= part.total) Sym("checkmark.circle", 14.dp, grey) else SwarmRing(part.done, part.total, 12.dp)
                    AgentStrips.Kind.Swarm -> Sym("person.2", 14.dp, grey)
                    AgentStrips.Kind.Legion -> me.yetone.alma.legion.HexMark(grey, 12.dp)
                    AgentStrips.Kind.Lead -> Sym("point.3.connected.trianglepath.dotted", 14.dp, grey)
                }
                if (part.words.isNotEmpty()) {
                    T(part.words, IosFont.footnote.semibold.copy(fontFeatureSettings = "tnum"), Theme.Text.primary, maxLines = 1, verbatim = true)
                }
                if (part.needsYou) Box(Modifier.size(6.dp).background(Theme.Status.waiting, CircleShape))
            }
        }
    }
}
