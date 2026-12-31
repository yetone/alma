// The Mac's Remote Access screen shows a QR that encodes a deep link; the
// same link is what the user pastes when the camera route isn't available.
//
//   plaintext: alma://connect?u=<https relay connect URL>
//   encrypted: alma://connect?u=<relay origin>&k=<connect code>&e2e=1[&lan=<json>]
//   LAN-only:  alma://connect?k=<connect code>&e2e=1&lan=<json>

package me.yetone.alma.pairing

import me.yetone.alma.relay.Ipv4Subnet
import me.yetone.alma.relay.LanCandidateStore
import me.yetone.alma.relay.LanCandidates
import me.yetone.alma.relay.RelayCrypto
import me.yetone.alma.relay.RouteMemory
import me.yetone.alma.support.Defaults
import me.yetone.alma.support.JsonValue
import me.yetone.alma.support.Keychain
import me.yetone.alma.support.Iso
import java.net.URI
import java.net.URLDecoder
import java.time.Instant
import java.util.UUID

data class PairingLink(val target: URI, val e2e: Boolean, val code: String, val lan: LanCandidates? = null) {
    val isLanOnly: Boolean get() = e2e && target.scheme.equals("alma", ignoreCase = true)
    val host: String get() = if (isLanOnly) "Local network" else target.host ?: target.toString()

    internal fun changesLan(cached: LanCandidates?): Boolean {
        if (isLanOnly || lan == null) return false
        return cached == null || cached.port != lan.port ||
            cached.hosts.map { it.lowercase() }.toSet() != lan.hosts.map { it.lowercase() }.toSet()
    }

    companion object {
        val LAN_ONLY_TARGET: URI = URI("alma://local")

        fun parse(raw: String): PairingLink? {
            val trimmed = raw.trim()
            val uri = try { URI(trimmed) } catch (_: Throwable) { return null }
            if (uri.scheme?.lowercase() != "alma") return null
            val route = uri.host ?: (uri.rawSchemeSpecificPart ?: "").substringBefore('?').trim('/')
            if (route != "connect") return null
            val query = uri.rawQuery ?: trimmed.substringAfter('?', "")
            val items = try {
                query.split('&').filter { it.isNotEmpty() }.map {
                    val k = it.substringBefore('=')
                    val v = it.substringAfter('=', "")
                    URLDecoder.decode(k, "UTF-8") to URLDecoder.decode(v.replace("+", "%2B"), "UTF-8")
                }
            } catch (_: IllegalArgumentException) {
                return null
            }
            val e2e = items.firstOrNull { it.first == "e2e" }?.second == "1"
            val code = items.firstOrNull { it.first == "k" }?.second ?: ""
            val encrypted = e2e && code.isNotEmpty()
            val lan = if (encrypted) items.firstOrNull { it.first == "lan" }?.second?.let(::parseLan) else null
            val u = items.firstOrNull { it.first == "u" }?.second
            val target = if (u == null) {
                if (encrypted && lan != null) LAN_ONLY_TARGET else return null
            } else {
                val parsed = try { URI(u) } catch (_: Throwable) { return null }
                val scheme = parsed.scheme?.lowercase() ?: return null
                if (scheme != "https" && scheme != "http") return null
                parsed
            }
            return PairingLink(target, encrypted, code, lan)
        }

        private val localName = Regex("""[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.local""")

        private fun parseLan(json: String): LanCandidates? {
            val candidates = LanCandidates.from(JsonValue.parse(json)) ?: return null
            val seen = HashSet<String>()
            val hosts = candidates.hosts.filter { validHost(it) && seen.add(it.lowercase()) }.take(4)
            return if (hosts.isEmpty()) null else LanCandidates(candidates.port, hosts)
        }

        private fun validHost(host: String): Boolean {
            if (localName.matches(host.lowercase())) return true
            if (host.any { it != '.' && it !in '0'..'9' }) return false
            val ip = Ipv4Subnet.parseIpv4(host) ?: return false
            if (host.split('.').any { it.length > 1 && it.startsWith('0') }) return false
            // Enterprise Wi-Fi may use global unicast space. Exclude special-use networks.
            val first = ip ushr 24
            val second = (ip ushr 16) and 255
            return first in 1..223 && first != 127 && !(first == 169 && second == 254)
        }
    }
}

/**
 * A relay URL for [rest] (`/c/<token>/…`), under the relay address's own path
 * as the desktop dials it: a self-hosted relay behind a reverse proxy at
 * `https://host/alma-relay` answers there, not at the host's root
 * (Discord: starryard).
 */
