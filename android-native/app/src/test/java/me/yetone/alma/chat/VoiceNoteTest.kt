package me.yetone.alma.chat

import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import me.yetone.alma.support.JsonValue
import me.yetone.alma.support.KeyValue
import me.yetone.alma.support.PairingScoped
import org.junit.After
import org.junit.Assert.*
import org.junit.Before
import org.junit.Test

/**
 * Voice messages: `metadata.voice` as the Mac stores it, the waveform the
 * phone records, where the audio is fetched from, and the voice riding a
 * send through Retry and the outbox.
 */
class VoiceNoteTest {
    private class Memory : KeyValue {
        val map = HashMap<String, String>()
        override fun get(key: String) = map[key]
        override fun set(key: String, value: String?) { if (value == null) map.remove(key) else map[key] = value }
        override fun contains(key: String) = map.containsKey(key)
    }

    private lateinit var saved: KeyValue

    @Before fun swap() { saved = PairingScoped.store; PairingScoped.store = Memory() }
    @After fun restore() { PairingScoped.store = saved }

    // Decoding

    @Test fun decodesTheMacsVoiceMetadata() {
        val meta = MessageMetadata.of(JsonValue.parse(
            """{"optimisticId":"o1","voice":{"url":"/api/gallery/cache/attachment-1.m4a","mediaType":"audio/mp4","durationMs":4200,"waveform":[0,0.5,1]}}""",
        ))
        val v = meta.voice!!
        assertEquals("/api/gallery/cache/attachment-1.m4a", v.url)
        assertEquals("audio/mp4", v.mediaType)
        assertEquals(4200L, v.durationMs)
        assertEquals(listOf(0f, 0.5f, 1f), v.waveform)
    }

    @Test fun noVoiceWithoutAUrl() {
        assertNull(MessageMetadata.of(JsonValue.parse("""{"voice":{"durationMs":10}}""")).voice)
        assertNull(MessageMetadata.of(JsonValue.parse("""{"voice":{"url":""}}""")).voice)
        assertNull(MessageMetadata().voice)
    }

    @Test fun badValuesAreTamed() {
        val v = VoiceNote.from(JsonValue.parse("""{"url":"/a.m4a","durationMs":-5,"waveform":[-1,2,"x",0.3]}"""))!!
        assertEquals("audio/mp4", v.mediaType)
        assertEquals(0L, v.durationMs)
        assertEquals(listOf(0f, 1f, 0.3f), v.waveform)
    }

    @Test fun anOverlongWaveformIsSqueezedTo64() {
        val many = JsonValue.of("url" to "/a.m4a", "waveform" to List(200) { (it % 10) / 10.0 })
        assertEquals(64, VoiceNote.from(many)!!.waveform.size)
    }

    @Test fun roundTripsThroughJson() {
        val v = VoiceNote("/api/gallery/cache/x.m4a", "audio/wav", 1234, listOf(0.1f, 0.9f))
        assertEquals(v, VoiceNote.from(JsonValue.parse(v.json.text)))
    }

    @Test fun anOptimisticMessageCarriesItsVoiceAndReply() {
        val reply = ReplyTo("m1", "t1", MessageRole.Assistant, "hi")
        val v = VoiceNote("file:///data/voice.m4a", "audio/mp4", 900, listOf(0.5f))
        val m = ChatMessage.optimistic("optimistic-1", "t1", "hello", emptyList(), reply, v)
        assertEquals(v, m.metadata.voice)
        assertEquals("m1", m.metadata.replyTo?.messageId)
    }

    @Test fun aLaterMetadataMergeBringsTheAssistantsVoice() {
        val before = MessageMetadata.of(JsonValue.parse("""{"slotId":"s1"}"""))
        assertNull(before.voice)
        val after = before.merge(JsonValue.parse("""{"voice":{"url":"/api/gallery/cache/r.m4a","durationMs":0,"waveform":[]}}""")!!)
        assertEquals("s1", after.slotId)
        assertEquals("/api/gallery/cache/r.m4a", after.voice?.url)
        assertEquals(0L, after.voice?.durationMs)
        assertTrue(after.voice!!.waveform.isEmpty())
    }

