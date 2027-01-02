package me.yetone.alma.pairing

import me.yetone.alma.support.JsonValue
import me.yetone.alma.support.KeyValue
import org.junit.Assert.*
import org.junit.Test
import java.net.URI
import java.time.Instant

/**
 * Discord (Been): one computer paired over the relay and over the LAN showed
 * twice in Your Devices under one name, both online. /api/health's
 * `deviceId` (or a shared connect code) tells it is one computer; the phone
 * keeps one row for it.
 */
class PairingFoldTest {
    private val relay = URI("https://relay.alma.now")
    private val lan = URI("http://192.168.1.9:23001")

    private fun relayPairing(id: String, code: String, at: Long, deviceId: String? = null, target: URI = relay) =
        Pairing(id, PairingLink(target, true, code), Instant.ofEpochSecond(at), "公司电脑", deviceId)

    private fun lanPairing(id: String, at: Long, deviceId: String?) =
        Pairing(id, PairingLink(lan, false, ""), Instant.ofEpochSecond(at), "公司电脑", deviceId)

    @Test fun theRelayAndTheLANOfOneComputerFoldIntoTheOneOnScreen() {
        val r = relayPairing("R", "code", 1, "dev-1")
        val l = lanPairing("L", 2, "dev-1")
        assertEquals(listOf("L" to "R"), PairingStore.duplicates(listOf(r, l), active = "R"))
        // Neither on screen: the newest stays.
        assertEquals(listOf("R" to "L"), PairingStore.duplicates(listOf(r, l), active = null))
    }

    @Test fun twoComputersWithOneNameStayTwo() {
        val a = relayPairing("A", "code-a", 1, "dev-a")
        val b = lanPairing("B", 2, "dev-b")
        assertTrue(PairingStore.duplicates(listOf(a, b), active = "A").isEmpty())
        // Not known yet: nothing is folded on the name alone.
        assertTrue(PairingStore.duplicates(listOf(relayPairing("A", "code-a", 1), lanPairing("B", 2, null)), active = "A").isEmpty())
    }

    @Test fun oneConnectCodeThroughTwoRelayAddressesIsOneComputer() {
        val a = relayPairing("A", "code", 1, target = URI("https://relay.example.com"))
        val b = relayPairing("B", "code", 2)
        assertEquals(listOf("A" to "B"), PairingStore.duplicates(listOf(a, b), active = "B"))
    }

    /**
     * alma-releases#1165: a name given on the phone stays through what the
     * computer says of itself, and through a fold of its two rows.
     */
    @Test fun aNameGivenOnThePhoneStaysWithItsComputer() {
        val map = HashMap<String, String>()
        val saved = PairingStore.store
        PairingStore.store = object : KeyValue {
            override fun get(key: String) = map[key]
            override fun set(key: String, value: String?) { if (value == null) map.remove(key) else map[key] = value }
            override fun contains(key: String) = map.containsKey(key)
        }
        try {
            fun row(id: String) = """{"id":"$id","target":"http://192.0.2.8:23001","e2e":false,"pairedAt":"2027-01-01T00:00:00Z","name":"MacBook Pro","deviceId":"dev-8"}"""
            map["pairings.v2"] = "[${row("A")},${row("B")}]"
            fun kept(id: String) = PairingStore.loadAll().first { it.id == id }
            assertEquals("MacBook Pro", kept("A").title)
            PairingStore.setAlias("Office", "A")
            PairingStore.setIdentity("MacBook Pro (2)", "dev-8", false, "A")
            assertEquals("Office", kept("A").title)
            assertEquals("MacBook Pro (2)", kept("A").ownName)
            // The row that stays takes the name, unless it has one of its own.
            PairingStore.handAlias(kept("A"), "B")
            assertEquals("Office", kept("B").title)
            PairingStore.setAlias("Home", "A")
            PairingStore.handAlias(kept("A"), "B")
            assertEquals("Office", kept("B").title)
            PairingStore.setAlias(null, "B")
            assertEquals("MacBook Pro", kept("B").title)
        } finally {
            PairingStore.store = saved
        }
    }

    @Test fun healthAnswersAreRead() {
        assertEquals(MacIdentity("公司电脑", "dev-1"), MacIdentity.of(JsonValue.parse("""{"status":"ok","name":" 公司电脑 ","deviceId":"dev-1"}""")))
        // An older server: no id.
        assertEquals(MacIdentity("Mac", null), MacIdentity.of(JsonValue.parse("""{"status":"ok","name":"Mac"}""")))
    }

    /** Kayphoon (Discord): a server with no desktop has nothing for Remote Desktop to show. */
    @Test fun aServerWithoutADesktopSaysSo() {
        fun of(json: String) = MacIdentity.of(JsonValue.parse(json))!!.noDisplay
        assertTrue(of("""{"status":"ok","display":false}"""))
        // A computer with one, and a server too old to say, keep it.
        assertFalse(of("""{"status":"ok","display":true}"""))
        assertFalse(of("""{"status":"ok"}"""))
    }
}
