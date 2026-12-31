// When Alma hands coding work to a herdr chat, the reply ends with it: a row
// with the chat, its workspace and how it is doing, live. Tapped, the chat
// opens. Found in the turn's own tool output (`alma herdr new|send`
// prints `Herdr chat <started|continued>: <pane> [<agent>] in "<workspace>"`;
// `alma herdr card` the same with no verb, for a chat it only shows, busy or not).
// Port of Personal/PersonalHerdrCard.swift.

package me.yetone.alma.personal

import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.onClick
import androidx.compose.ui.unit.dp
import me.yetone.alma.agents.AgentGlyph
import me.yetone.alma.agents.AgentKind
import me.yetone.alma.agents.AgentRoute
import me.yetone.alma.agents.AgentStatus
import me.yetone.alma.agents.AgentStatusDot
import me.yetone.alma.agents.AgentTimeSection
import me.yetone.alma.agents.AgentWorkingIndicator
import me.yetone.alma.agents.HerdrPane
import me.yetone.alma.agents.color
import me.yetone.alma.agents.isPastePlaceholder
import me.yetone.alma.agents.uiLocale
import me.yetone.alma.app.LocalApp
import me.yetone.alma.chat.Part
import me.yetone.alma.chat.PartKind
import me.yetone.alma.chat.ReplyEnd
import me.yetone.alma.chat.ReplyRow
import me.yetone.alma.chat.ReplyRowLabel
import me.yetone.alma.chat.ReplyRows
import me.yetone.alma.chat.ReplySymbol
import me.yetone.alma.chat.ReplyWord
import me.yetone.alma.chat.rowPress
import me.yetone.alma.design.*
import me.yetone.alma.support.Haptics
import me.yetone.alma.support.L10n
import me.yetone.alma.support.JsonValue

