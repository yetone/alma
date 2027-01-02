package me.yetone.alma.chat

import me.yetone.alma.support.JsonValue
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

/**
 * Discord (flyingcrp): the "/" list could only be got rid of by deleting
 * the "/". A closed list stays closed while the same "/" is typed after,
 * and a fresh "/" opens it again. As on iOS (ComposerSlashDismissTests).
 */
class ComposerSlashDismissTest {
    @Test fun opensForASlashNobodyClosed() {
        val (trigger, closed) = ComposerTrigger.open("/", null)
        assertEquals(ComposerTrigger.Slash("", 0), trigger)
        assertNull(closed)
    }

    @Test fun closedSlashStaysClosedWhileTypingOn() {
        assertNull(ComposerTrigger.open("/", 0).first)
        val (trigger, closed) = ComposerTrigger.open("/hello", 0)
        assertNull(trigger)
        assertEquals(0, closed)
    }

    @Test fun deletingTheSlashForgetsItSoAFreshOneOpens() {
        val (trigger, closed) = ComposerTrigger.open("", 0)
        assertNull(trigger)
        assertNull(closed)
        assertEquals(ComposerTrigger.Slash("", 0), ComposerTrigger.open("/", closed).first)
    }

    @Test fun aNewSlashLaterInTheDraftOpens() {
        assertEquals(ComposerTrigger.Slash("", 3), ComposerTrigger.open("/x /", 0).first)
    }

    @Test fun anAtRunIsNotAffected() {
        assertEquals(ComposerTrigger.At("ab", 0), ComposerTrigger.open("@ab", 0).first)
    }

    @Test fun aClosedAtStaysClosedWhileTypingOn() {
        fun read(text: String, closed: Int?, labels: List<String> = emptyList()) =
            ComposerTrigger.openAt(ComposerTrigger.detect(text), closed, labels)
        assertEquals(ComposerTrigger.At("al", 4), read("ask @al", null).first)
        var closed: Int? = 4
        for (typed in listOf("ask @al", "ask @ali", "ask @alic", "ask @alic ")) {
            val now = read(typed, closed)
            assertNull(typed, now.first)
            closed = now.second
        }
        assertNull("forgotten with the @", read("ask ", closed).second)
        assertEquals(ComposerTrigger.At("", 8), read("ask @al @", closed).first)
        // A picked reference opens nothing, until its label is cut short.
        val picked = read("ask @main.go ", 4, listOf("main.go"))
        assertNull(picked.first)
        assertEquals(ComposerTrigger.At("main.g", 4), read("ask @main.g", picked.second).first)
    }

    /** Chinese, Japanese and Korean put no space before a "/" typed in the
     *  middle of a sentence (X: @zyh6036). */
    @Test fun aSlashRightAfterACjkWordOpens() {
        assertEquals(ComposerTrigger.Slash("", 5), ComposerTrigger.detect("帮我把这个/"))
        assertEquals(ComposerTrigger.Slash("pdf", 5), ComposerTrigger.detect("整理一下，/pdf"))
        assertEquals(ComposerTrigger.Slash("", 3), ComposerTrigger.detect("テスト/"))
        for (t in listOf("和/或", "打开/Users/me", "src/", "https://a.b/c", "https://例え.jp/a")) assertNull(t, ComposerTrigger.detect(t))
        assertEquals(ComposerTrigger.At("项目/re", 0), ComposerTrigger.detect("@项目/re"))
        assertEquals("帮我把这个" to "", ComposerTrigger.Slash("pd", 5).around("帮我把这个/pd"))
    }

    /** Its list matches names: "前端/end" is no skill "about the end". */
    @Test fun gluedSlashMatchesNamesOnly() {
        assertEquals(true, ComposerTrigger.glued("个/", 1))
        assertEquals(false, ComposerTrigger.glued("个 /", 2))
        assertEquals(false, ComposerTrigger.glued("/", 0))
        assertEquals(true, slashNames("to", "pdf-tools"))
        assertEquals(false, slashNames("ools", "pdf-tools"))
    }

    @Test fun slashMenuHidesRunbooksWithoutDisablingThem() {
        val hidden = SkillInfo.from(JsonValue.of("id" to "a", "name" to "runbook", "userInvocable" to false))!!
        val visible = SkillInfo.from(JsonValue.of("id" to "b", "name" to "pdf"))!!
        val disabled = SkillInfo.from(JsonValue.of("id" to "c", "name" to "docx", "enabled" to false, "userInvocable" to true))!!
        assertEquals(true, hidden.enabled)
        assertEquals(listOf(visible), listOf(hidden, visible, disabled).filter { it.showInSlashMenu })
    }

    /** A skill named with "/" is the message's: it goes out with it. */
    @Test fun aNamedSkillGoesWithTheMessage() {
        val pdf = SkillInfo("s1", "pdf", "", true)
        ComposerSkills.learn(listOf(pdf, SkillInfo("s2", "docx", "", true)))
        val (head, tail) = ComposerSkills.toggle(pdf, "帮我把这个", "合并")
        assertEquals("帮我把这个 <pdf> ", head)
        assertEquals(listOf(NamedSkill("s1", "pdf")), ComposerSkills.named(ComposerTrigger.join(head, tail)))
        assertEquals(emptyList<NamedSkill>(), ComposerSkills.named("a<pdf>b <none> 1 < 2"))
        val m = ChatMessage.optimistic("o", "t", "<pdf> x", emptyList(), skills = ComposerSkills.named("<pdf> x"))
        assertEquals(setOf("pdf"), m.metadata.slashSelectedSkills)
    }

    /** The way back for a chat an older version limited to one skill. */
    @Test fun aLimitedChatSaysSo() {
        val all = listOf(SkillInfo("s1", "pdf", "", true), SkillInfo("s2", "docx", "", true))
        assertEquals(listOf("pdf"), onlySkills(all, listOf("s1")))
        assertEquals(emptyList<String>(), onlySkills(all, listOf("s1", "s2")))
        assertEquals(emptyList<String>(), onlySkills(all, emptyList()))
        assertEquals(emptyList<String>(), onlySkills(null, listOf("s1")))
    }
}
