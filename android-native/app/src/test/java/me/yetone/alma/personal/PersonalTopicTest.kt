package me.yetone.alma.personal

import me.yetone.alma.chat.ComposerDrafts
import me.yetone.alma.support.JsonValue
import me.yetone.alma.support.KeyValue
import me.yetone.alma.support.PairingScoped
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test

/** Alma starts a new conversation when the topic has changed (port of PersonalTopicTests.swift). */
class PersonalTopicTest {
    private class Memory : KeyValue {
        val map = HashMap<String, String>()
        override fun get(key: String) = map[key]
        override fun set(key: String, value: String?) { if (value == null) map.remove(key) else map[key] = value }
        override fun contains(key: String) = map.containsKey(key)
    }

    private lateinit var saved: KeyValue

    @Before fun swap() { saved = PairingScoped.store; PairingScoped.store = Memory() }
    @After fun restore() { PairingScoped.store = saved }

    @Test fun whatIsTypedGoesAlong() {
        ComposerDrafts.save("mac", "old", "half a sen")
        AlmaMain.moveDraft("mac", "old", "new")
        assertEquals("half a sen", ComposerDrafts.load("mac", "new"))
        assertFalse(ComposerDrafts.hasDraft("mac", "old"))
    }

    @Test fun wordsInTheNewOneStay() {
        ComposerDrafts.save("mac", "old", "old words")
        ComposerDrafts.save("mac", "new", "new words")
        AlmaMain.moveDraft("mac", "old", "new")
        assertEquals("new words", ComposerDrafts.load("mac", "new"))
        assertEquals("old words", ComposerDrafts.load("mac", "old"))
    }

    @Test fun theSettingIsOffUntilAskedFor() {
        assertFalse(PersonalRules.from(JsonValue.parse("{}")).newTopics)
        assertTrue(PersonalRules.from(JsonValue.parse("""{"newTopics":true}""")).newTopics)
    }
}
