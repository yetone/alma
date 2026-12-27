package me.yetone.alma.personal

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.runBlocking
import me.yetone.alma.networking.AlmaApi
import me.yetone.alma.networking.Backend
import me.yetone.alma.networking.BackendSocket
import me.yetone.alma.networking.HttpResponse
import me.yetone.alma.relay.RelayResponseHead
import me.yetone.alma.relay.TunnelBody
import me.yetone.alma.support.JsonValue
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/** A bot's own picture keeps its face in the token (port of BotPictureTests.swift). */
class BotPictureTokenTest {
    private val id = "0123456789abcdef0123456789abcdef"
    private val idB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

    private fun botJson(
        id: String = "alma",
        isDefault: Boolean = true,
        enabled: Boolean = true,
        avatar: String? = null,
    ): String {
        val av = if (avatar == null) "" else ""","avatar":"$avatar""""
        return """{"id":"$id","slug":"$id","name":"$id","isDefault":$isDefault,"enabled":$enabled$av}"""
    }

    @Test fun theTokenKeepsTheFace() {
        val full = "f:cloud:happy:$id"
        val spec = BotAvatarSpec.resolve(full, "x")
        assertEquals(id, spec.picture)
        assertEquals(BotAvatarShape.byId("cloud"), spec.shape)
        assertEquals(BotAvatarExpr.byId("happy"), spec.expr)
        assertEquals(full, spec.token)
        assertEquals("f:cloud:happy", BotAvatarSpec.resolve("f:cloud:happy", "x").token)
        for (bad in listOf("f:cloud:happy:../soul", "f:cloud:happy:", "f:cloud:happy:${id.uppercase()}", "f:cloud:happy:$id:x")) {
            assertEquals(bad, "", BotAvatarSpec.resolve(bad, "x").picture)
        }
    }

    @Test fun keptOnDiskUnderItsName() {
        assertTrue(AlmaApi.isImmutable(BotPicture.path(id)))
    }

    @Test fun defaultBotPictureId() {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Unconfined)
        fun modelWith(vararg bots: String): BotsModel = BotsModel(scope).apply {
            note = {}
            restore(JsonValue.parse("""{"bots":[${bots.joinToString(",")}]}"""))
        }

        val full = "f:pebble:calm:$id"
        assertNull(BotsModel(scope).defaultPictureId)
        assertNull(modelWith(botJson(avatar = null)).defaultPictureId)
        assertNull(modelWith(botJson("writer", isDefault = false, avatar = full), botJson(avatar = "f:pebble:calm")).defaultPictureId)
        assertNull(modelWith(botJson(avatar = "🦊")).defaultPictureId)
        assertNull(modelWith(botJson(avatar = "f:pebble:calm:invalid")).defaultPictureId)
        assertNull(modelWith(botJson(avatar = "$full:extra")).defaultPictureId)
        assertNull(modelWith(botJson(enabled = false, avatar = full)).defaultPictureId)
        assertEquals(id, modelWith(botJson(avatar = full)).defaultPictureId)
    }

    @Test fun defaultBotPictureIdUpdatesAcrossRefreshes() = runBlocking {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Unconfined)
        val model = BotsModel(scope).apply { note = {} }
        var currentBots = """{"bots":[${botJson(avatar = "f:pebble:calm:$id")}]}"""
        val api = AlmaApi(object : Backend {
            override val displayName = "Test"
            override val isEncrypted = false
            override suspend fun request(method: String, path: String, headers: Map<String, String>, body: ByteArray?): HttpResponse {
                val json = when {
                    path.startsWith("/api/bots") -> currentBots
                    path == "/api/rooms" -> """{"rooms":[]}"""
                    path == "/api/groups/targets" -> """{"targets":[],"memberships":[],"bindings":[]}"""
                    else -> return HttpResponse(404, emptyMap(), "{}".toByteArray())
                }
                return HttpResponse(200, mapOf("content-type" to "application/json"), json.toByteArray())
            }
            override suspend fun stream(method: String, path: String, headers: Map<String, String>, body: ByteArray?): Pair<RelayResponseHead, TunnelBody> = error("unused")
            override suspend fun socket(path: String): BackendSocket = error("unused")
            override suspend fun shutdown() = Unit
        })

        assertTrue(model.refresh(api))
        assertEquals(id, model.defaultPictureId)

        currentBots = """{"bots":[${botJson(avatar = "f:pebble:calm:$idB")}]}"""
        assertTrue(model.refresh(api))
        assertEquals(idB, model.defaultPictureId)

        currentBots = """{"bots":[${botJson(avatar = "f:pebble:calm")}]}"""
        assertTrue(model.refresh(api))
        assertNull(model.defaultPictureId)
    }
}