fun relayClientUri(origin: URI, scheme: String, rest: String): URI =
    URI(scheme, null, origin.host, origin.port, (origin.path ?: "").trimEnd('/') + rest, null, null)

/** One Mac this phone is paired with. */
data class Pairing(
    val id: String,
    val link: PairingLink,
    val pairedAt: Instant,
    val name: String? = null,
    val deviceId: String? = null,
    /** It has no desktop to show, as a server hasn't: Remote Desktop is left out for it (Discord: Kayphoon). */
    val noDisplay: Boolean = false,
) {
    val title: String get() = name ?: link.host

    /** Matches the `mac` field of a push notification (electron/mobile-identity.ts). */
    val pushKey: String?
        get() {
            if (!link.e2e || link.code.isEmpty()) return null
            val d = RelayCrypto.sha256(link.code.trim().toByteArray())
            return d.joinToString("") { "%02x".format(it) }.take(16)
        }

    fun isSameMac(other: PairingLink) = link.target == other.target && link.code == other.code

    /**
     * Two pairings reach the same computer: /api/health gave both the same
     * `deviceId`, or both carry its connect code (a random secret of one
     * desktop) through a relay, whatever address the relay was dialled at.
     */
    fun isSameComputer(other: Pairing): Boolean {
        if (deviceId != null && deviceId == other.deviceId) return true
        return link.e2e && other.link.e2e && link.code.isNotEmpty() && link.code == other.link.code
    }

    /**
     * Whether this pairing is a re-pair of the computer [older] was paired
     * with: the same relay, the same computer name (learned from
     * /api/health), but a new code. Pairing again after the Mac regenerated
     * its code used to leave the old pairing beside the new one, two rows
     * with one name, and the old one (its dead code, its dead tunnel) could
     * come back on screen and sit at "Reconnecting" for good. A name match
     * alone never retires anything: the Mac must also prove the old code
     * replaced (RelayTunnel.probeReplaced).
     */
    fun supersedes(older: Pairing): Boolean =
        id != older.id && link.e2e && older.link.e2e &&
            link.target == older.link.target && link.code != older.link.code &&
            name != null && name == older.name
}

/** The saved pairings and which one is on screen. */
object PairingStore {
    private data class Row(val id: String, val target: String, val e2e: Boolean, val pairedAt: Instant, val name: String?, val deviceId: String? = null, val noDisplay: Boolean = false) {
        fun json() = JsonValue.of("id" to id, "target" to target, "e2e" to e2e, "pairedAt" to Iso.format(pairedAt), "name" to name, "deviceId" to deviceId, "noDisplay" to noDisplay)

        companion object {
            fun from(j: JsonValue): Row? {
                val id = j["id"]?.string ?: return null
                val t = j["target"]?.string ?: return null
                return Row(id, t, j["e2e"]?.bool ?: false, Iso.parse(j["pairedAt"]?.string) ?: Instant.now(), j["name"]?.string, j["deviceId"]?.string, j["noDisplay"]?.bool ?: false)
            }
        }
    }

    private const val LIST_KEY = "pairings.v2"
    private const val ACTIVE_KEY = "pairings.active"
    private const val LEGACY_TARGET = "pairing.target"
    private const val LEGACY_E2E = "pairing.e2e"
    private const val LEGACY_CODE = "connectCode"

    private fun codeKey(id: String) = "connectCode.$id"

    fun loadAll(): List<Pairing> {
        migrateLegacy()
        return loadRows()
    }

    private fun loadRows(): List<Pairing> = rows().mapNotNull { r ->
        val target = try { URI(r.target) } catch (_: Throwable) { return@mapNotNull null }
        val code = if (r.e2e) Keychain.get(codeKey(r.id)) ?: "" else ""
        if (r.e2e && code.isEmpty()) return@mapNotNull null
        Pairing(r.id, PairingLink(target, r.e2e, code), r.pairedAt, r.name, r.deviceId, r.noDisplay)
    }

    var activeId: String?
        get() = Defaults.string(ACTIVE_KEY)
        set(v) { if (v == null) Defaults.remove(ACTIVE_KEY) else Defaults.set(ACTIVE_KEY, v) }