    // Where the audio comes from

    @Test fun serverUrlsResolveLikeImages() {
        assertEquals("/api/gallery/cache/a.m4a", VoiceNote.serverPath("/api/gallery/cache/a.m4a"))
        assertEquals("/api/gallery/cache/a.m4a", VoiceNote.serverPath("http://localhost:23001/api/gallery/cache/a.m4a"))
        assertEquals("/api/gallery/cache/a.m4a", VoiceNote.serverPath("http://127.0.0.1:23001/api/gallery/cache/a.m4a"))
        assertNull(VoiceNote.serverPath("file:///data/user/0/me.yetone.alma/files/voice-notes/v.m4a"))
        assertNull(VoiceNote.serverPath("https://example.com/a.m4a"))
    }

    @Test fun phoneFilesAreLocal() {
        assertEquals("/data/v.m4a", VoiceNote.localFile("file:///data/v.m4a"))
        assertEquals("/data/v.m4a", VoiceNote.localFile("/data/v.m4a"))
        assertNull(VoiceNote.localFile("/api/gallery/cache/a.m4a"))
        assertNull(VoiceNote.localFile("http://localhost:23001/api/gallery/cache/a.m4a"))
        assertTrue(VoiceNote("file:///data/v.m4a", "audio/mp4", 0, emptyList()).isLocal)
    }

    @Test fun clockReadsMinutesAndSeconds() {
        assertEquals("0:00", VoiceNote.clock(0))
        assertEquals("0:04", VoiceNote.clock(4999))
        assertEquals("1:23", VoiceNote.clock(83_000))
        assertEquals("12:05", VoiceNote.clock(725_000))
        assertEquals("0:00", VoiceNote.clock(-10))
    }

    // Waveforms

    @Test fun downsampleKeepsPeaks() {
        val levels = List(640) { if (it == 333) 1f else 0.1f }
        val out = Waveform.downsample(levels, 64)
        assertEquals(64, out.size)
        assertEquals(1f, out.max(), 0f)
        assertEquals(1, out.count { it == 1f })
    }

    @Test fun shortRunsAreLeftAlone() {
        assertEquals(listOf(0.2f, 0.4f), Waveform.downsample(listOf(0.2f, 0.4f)))
        assertTrue(Waveform.downsample(emptyList()).isEmpty())
        assertEquals(64, Waveform.downsample(List(65) { 0.5f }).size)
    }

    @Test fun resampleFitsTheCapsule() {
        assertEquals(List(30) { 0f }, Waveform.resample(emptyList(), 30))
        assertEquals(30, Waveform.resample(List(64) { 0.5f }, 30).size)
        val stretched = Waveform.resample(listOf(0f, 1f), 4)
        assertEquals(listOf(0f, 0f, 1f, 1f), stretched)
    }

    @Test fun normalisedLiftsQuietSpeechButNotSilence() {
        assertEquals(listOf(0.5f, 1f), Waveform.normalized(listOf(0.2f, 0.4f)).map { Math.round(it * 100) / 100f })
        assertEquals(listOf(0f, 0f), Waveform.normalized(listOf(0.01f, 0.0f)))
    }

    @Test fun meterTakesALevelEvery50ms() {
        val meter = WaveformMeter(800)
        val loud = ShortArray(1024) { if (it % 2 == 0) 12000 else -12000 }
        val quiet = ShortArray(1024)
        repeat(8) { meter.feed(loud, loud.size) } // 8192 samples: 10 windows + a remainder
        repeat(8) { meter.feed(quiet, quiet.size) }
        val w = meter.waveform()
        assertTrue(w.size in 20..21)
        assertEquals(1f, w.first(), 0.001f)
        assertEquals(0f, w.last(), 0.001f)
    }

