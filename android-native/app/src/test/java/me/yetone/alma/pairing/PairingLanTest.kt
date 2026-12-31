package me.yetone.alma.pairing

import java.net.URLEncoder
import me.yetone.alma.relay.LanCandidates
import me.yetone.alma.relay.RouteMemory
import me.yetone.alma.support.JsonValue
import org.junit.Assert.*
import org.junit.Test

class PairingLanTest {
    private val base = "alma://connect?u=https%3A%2F%2Frelay.example%2Fprefix&k=a+b&e2e=1"
    private fun hint(json: String) = "&lan=" + URLEncoder.encode(json, "UTF-8")
    private val good = hint("""{"port":23019,"hosts":["Mac.local","30.172.1.2"]}""")

    @Test fun publicRoadDetectionKeepsLocalEnterpriseAddress() {
        val host = "30.172.1.2"
        val refreshed = LanCandidates(23019, listOf(host), publicHosts = listOf(host, "203.0.114.1"))
        assertFalse(refreshed.usePublicRoad(host, wasRemote = false))
        assertTrue(refreshed.usePublicRoad(host, wasRemote = true))
        assertTrue(refreshed.usePublicRoad("203.0.114.1", wasRemote = false))
    }

    @Test fun parsesLanOnlyLinkWithoutRelayUrl() {
        val local = PairingLink.parse("alma://connect?k=abc&e2e=1" + good)!!
        assertTrue(local.isLanOnly)
        assertEquals(PairingLink.LAN_ONLY_TARGET, local.target)
        assertEquals("Local network", local.host)
        assertNull(PairingPresenceProbe.url(local))
        assertNull(PairingLink.parse("alma://connect?k=abc&e2e=1"))
        val loopbackRelay = PairingLink.parse("alma://connect?u=http%3A%2F%2F127.0.0.1%3A1&k=abc&e2e=1" + good)!!
        assertFalse(loopbackRelay.isLanOnly)
        assertEquals("127.0.0.1", loopbackRelay.host)
    }

    @Test fun onlyNewLanEndpointsCountAsChanged() {
        val link = PairingLink.parse(base + good)!!
        val old = LanCandidates(23019, listOf("30.172.1.2", "mac.local"), tailnet = listOf("100.64.0.1"))
        assertTrue(link.changesLan(null))
        assertTrue(link.changesLan(old.copy(port = 23020)))
        assertTrue(link.changesLan(old.copy(hosts = listOf("old.local"))))
        assertFalse(link.changesLan(old))
        assertFalse(PairingLink.parse(base)!!.changesLan(old))
        assertFalse(PairingLink.parse("alma://connect?k=abc&e2e=1" + good)!!.changesLan(null))
    }

    @Test fun forgetRelayKeepsDirectRoads() {
        val entries = mapOf(
            "home" to JsonValue.of("route" to "direct", "host" to "192.168.1.5", "at" to 1),
            "cafe" to JsonValue.of("route" to "relay", "host" to null, "at" to 2),
        )
        val kept = RouteMemory.withoutRelay(entries)
        assertEquals(setOf("home"), kept.keys)
        assertEquals("direct", kept["home"]?.get("route")?.string)
    }

    @Test fun scanPreservesRelayAndCode() {
        val link = PairingLink.parse(base + good)!!
        assertEquals("https://relay.example/prefix", link.target.toString())
        assertEquals("a+b", link.code)
        assertTrue(link.e2e)
        assertEquals(LanCandidates(23019, listOf("Mac.local", "30.172.1.2")), link.lan)
    }

    @Test fun filtersDeduplicatesAndCapsLanHosts() {
        val mixed = hint("""{"port":23019,"hosts":["Mac.local","mac.LOCAL","127.0.0.1","169.254.1.2","example.org","10.0.0.1","192.168.1.2","30.172.1.7","100.64.0.1"]}""")
        val lan = PairingLink.parse(base + mixed)!!.lan!!
        assertEquals(listOf("Mac.local", "10.0.0.1", "192.168.1.2", "30.172.1.7"), lan.hosts)
    }

    @Test fun ignoresHintWhenUnencryptedOrMalformed() {
        for (url in listOf(
            base.replace("e2e=1", "e2e=0") + good,
            base.substringBefore("&k") + good,
            base + "&lan=" + URLEncoder.encode("not-json", "UTF-8"),
            base + "&lan=" + URLEncoder.encode("""{"port":0,"hosts":["Mac.local"]}""", "UTF-8"),
            base + "&lan=" + URLEncoder.encode("""{"port":23019,"hosts":["127.0.0.1"]}""", "UTF-8"),
        )) {
            val link = PairingLink.parse(url)!!
            assertNull(link.lan)
        }
    }
}
