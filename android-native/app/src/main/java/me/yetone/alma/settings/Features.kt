// Settings → Features to Show: the computer's Settings → General →
// Features to show (desktop features_shown.go), for what the phone has of
// them. Port of iOS Settings/Features.swift: the unchecked ones are the
// computer's general.hiddenFeatures; an unchecked one only loses its button
// here (X: @Ecc1esia_).

package me.yetone.alma.settings

import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import me.yetone.alma.app.AppModel
import me.yetone.alma.design.IosFont
import me.yetone.alma.design.IosRow
import me.yetone.alma.design.IosSection
import me.yetone.alma.design.IosToggle
import me.yetone.alma.design.SettingsGrid
import me.yetone.alma.design.T
import me.yetone.alma.design.Theme
import me.yetone.alma.legion.LegionL
import me.yetone.alma.networking.AppSettings
import me.yetone.alma.support.Haptics
import me.yetone.alma.support.L10n

/** A feature the phone can leave out, by its id on the desktop. */
enum class Feature(val id: String, private val title: String) {
    Bots("bots", "Bots & Rooms"),
    Boards("boards", "Boards"),
    Legion("legion", ""),
    Goals("goals", "Goals & Loops"),
    ScheduledSend("scheduledSend", "Schedule a Send"),
    PromptOptimize("promptOptimize", "Optimize prompt"),
    /** Ship and its menu over an agent chat's composer; the desktop has none. */
    Ship("ship", "Ship"),
    Git("git", "Changes & Git"),
    Terminal("terminal", "Terminal"),
    Browser("browser", "Browser"),
    Outputs("outputs", "Outputs"),
    Simulator("simulator", "Simulators");

    val label: String get() = if (this == Legion) LegionL.title else title

    companion object {
        val groups = listOf(
            "Lists" to listOf(Bots, Boards, Legion),
            "Chat" to listOf(Goals, ScheduledSend, PromptOptimize, Ship),
            "Tools" to listOf(Git, Terminal, Browser, Outputs, Simulator),
        )

        /** [hidden] with [f] shown or not, every other id (a newer Alma's,
         *  the desktop's own) as it was. */
        fun setting(f: Feature, shown: Boolean, hidden: List<String>): List<String> {
            val rest = hidden.filter { it != f.id }
            return if (shown) rest else rest + f.id
        }

        /** How many of the phone's own are left out. */
        fun hiddenCount(hidden: List<String>): Int = entries.count { it.id in hidden }

        /** The settings row's value. In Chinese here, not in the strings:
         *  a "%lld hidden" pattern would match any sentence ending so. */
        fun summary(hidden: List<String>, chinese: Boolean = L10n.chinese): String = when (val n = hiddenCount(hidden)) {
            0 -> if (chinese) "全部" else "All"
            else -> if (chinese) "已隐藏 $n 个" else "$n hidden"
        }
    }
}

fun AppSettings.shows(f: Feature): Boolean = f.id !in hiddenFeatures

@Composable
fun FeaturesSettings(app: AppModel) {
    SettingsPageScaffold("Features to Show") {
        for ((title, items) in Feature.groups) {
            IosSection(header = title) {
                for (f in items) {
                    IosRow(separator = f != items.last(), contentPadding = SettingsGrid.controlRowPadding) {
                        T(f.label, IosFont.body, Theme.Text.primary, Modifier.weight(1f), maxLines = 1)
                        IosToggle(app.settings.shows(f), { Haptics.selection(); app.setFeature(f, it) })
                    }
                }
            }
        }
    }
}
