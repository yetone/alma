package me.yetone.alma.chat

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshots.Snapshot
import java.io.File
import kotlin.io.path.createTempDirectory
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.delay
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/** The Christmas music: when it plays, and what it makes way for. iOS:
 *  ChristmasMusicTests. */
@OptIn(ExperimentalCoroutinesApi::class)
class ChristmasMusicTest {
    private class Phone : ChristmasMusic.World {
        override var muted = false
        var others = false
        var silenced = false
        var talks by mutableStateOf(false)
        var online = true
        var fetchMs = 0L
        val fetches = mutableListOf<Boolean>()
        /** The phone's audio is still asked for. */
        var focused = false

        override fun occupied(asked: Boolean) = others || !asked && silenced
        override fun busy() = talks
        override suspend fun file(asked: Boolean): File? {
            fetches += asked
            delay(fetchMs)
            return if (online) File("tune") else null
        }
        override var playing = false
        override fun play(file: File) {
            assertFalse("twice", playing)
            playing = true
            focused = true
        }
        override fun pause(waiting: Boolean) {
            playing = false
            if (!waiting) focused = false
        }
    }

    private var christmas = true
    private val chat = Any()

    /** The music with a chat on screen, and the page there. */
    private fun play(body: TestScope.(ChristmasMusic, Phone) -> Unit) = runTest {
        val phone = Phone()
        val music = ChristmasMusic(phone, backgroundScope) { christmas }
        body(music, phone)
    }

    private fun TestScope.settle(ms: Long = 1000) {
        Snapshot.sendApplyNotifications()
        runCurrent()
        advanceTimeBy(ms)
        runCurrent()
    }

    @Test fun itPlaysWhileTheChatIsOnScreen() = play { music, phone ->
        assertTrue(music.isOn)
        settle()
        assertFalse("no chat yet", phone.playing)
        music.show(chat, true)
        settle(700)
        assertFalse("the page slides in first", phone.playing)
        settle(200)
        assertTrue(phone.playing)
        music.show(chat, false)
        assertFalse(phone.playing)
        assertFalse(phone.focused)
        music.show(chat, true)
        settle()
        assertTrue(phone.playing)
        music.front = false
        assertFalse("in the background", phone.playing)
        settle(200_000)
        assertFalse(phone.playing)
        music.front = true
        settle()
        assertTrue(phone.playing)
    }

    /** One page slides over another: the music goes on. */
    @Test fun fromOneChatToAnother() = play { music, phone ->
        music.show(chat, true)
        settle()
        val next = Any()
        music.show(next, true)
        music.show(chat, false)
        assertTrue(phone.playing)
        assertEquals(1, phone.fetches.size)
        music.show(next, false)
        assertFalse(phone.playing)
    }

    @Test fun onlyAtChristmas() = play { music, phone ->
        christmas = false
        music.show(chat, true)
        settle(120_000)
        assertFalse(phone.playing)
        assertTrue("nothing is fetched on another day", phone.fetches.isEmpty())
        christmas = true
        settle(62_000)
        assertTrue("half past six, with the chat open", phone.playing)
        christmas = false
        settle(62_000)
        assertFalse("and it ends", phone.playing)
    }

    @Test fun theSwitch() = play { music, phone ->
        music.show(chat, true)
        settle()
        music.toggle()
        assertFalse(music.isOn)
        assertFalse(phone.playing)
        assertTrue("kept", phone.muted)
        assertFalse(ChristmasMusic(phone, backgroundScope) { true }.isOn)
        music.show(chat, false)
        music.show(chat, true)
        settle(120_000)
        assertFalse("off is off", phone.playing)
        music.toggle()
        settle(1)
        assertTrue("at once", phone.playing)
        assertFalse(phone.muted)
    }

    /** A podcast goes on, or the ringer is silenced: the switch shows off,
     *  and a tap still plays. */
    @Test fun itNeverStartsOverSomethingElse() {
        for (silenced in listOf(true, false)) play { music, phone ->
            phone.silenced = silenced
            phone.others = !silenced
            music.show(chat, true)
            settle(120_000)
            assertFalse(phone.playing)
            assertFalse(music.isOn)
            assertTrue(phone.fetches.isEmpty())
            assertFalse("not the reader's choice", phone.muted)
            music.toggle()
            settle(1)
            assertTrue(music.isOn)
            assertTrue(phone.playing)
            music.toggle()
            music.toggle()
            music.show(chat, false)
            phone.silenced = false
            phone.others = false
            music.show(chat, true)
            settle()
            assertTrue(phone.playing)
        }
    }

    /** Something began while the tune was being fetched. */
    @Test fun aSlowFetch() = play { music, phone ->
        phone.fetchMs = 10_000
        music.show(chat, true)
        settle(5000)
        phone.others = true
        settle(10_000)
        assertFalse(phone.playing)
        assertFalse(music.isOn)
        assertEquals(1, phone.fetches.size)
    }

    @Test fun itMakesWayForAlmaItself() = play { music, phone ->
        music.show(chat, true)
        settle()
        phone.talks = true
        settle(1)
        assertFalse(phone.playing)
        assertTrue("only for a while", music.isOn)
        // The phone tells of Alma's own voice, too.
        music.hold()
        music.interrupt()
        assertTrue(music.isOn)
        settle(90_000)
        assertFalse(phone.playing)
        // Its last sound still rings.
        phone.others = true
        phone.talks = false
        settle()
        assertTrue(phone.playing)
    }

    @Test fun aCallAndTheHeadphones() = play { music, phone ->
        music.show(chat, true)
        settle()
        music.interrupt()
        assertFalse(phone.playing)
        settle(120_000)
        assertFalse(phone.playing)
        assertTrue("to hear it end", phone.focused)
        music.resume()
        settle()
        assertTrue(phone.playing)

        // Answered in the phone's own app, which may not say when it ends.
        music.interrupt()
        music.front = false
        assertFalse(phone.focused)
        music.front = true
        settle()
        assertTrue(phone.playing)

        // The headphones came out, or another app plays.
        music.hold()
        assertFalse(phone.playing)
        assertFalse(music.isOn)
        assertFalse(phone.muted)
        music.resume()
        settle(120_000)
        assertFalse(phone.playing)
        music.show(chat, false)
        music.show(chat, true)
        settle()
        assertTrue("the next visit", phone.playing)
    }

    @Test fun aTuneThatCouldNotBeFetched() = play { music, phone ->
        phone.online = false
        music.show(chat, true)
        settle()
        assertFalse(phone.playing)
        assertTrue(music.isOn)
        phone.online = true
        settle(62_000)
        assertTrue("tried again", phone.playing)
        assertEquals(listOf(false, false), phone.fetches)
    }

    /** A phone that played last Christmas holds another recording, under the
     *  name the tune's file had then: never that one again. */
    @Test fun lastYearsRecordingIsNotPlayed() {
        val caches = createTempDirectory("xmas").toFile()
        try {
            val old = File(caches, "christmas/jingle-bells.m4a").apply { parentFile!!.mkdirs(); writeText("old") }
            val file = ChristmasTune.place(caches)
            assertFalse(file.name == old.name)
            assertFalse(file.exists())
            assertFalse("it goes", old.exists())
            file.writeText("new")
            assertEquals(file, ChristmasTune.place(caches))
            assertTrue("the tune stays", file.exists())
        } finally {
            caches.deleteRecursively()
        }
    }
}
