package me.yetone.alma.chat

import me.yetone.alma.support.JsonValue
import org.junit.Assert.assertEquals
import org.junit.Test
import java.time.Instant

class ReplySuggestionsTest {
    private fun msg(
        id: String,
        role: MessageRole,
        metadata: JsonValue = JsonValue.Obj(emptyMap()),
    ) = ChatMessage(
        id = id,
        threadId = "t1",
        role = role,
        parts = listOf(Part.from(JsonValue.of("type" to "text", "text" to "hello"))),
        metadata = MessageMetadata.of(metadata),
        createdAt = Instant.EPOCH,
    )

    @Test fun readsTrimmedDeduplicatedSuggestionsFromLastAssistant() {
        val assistant = msg(
            "a1",
            MessageRole.Assistant,
            JsonValue.of("suggestions" to listOf("  Agent 页 ", "", "Ship 按钮在", "agent 页", "Claude / Codex / agy", "Extra")),
        )
        assertEquals(
            listOf("Agent 页", "Ship 按钮在", "Claude / Codex / agy"),
            ReplySuggestions.forMessages(listOf(msg("u1", MessageRole.User), assistant)),
        )
    }

    @Test fun returnsEmptyWhenUserSpokeAfterAssistant() {
        val assistant = msg(
            "a1",
            MessageRole.Assistant,
            JsonValue.of("suggestions" to listOf("A", "B")),
        )
        assertEquals(
            emptyList<String>(),
            ReplySuggestions.forMessages(listOf(assistant, msg("u2", MessageRole.User))),
        )
    }

    @Test fun skipsCompactionIndicatorAndHandlesMissingOrInvalidField() {
        val assistant = msg(
            "a1",
            MessageRole.Assistant,
            JsonValue.of("suggestions" to listOf("Option 1", "Option 2")),
        )
        val compaction = msg(
            "c1",
            MessageRole.Assistant,
            JsonValue.of("isCompactionIndicator" to true),
        )
        assertEquals(
            listOf("Option 1", "Option 2"),
            ReplySuggestions.forMessages(listOf(assistant, compaction)),
        )
        assertEquals(
            emptyList<String>(),
            ReplySuggestions.forMessages(listOf(msg("a2", MessageRole.Assistant, JsonValue.of("suggestions" to "not-an-array")))),
        )
        assertEquals(
            emptyList<String>(),
            ReplySuggestions.forMessages(emptyList()),
        )
    }

    @Test fun extractsInlineTagsAndPrefersThemOverMetadata() {
        val text = "我可以做下面几件事：\n<reply_suggestion>跑单测</reply_suggestion>\n<bot_suggest>打 Release 包\n跑单测\n看日志</bot_suggest>\n<reply_suggestion>多余一条</reply_suggestion>"
        val assistant = ChatMessage(
            id = "a1",
            threadId = "t1",
            role = MessageRole.Assistant,
            parts = listOf(Part.from(JsonValue.of("type" to "text", "text" to text))),
            metadata = MessageMetadata.of(JsonValue.of("suggestions" to listOf("Old fallback"))),
            createdAt = Instant.EPOCH,
        )
        assertEquals(
            listOf("跑单测", "打 Release 包", "看日志"),
            ReplySuggestions.forMessages(listOf(assistant)),
        )
        assertEquals("我可以做下面几件事：", ReplySuggestions.stripInline(text))
    }

    @Test fun hidesUnclosedStreamingTailAndIgnoresCodeBlocks() {
        assertEquals("正文", ReplySuggestions.stripInline("正文\n<reply_suggestion>还在流式"))
        assertEquals("正文", ReplySuggestions.stripInline("正文\n<reply_sug"))
        val codeExample = "示例：`<reply_suggestion>别提取</reply_suggestion>`\n```\n<bot_suggest>也别提</bot_suggest>\n```"
        assertEquals(emptyList<String>(), ReplySuggestions.extractInline(codeExample))
        assertEquals(codeExample, ReplySuggestions.stripInline(codeExample))
    }

    @Test fun stripsTrailingTagsAfterFencedAndInlineCode() {
        val sample = """
            ### 2. 手机端如何隐藏标签和内容
            ```kotlin
            private val tagRe = Regex("<reply_suggestion>")
            ```
            - 桌面端 / iOS 要同步隐藏，把同一套 `extractInline()` / `stripInline()` 挂到对应这几个出口就行。

            <reply_suggestion>同步给ios-native也加上</reply_suggestion>
            <reply_suggestion>提交android-native改动</reply_suggestion>
            <reply_suggestion>清理临时APK</reply_suggestion>
        """.trimIndent()
        assertEquals(
            listOf("同步给ios-native也加上", "提交android-native改动", "清理临时APK"),
            ReplySuggestions.extractInline(sample),
        )
        val stripped = ReplySuggestions.stripInline(sample)
        assertEquals(false, stripped.contains("<reply_suggestion>同步"))
        assertEquals(true, stripped.contains("private val tagRe = Regex(\"<reply_suggestion>\")"))
        assertEquals(true, stripped.endsWith("挂到对应这几个出口就行。"))
    }
}