    @Test fun meterLevelScale() {
        assertEquals(0f, WaveformMeter.level(0.0), 0f)
        assertEquals(0f, WaveformMeter.level(0.001), 0f) // -60 dB
        assertEquals(1f, WaveformMeter.level(1.0), 0f)
        assertTrue(WaveformMeter.level(0.05) in 0.3f..0.7f) // ~-26 dB, speech
    }

    // Sending

    @Test fun voiceSendKeepsBothCopies() {
        val v = VoiceSend("/data/v.m4a", 3000, listOf(0.2f, 0.8f))
        assertEquals("file:///data/v.m4a", v.local.url)
        assertNull(v.server)
        val up = v.copy(url = "/api/gallery/cache/attachment-9.m4a")
        assertEquals(VoiceNote("/api/gallery/cache/attachment-9.m4a", "audio/mp4", 3000, listOf(0.2f, 0.8f)), up.server)
        assertEquals(up, VoiceSend.from(JsonValue.parse(up.json.text)))
        assertEquals(v, VoiceSend.from(JsonValue.parse(v.json.text)))
    }

    @Test fun theOutboxKeepsTheVoice() {
        val v = VoiceSend("/data/v.m4a", 3000, listOf(0.5f), url = "/api/gallery/cache/a.m4a")
        SendOutbox.put("mac", "t1", "optimistic-1", "remind me at nine", voice = v)
        SendOutbox.put("mac", "t1", "optimistic-2", "plain")
        val entries = SendOutbox.entries("mac", "t1")
        assertEquals(v, entries.first { it.id == "optimistic-1" }.voice)
        assertNull(entries.first { it.id == "optimistic-2" }.voice)
        // A switch holds it without losing the audio.
        SendOutbox.hold("mac", "t1", "optimistic-1", "remind me at nine")
        val held = SendOutbox.entries("mac", "t1").first { it.id == "optimistic-1" }
        assertTrue(held.held)
        assertEquals(v, held.voice)
    }

    @Test fun anOldOutboxStillReads() {
        val old = """{"t1":[{"id":"o1","text":"hi","at":"2026-11-09T00:00:00Z"}]}"""
        val e = SendOutbox.decode(old)["t1"]!!.single()
        assertEquals("hi", e.text)
        assertNull(e.voice)
    }

    // Hold to talk

    @Test fun lettingGoDecides() {
        assertEquals(HoldToTalk.Outcome.TooShort, HoldToTalk.outcome(HoldToTalk.Aim.None, 300))
        assertEquals(HoldToTalk.Outcome.Send, HoldToTalk.outcome(HoldToTalk.Aim.None, 1200))
        assertEquals(HoldToTalk.Outcome.Cancel, HoldToTalk.outcome(HoldToTalk.Aim.SlideCancel, 1200))
        assertEquals(HoldToTalk.Outcome.Cancel, HoldToTalk.outcome(HoldToTalk.Aim.CancelButton, 200))
        assertEquals(HoldToTalk.Outcome.Edit, HoldToTalk.outcome(HoldToTalk.Aim.EditButton, 1200))
    }

    // A hold that said nothing brings up the field's Paste when the
    // clipboard has text: the long press was likely after Paste (Discord:
    // Blues). Keyboard down, holding the empty field only ever talked.
    @Test fun aSilentHoldOffersPaste() {
        assertTrue(HoldToTalk.PASTE_HOLD_MS > HoldToTalk.MINIMUM_HOLD_MS)
        val src = java.io.File("src/main/java/me/yetone/alma/chat/ComposerView.kt").readText()
        val tooShort = src.substringAfter("HoldToTalk.Outcome.TooShort ->").substringBefore("}")
        assertTrue(tooShort, "offerPaste()" in tooShort)
        // A longer hold, or one with nothing to paste, says no words came.
        assertTrue("if (heldMs >= HoldToTalk.PASTE_HOLD_MS || !offerPaste()) sayNothingHeard()" in src)
        val offer = src.substringAfter("fun offerPaste()").substringBefore("fun endHold()")
        assertTrue("clipboardHasText(clip)" in offer)
        assertTrue("text.isNotEmpty()" in offer)
    }

