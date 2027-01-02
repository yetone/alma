package me.yetone.alma.chat

import me.yetone.alma.artifacts.ASRModel
import me.yetone.alma.support.ErrorDisclosure
import org.junit.Assert.*
import org.junit.Test

class UXPrinciplesTest {
    // Coyote Time + Liveness: Stop ↔ Send
    @Test fun stopSendGuardExplicitStopAndPatience() {
        val g = StopSendGuard()
        val t0 = 10_000L

        assertTrue(g.beginStop(isGenerating = true, nowMs = t0))
        assertTrue(g.isStopping(isGenerating = true, nowMs = t0))
        // Duplicate tap within patience is ignored.
        assertFalse(g.beginStop(isGenerating = true, nowMs = t0 + 500L))

        // Past patience (liveness): Stop is offered again.
        assertFalse(g.isStopping(isGenerating = true, nowMs = t0 + StopSendGuard.STOP_PATIENCE_MS))

        // Turn ends after Stop: newly-morphed Send button is guarded for STOP_GUARD_MS.
        val tEnd = t0 + 1_000L
        g.generationChanged(wasGenerating = true, isGenerating = false, nowMs = tEnd)
        assertFalse(g.isStopping(isGenerating = false, nowMs = tEnd))
        assertTrue(g.isTapGuarded(isGenerating = false, nowMs = tEnd + 200L))
        assertFalse(g.isTapGuarded(isGenerating = false, nowMs = tEnd + StopSendGuard.STOP_GUARD_MS + 10L))
    }

    @Test fun stopSendGuardNaturalTurnEndCoyote() {
        val g = StopSendGuard()
        val t0 = 20_000L

        g.generationChanged(wasGenerating = true, isGenerating = false, nowMs = t0)
        assertTrue(g.isTapGuarded(isGenerating = false, nowMs = t0 + 150L))
        assertFalse(g.isTapGuarded(isGenerating = false, nowMs = t0 + StopSendGuard.NATURAL_END_GUARD_MS + 10L))
    }

    // Coyote Time: Hold-to-Talk Aim Lift-off
    @Test fun holdToTalkAimCoyotePreservesCancelOnLiftJitter() {
        val c = HoldToTalk.AimCoyote()
        val t0 = 30_000L

        c.record(HoldToTalk.Aim.CancelButton, nowMs = t0)
        assertEquals(HoldToTalk.Aim.CancelButton, c.resolve(HoldToTalk.Aim.None, nowMs = t0 + 80L))
        assertEquals(HoldToTalk.Aim.None, c.resolve(HoldToTalk.Aim.None, nowMs = t0 + 150L))
        assertEquals(HoldToTalk.Aim.EditButton, c.resolve(HoldToTalk.Aim.EditButton, nowMs = t0 + 50L))
    }

    // Progressive Disclosure: Error Formatting
    @Test fun errorDisclosureSplitsRawPayloadsAndKeepsShortPlain() {
        val short = ErrorDisclosure.split("Model not found")
        assertEquals("Model not found", short.headline)
        assertNull(short.detail)

        val raw429 = """HTTP 429: {"error":{"type":"rate_limit_error","message":"Rate limit exceeded"}}"""
        val split429 = ErrorDisclosure.split(raw429)
        assertTrue(split429.headline.contains("Rate limit"))
        assertEquals(raw429, split429.detail)

        val multi = "Upstream failure\n  at socket.ts:91"
        val splitMulti = ErrorDisclosure.split(multi)
        assertEquals("Upstream failure", splitMulti.headline)
        assertEquals(multi, splitMulti.detail)
    }

    // Vacuously True Guards
    @Test fun activityPhaseEmptyIsNotVacuouslySettled() {
        val empty = ActivityPhase(ActivityPhase.Kind.Running, emptyList())
        assertFalse("empty phase must not be vacuously settled", empty.settled)
    }

    @Test fun asrModelEmptyFilesIsNotVacuouslyInstalled() {
        val empty = ASRModel(id = "empty", title = "Empty", repo = "test/empty", mirror = "", folder = "Empty", files = emptyList())
        assertFalse("model with zero files must not be vacuously installed", empty.isInstalled)
    }

    @Test fun liveTranslateBlankTextNotVacuouslyTranslated() {
        assertFalse(LiveChunks.worthTranslating(""))
        assertFalse(LiveChunks.worthTranslating("   \n\t\n  "))
    }
}