    fun save(link: PairingLink): Pairing {
        val all = rows().toMutableList()
        val existing = loadAll().firstOrNull { it.isSameMac(link) }
        val id = existing?.id ?: UUID.randomUUID().toString().uppercase()
        if (link.e2e) Keychain.set(link.code, codeKey(id)) else Keychain.remove(codeKey(id))
        val now = Instant.now()
        val row = Row(id, link.target.toString(), link.e2e, now, existing?.name, existing?.deviceId, existing?.noDisplay ?: false)
        val i = all.indexOfFirst { it.id == id }
        if (i >= 0) all[i] = row else all.add(row)
        write(all)
        link.lan?.let { lan ->
            val cached = if (link.isLanOnly) null else LanCandidateStore.load(link.code)
            val changed = link.changesLan(cached)
            val merged = if (cached == null) lan else lan.copy(tailnet = cached.tailnet, publicHosts = cached.publicHosts)
            LanCandidateStore.save(merged, link.code)
            if (changed) RouteMemory.forgetRelay(link.code)
        }
        return Pairing(id, link, now, existing?.name, existing?.deviceId, existing?.noDisplay ?: false)
    }

    fun setIdentity(name: String?, deviceId: String?, noDisplay: Boolean, id: String) {
        val all = rows().toMutableList()
        val i = all.indexOfFirst { it.id == id }
        if (i < 0 || (all[i].name == name && all[i].deviceId == deviceId && all[i].noDisplay == noDisplay)) return
        all[i] = all[i].copy(name = name, deviceId = deviceId, noDisplay = noDisplay)
        write(all)
    }

    /**
     * The pairings to drop so each computer has one row, each with the one
     * it folds into (Discord: Been: one computer paired over the relay and
     * the LAN showed twice under its name). The one on screen stays, else
     * the newest.
     */
    fun duplicates(pairings: List<Pairing>, active: String?): List<Pair<String, String>> {
        val drop = mutableListOf<Pair<String, String>>()
        val seen = mutableSetOf<String>()
        for (p in pairings) {
            if (p.id in seen) continue
            val group = pairings.filter { it.id == p.id || (it.id !in seen && it.isSameComputer(p)) }
            seen += group.map { it.id }
            if (group.size < 2) continue
            val keep = group.firstOrNull { it.id == active } ?: group.maxBy { it.pairedAt }
            group.filter { it.id != keep.id }.forEach { drop += it.id to keep.id }
        }
        return drop
    }

    /** The pairings [newer] is a re-pair of (see [Pairing.supersedes]). */
    fun superseded(newer: Pairing, among: List<Pairing>): List<Pairing> = among.filter { newer.supersedes(it) }

    fun remove(id: String) {
        write(rows().filter { it.id != id })
        Keychain.remove(codeKey(id))
        if (activeId == id) activeId = null
    }

    private fun rows(): List<Row> = Defaults.json(LIST_KEY)?.array?.mapNotNull { Row.from(it) } ?: emptyList()

    private fun write(rows: List<Row>) = Defaults.setJson(LIST_KEY, JsonValue.Arr(rows.map { it.json() }))

    private fun migrateLegacy() {
        val raw = Defaults.string(LEGACY_TARGET) ?: return
        val e2e = Defaults.bool(LEGACY_E2E)
        val code = Keychain.get(LEGACY_CODE) ?: ""
        val target = try { URI(raw) } catch (_: Throwable) { null }
        if (target != null && !(e2e && code.isEmpty())) {
            val same = loadRows().firstOrNull { it.isSameMac(PairingLink(target, e2e, code)) }
            if (same != null) {
                activeId = same.id
            } else {
                val id = UUID.randomUUID().toString().uppercase()
                if (e2e) Keychain.set(code, codeKey(id))
                write(rows() + Row(id, raw, e2e, Instant.now(), null))
                activeId = id
            }
        }
        Defaults.remove(LEGACY_TARGET)
        Defaults.remove(LEGACY_E2E)
        Keychain.remove(LEGACY_CODE)
    }
}

/**
 * This phone's own id for one pairing (DeviceIdentity in PairingLink.swift):
 * kept in the Keychain so a reinstall that hands out a new push token still
 * shows up as the same phone in the Mac's Remote Access list.
 */
object DeviceIdentity {
    const val HEADER = "x-alma-device"

    private fun key(link: PairingLink): String {
        val d = RelayCrypto.sha256("${link.target}|${link.code}".toByteArray())
        return "deviceId." + d.joinToString("") { "%02x".format(it) }.take(24)
    }

    fun id(link: PairingLink): String {
        val k = key(link)
        Keychain.get(k)?.takeIf { it.isNotEmpty() }?.let { return it }
        val fresh = java.util.UUID.randomUUID().toString().lowercase()
        runCatching { Keychain.set(fresh, k) }
        return fresh
    }

    fun forget(link: PairingLink) = Keychain.remove(key(link))
}