    @Test fun aimFollowsTheFinger() {
        val cancel = Rect(0f, 0f, 100f, 44f)
        val edit = Rect(110f, 0f, 210f, 44f)
        fun aim(x: Float, y: Float, dy: Float) = HoldToTalk.aim(Offset(x, y), dy, 60f, cancel, edit, 8f)
        assertEquals(HoldToTalk.Aim.None, aim(50f, 300f, -20f))
        assertEquals(HoldToTalk.Aim.SlideCancel, aim(50f, 200f, -80f))
        assertEquals(HoldToTalk.Aim.CancelButton, aim(50f, 20f, -280f))
        assertEquals(HoldToTalk.Aim.EditButton, aim(150f, 48f, -250f))
        assertEquals(HoldToTalk.Aim.None, HoldToTalk.aim(Offset(50f, 20f), -10f, 60f, null, null, 8f))
    }

    // The panel (Alex, Discord): Cancel, Edit, Polish over a semicircle.

    @Test fun letGoOnPolishPolishes() {
        assertEquals(HoldToTalk.Outcome.Polish, HoldToTalk.outcome(HoldToTalk.Aim.PolishButton, 1200))
        assertEquals(HoldToTalk.Outcome.Polish, HoldToTalk.outcome(HoldToTalk.Aim.PolishButton, 200))
    }

    @Test fun thePanelsThreeButtons() {
        val cancel = Rect(20f, 400f, 84f, 464f)
        val edit = Rect(160f, 400f, 224f, 464f)
        val polish = Rect(300f, 400f, 364f, 464f)
        fun aim(x: Float, y: Float) = HoldToTalk.aim(Offset(x, y), -300f, 60f, cancel, edit, 8f, polish, null)
        assertEquals(HoldToTalk.Aim.CancelButton, aim(50f, 430f))
        assertEquals(HoldToTalk.Aim.EditButton, aim(190f, 430f))
        assertEquals(HoldToTalk.Aim.PolishButton, aim(330f, 430f))
        assertEquals(HoldToTalk.Aim.SlideCancel, aim(120f, 430f))
    }

    @Test fun insideTheSemicircleSendsOutsideItCancels() {
        // The ellipse the semicircle is the top half of: 520 wide, 400 high, centred at (200, 900).
        val arc = Rect(-60f, 700f, 460f, 1100f)
        fun aim(x: Float, y: Float, dy: Float) = HoldToTalk.aim(Offset(x, y), dy, 60f, null, null, 8f, null, arc)
        // Risen well past the cancel line, still in the semicircle: sends.
        assertEquals(HoldToTalk.Aim.None, aim(200f, 720f, -120f))
        // Out of it, off the buttons: cancels.
        assertEquals(HoldToTalk.Aim.SlideCancel, aim(200f, 650f, -200f))
        // Its corner lies outside the ellipse, though inside its frame.
        assertEquals(HoldToTalk.Aim.SlideCancel, aim(-40f, 720f, -120f))
        assertTrue(HoldToTalk.inEllipse(arc, Offset(200f, 900f)))
        assertFalse(HoldToTalk.inEllipse(arc, Offset(-50f, 705f)))
    }

    @Test fun theCoyoteRemembersPolish() {
        val c = HoldToTalk.AimCoyote()
        c.record(HoldToTalk.Aim.PolishButton, nowMs = 1000L)
        assertEquals(HoldToTalk.Aim.PolishButton, c.resolve(HoldToTalk.Aim.None, nowMs = 1080L))
        assertEquals(HoldToTalk.Aim.None, c.resolve(HoldToTalk.Aim.None, nowMs = 1200L))
    }
}