/** [shown]: only shown (`alma herdr card`), nothing was sent to it. */
data class HerdrChatMade(val paneID: String, val agent: String, val workspace: String, val reused: Boolean, val shown: Boolean = false) {
    companion object {
        private val line = Regex("""Herdr chat(?: (started|continued))?: (\S+) \[([a-z]+)\] in "([^"\n]*)"""")

        /** Every chat the turn handed work to, in order, each once. */
        fun find(parts: List<Part>): List<HerdrChatMade> {
            val out = mutableListOf<HerdrChatMade>()
            for (p in parts) {
                if (p.kind != PartKind.Tool) continue
                for (made in parse(text(p.output))) if (out.none { it.paneID == made.paneID }) out.add(made)
            }
            return out
        }

        private val ansi = Regex("\u001B\\[[0-9;?]*[ -/]*[@-~]")

        /** The line is printed first and last (so a `| tail` keeps it); anything may lead it (`✅ `), colour codes are dropped. Each chat once. */
        fun parse(s: String): List<HerdrChatMade> = line.findAll(s.replace(ansi, "")).map {
            val (how, pane, agent, ws) = it.destructured
            HerdrChatMade(pane, agent, ws, reused = how != "started", shown = how.isEmpty())
        }.distinctBy { it.paneID }.toList()

        /**
         * The folder the chat works in, by name, when the workspace's own name
         * doesn't already say it. The name is what tells a project apart; the
         * path above it (`~/workspace/projects/`) is the same on every card.
         */
        private val homeDirRe = Regex("/(Users|home)/[^/]+")

        fun folder(cwd: String?, workspace: String): String? {
            var c = cwd?.takeIf { it.isNotEmpty() } ?: return null
            while (c.length > 1 && c.endsWith("/")) c = c.dropLast(1)
            val home = c == "~" || homeDirRe.matches(c)
            val name = if (c == "/") "/" else if (home) "~" else c.substringAfterLast('/')
            return if (name.equals(workspace, ignoreCase = true)) null else name
        }

        /** A tool part's output as plain text (also read for dispatched runs). */
        fun text(v: JsonValue): String = when (v) {
            is JsonValue.Str -> v.value
            is JsonValue.Arr -> v.value.joinToString("\n") { text(it) }
            is JsonValue.Obj -> v.value.values.joinToString("\n") { text(it) }
            else -> ""
        }
    }
}

/** The chats a turn handed work to (or showed), rows of one surface. */
@Composable
fun HerdrChatRows(chats: List<HerdrChatMade>, modifier: Modifier = Modifier) {
    ReplyRows(chats, { it.paneID }, modifier) { PersonalHerdrCard(it) }
}

/** One chat's row, with no surface of its own ([HerdrChatRows]). */
@Composable
internal fun PersonalHerdrCard(made: HerdrChatMade) {
    val app = LocalApp.current ?: return
    val agents = app.agents
    val pane = agents?.snapshot?.pane(made.paneID)
    // herdr is answering and the chat isn't in it: its tab was closed, even
    // when it was herdr's last (AgentsModel.chatGone).
    val gone = agents?.chatGone(made.paneID) == true
    val tabName = pane?.let { agents?.snapshot?.tab(it.tabID) }?.takeIf { it.isNamed }?.label
    HerdrCardFace(made, pane, gone, tabName) {
        Haptics.impact(Haptics.Impact.Light)
        app.open(AgentRoute.pane(made.paneID), push = true)
    }
}

/** The row itself, from what herdr says of the chat. [tabName]: the name the
 *  chat's tab was given (`alma herdr new --title`), null for a tab nobody
 *  named. */
@Composable
internal fun HerdrCardFace(made: HerdrChatMade, pane: HerdrPane?, gone: Boolean, tabName: String? = null, open: () -> Unit = {}) {
    val status = pane?.agentStatus ?: AgentStatus.Unknown
    val kindLabel = if (gone) "Herdr · Closed" else if (made.shown) "Herdr · Chat" else if (made.reused) "Herdr · Continued" else "Herdr · New chat"
    // What the chat is on: the name its tab was given (`alma herdr new
    // --title`, as on the Mac), else the pane's, else its latest turn once
    // named, else its title, else which agent it is ("… is on it" only while
    // it works: a pane with no title of its own otherwise said so long after
    // it had finished). A paste placeholder is never a name.
    val who = AgentKind.of(made.agent)?.title ?: made.agent
    val headline = tabName?.trim()?.takeUnless { it.isEmpty() || isPastePlaceholder(it) }
        ?: pane?.label?.takeIf { it.isNotEmpty() && !isPastePlaceholder(it) }
        ?: pane?.turnTitle?.takeIf { it.isNotEmpty() }
        ?: pane?.title?.takeIf { it.isNotEmpty() }
        ?: if ((pane == null && !gone) || status == AgentStatus.Working) L10n.tr("$who is on it") else who
    val statusText = if (gone) "Closed" else status.label
    // "alma · alma-wt-chip": its workspace, and the folder when the
    // workspace's name doesn't say it.
    val place = listOfNotNull(made.workspace, HerdrChatMade.folder(pane?.cwd, made.workspace)).filter { it.isNotEmpty() }.joinToString(" · ")
    ReplyRowLabel(
        headline,
        Modifier.rowPress(!gone) { open() }.clearAndSetSemantics {
            contentDescription = "$kindLabel. $headline. Workspace, ${made.workspace}. Status, $statusText."
            if (!gone) onClick("Opens the chat in herdr") { open(); true }
        },
        place = place,
        end = if (gone) ReplyEnd.None else ReplyEnd.Go,
        closed = gone,
        standing = { HerdrStanding(status, pane?.lastActive, gone) },
    ) {
        val agent = pane?.agent ?: made.agent
        if (AgentKind.of(agent) != null) AgentGlyph(agent, Theme.Text.primary, ReplyRow.mark) else ReplySymbol("terminal")
    }
}

/** How the chat stands: what its agent is doing, or when a quiet one last
 *  did something. Nothing when herdr doesn't say. */
@Composable
private fun HerdrStanding(status: AgentStatus, lastActive: java.time.Instant?, gone: Boolean) {
    when {
        gone -> ReplyWord("Closed")
        status == AgentStatus.Working -> {
            AgentWorkingIndicator(12.dp)
            ReplyWord(status.label)
        }
        status == AgentStatus.Blocked -> {
            AgentStatusDot(status)
            ReplyWord(status.label)
        }
        status == AgentStatus.Done -> {
            Sym("checkmark", IosFont.caption2.bold, status.color)
            ReplyWord(status.label)
        }
        status == AgentStatus.Idle && lastActive != null -> {
            val hour24 = android.text.format.DateFormat.is24HourFormat(LocalContext.current)
            ReplyWord(AgentTimeSection.rowTime(lastActive, locale = uiLocale(), hour24 = hour24))
        }
    }
}
