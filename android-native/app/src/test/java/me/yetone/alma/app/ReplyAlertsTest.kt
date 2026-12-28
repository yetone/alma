package me.yetone.alma.app

import me.yetone.alma.app.ReplyAlerts.Action
import org.junit.Assert.assertEquals
import org.junit.Test

class ReplyAlertsTest {
    private val alerts = ReplyAlerts()

    @Test fun latePushCannotRemoveApprovalButtonsOrResurrectAnAnswer() {
        assertEquals(Action.Alert, alerts.question("chat", "a", approval = true))
        assertEquals(Action.Skip, alerts.question("chat", "a", approval = false))
        alerts.answered("a")
        assertEquals(Action.Skip, alerts.question("chat", "a", approval = false))
        assertEquals(Action.Alert, alerts.question("chat", "b", approval = true))
    }

    @Test fun pushFirstGetsOneSilentUpgradeAndNeverReplacesANewerRequest() {
        assertEquals(Action.Alert, alerts.question("chat", "a", false))
        assertEquals(Action.Upgrade, alerts.question("chat", "a", true))
        assertEquals(Action.Skip, alerts.question("chat", "a", true))
        assertEquals(Action.Alert, alerts.question("chat", "b", false))
        assertEquals(Action.Alert, alerts.question("chat", "c", false))
        assertEquals(Action.Skip, alerts.question("chat", "b", true))
        assertEquals(Action.Skip, alerts.question("chat", "c", false))
    }

    @Test fun everyTurnAlertsButItsMatchingPreviewDoesNot() {
        repeat(2) {
            assertEquals(Action.Alert, alerts.reply("chat", "same\n\nmore", false, 0))
            assertEquals(Action.Skip, alerts.reply("chat", "same", true, 100))
        }
        assertEquals(Action.Alert, alerts.reply("chat", "same", true, 200))
        assertEquals(Action.Alert, alerts.reply("chat", "same", true, 300))
    }

    @Test fun previewMatchIsBoundedByTimeChatAndText() {
        val text = "x".repeat(140)
        alerts.reply("chat", text, false, 0)
        assertEquals(Action.Alert, alerts.reply("other", text, true, 1))
        assertEquals(Action.Skip, alerts.reply("chat", text.take(110) + "…", true, 2))
        alerts.reply("chat", text, false, 3)
        assertEquals(Action.Alert, alerts.reply("chat", "x", true, 4))
        alerts.reply("chat", text, false, 5)
        assertEquals(Action.Alert, alerts.reply("chat", text, true, 31_000))
    }
}
