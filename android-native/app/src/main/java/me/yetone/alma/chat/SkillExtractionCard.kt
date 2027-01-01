// A skill drawn from a reply (metadata.extractedSkill), as the desktop
// shows it under the message: one saved, or — with skillExtraction.autoSave
// off — suggested, to create or dismiss from here (POST
// /api/skill-suggestions/:id). With no tool model set, the reply says the
// check was skipped (metadata.skillExtractionNoToolModel). Mirrors iOS's
// SkillExtractionCard.swift; the phone showed none of it (Discord: Taichi94).

package me.yetone.alma.chat

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.launch
import me.yetone.alma.app.LocalApp
import me.yetone.alma.design.IosFont
import me.yetone.alma.design.Sym
import me.yetone.alma.design.T
import me.yetone.alma.design.Theme
import me.yetone.alma.design.pressable
import me.yetone.alma.support.Haptics
import me.yetone.alma.support.JsonValue

data class ExtractedSkill(
    val name: String,
    val description: String,
    val updated: Boolean,
    val suggested: Boolean,
    val dismissed: Boolean,
    val content: String,
) {
    companion object {
        fun from(j: JsonValue?): ExtractedSkill? {
            val name = j?.get("name")?.string?.trim()?.ifEmpty { null } ?: return null
            return ExtractedSkill(
                name = name,
                description = j["description"]?.string?.trim().orEmpty(),
                updated = j["action"]?.string == "updated",
                suggested = j["suggested"]?.bool ?: false,
                dismissed = j["dismissed"]?.bool ?: false,
                content = j["content"]?.string.orEmpty(),
            )
        }

        /** What a message shows: its skill, unless it was dismissed. */
        fun of(message: ChatMessage): ExtractedSkill? = from(message.metadata.raw["extractedSkill"])?.takeIf { !it.dismissed }

        fun noToolModel(message: ChatMessage): Boolean = message.metadata.raw["skillExtractionNoToolModel"]?.bool ?: false
    }
}

@Composable
fun SkillExtractionCard(message: ChatMessage, modifier: Modifier = Modifier) {
    var closed by remember(message.id) { mutableStateOf(false) }
    if (closed) return
    val skill = ExtractedSkill.of(message)
    when {
        skill != null -> SkillCard(message, skill, modifier) { closed = true }
        ExtractedSkill.noToolModel(message) -> NoToolModelCard(modifier) { closed = true }
    }
}

private val cardShape = RoundedCornerShape(12.dp)

@Composable
private fun cardModifier(modifier: Modifier) = modifier
    .widthIn(max = 520.dp)
    .border(0.5.dp, Theme.Palette.foreground.copy(alpha = 0.1f), cardShape)
    .padding(horizontal = 12.dp, vertical = 10.dp)

@Composable
private fun CloseButton(onClick: () -> Unit) {
    Box(Modifier.size(24.dp).pressable(onClick = onClick), contentAlignment = Alignment.Center) {
        Sym("xmark", IosFont.caption2, tint = Theme.Text.tertiary, contentDescription = "Dismiss")
    }
}

@Composable
private fun SkillCard(message: ChatMessage, skill: ExtractedSkill, modifier: Modifier, close: () -> Unit) {
    val thread = LocalThread.current
    val app = LocalApp.current
    var busy by remember { mutableStateOf(false) }
    var preview by remember { mutableStateOf(false) }
    var failure by remember { mutableStateOf<String?>(null) }

    fun answer(accept: Boolean) {
        if (busy || thread == null || app == null) return
        busy = true
        failure = null
        app.scope.launch {
            val error = thread.answerSkillSuggestion(message.id, accept)
            busy = false
            if (error != null) {
                failure = error
                Haptics.notify(Haptics.Notify.Error)
            } else {
                Haptics.notify(Haptics.Notify.Success)
                if (!accept) close()
            }
        }
    }

    Column(cardModifier(modifier).testTag("skillExtractionCard"), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            Sym(if (skill.suggested) "wand.and.rays" else "checkmark.circle", IosFont.footnote, tint = Theme.Text.secondary)
            T(if (skill.suggested) "Suggested Skill" else "Skill Extracted", IosFont.caption, Theme.Text.secondary, Modifier.weight(1f))
            if (!skill.suggested) CloseButton(close)
        }
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            T(skill.name, IosFont.subheadline.copy(fontWeight = FontWeight.SemiBold), maxLines = 1, modifier = Modifier.weight(1f, fill = false), verbatim = true)
            if (skill.updated) {
                T(
                    "Updated", IosFont.caption2.copy(fontWeight = FontWeight.Medium), Theme.Text.secondary,
                    Modifier.clip(RoundedCornerShape(4.dp)).background(Theme.Palette.foreground.copy(alpha = 0.06f)).padding(horizontal = 5.dp, vertical = 1.dp),
                )
            }
        }
        if (skill.description.isNotEmpty()) T(skill.description, IosFont.footnote, Theme.Text.secondary, maxLines = 3)
        if (skill.suggested) {
            if (preview && skill.content.isNotEmpty()) {
                Box(
                    Modifier.fillMaxWidth().heightIn(max = 220.dp).clip(RoundedCornerShape(8.dp))
                        .background(Theme.Palette.foreground.copy(alpha = 0.04f))
                        .verticalScroll(rememberScrollState()).padding(8.dp),
                ) {
                    androidx.compose.material3.Text(skill.content, style = IosFont.caption.copy(fontFamily = FontFamily.Monospace))
                }
            }
            failure?.let { T(it, IosFont.caption, Theme.Text.destructive) }
            Row(Modifier.padding(top = 2.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(14.dp)) {
                T(
                    if (skill.updated) "Update Skill" else "Create Skill",
                    IosFont.footnote.copy(fontWeight = FontWeight.SemiBold), Theme.Palette.background,
                    Modifier.alpha(if (busy) 0.6f else 1f).clip(RoundedCornerShape(50)).background(Theme.Palette.foreground)
                        .pressable(enabled = !busy) { answer(true) }
                        .padding(horizontal = 12.dp, vertical = 6.dp)
                        .testTag("skillSuggestionCreate"),
                )
                if (skill.content.isNotEmpty()) {
                    T(if (preview) "Hide" else "Preview", IosFont.footnote, Theme.Text.secondary, Modifier.pressable { preview = !preview })
                }
                T("Dismiss", IosFont.footnote, Theme.Text.secondary, Modifier.pressable(enabled = !busy) { answer(false) }.testTag("skillSuggestionDismiss"))
            }
        }
    }
}

@Composable
private fun NoToolModelCard(modifier: Modifier, close: () -> Unit) {
    Row(cardModifier(modifier), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Sym("wand.and.rays", IosFont.footnote, tint = Theme.Text.secondary)
        T(
            "No tool model is set, so this conversation wasn't checked for a reusable skill. Set one on the computer in Settings → General → Tool Model.",
            IosFont.footnote, Theme.Text.secondary, Modifier.weight(1f),
        )
        CloseButton(close)
    }
}
