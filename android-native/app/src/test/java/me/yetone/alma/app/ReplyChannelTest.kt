package me.yetone.alma.app

import android.app.NotificationManager
import androidx.lifecycle.Lifecycle
import me.yetone.alma.app.PushCenter.ReplyChannel
import org.junit.Assert.assertEquals
import org.junit.Test

class ReplyChannelTest {
    @Test fun aChatLeftComposedAfterPausingNoLongerSuppressesAlerts() {
        assertEquals("chat", visibleChatForNotifications(Lifecycle.State.RESUMED, "chat"))
        assertEquals(null, visibleChatForNotifications(Lifecycle.State.RESUMED, "chat", covered = true))
        assertEquals(null, visibleChatForNotifications(Lifecycle.State.STARTED, "chat"))
        assertEquals(null, visibleChatForNotifications(Lifecycle.State.CREATED, "chat"))
        assertEquals(null, visibleChatForNotifications(null, "chat"))
    }

    @Test fun hiddenProgressLeavesReplyBannersOn() {
        assertEquals("reply-live", ReplyChannel.Progress.id)
        assertEquals("alma.replies.chime", ReplyChannel.Alerts.id)
        assertEquals("Off", ReplyChannel.Progress.label(NotificationManager.IMPORTANCE_NONE, true))
        assertEquals("Off", ReplyChannel.Progress.label(NotificationManager.IMPORTANCE_MIN, true))
        assertEquals("On", ReplyChannel.Alerts.label(NotificationManager.IMPORTANCE_HIGH, true))
    }

    @Test fun aQuietChannelOrSoundOffDoesNotPromiseBanners() {
        assertEquals("Off", ReplyChannel.Alerts.label(NotificationManager.IMPORTANCE_DEFAULT, true))
        assertEquals("Muted", ReplyChannel.Alerts.label(NotificationManager.IMPORTANCE_HIGH, false))
        assertEquals("On", ReplyChannel.Progress.label(NotificationManager.IMPORTANCE_LOW, false))
    }
}
