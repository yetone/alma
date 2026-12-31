import XCTest
@testable import Alma

final class PairingLanTests: XCTestCase {
    private let base = "alma://connect?u=https%3A%2F%2Frelay.invalid&k=test&e2e=1"
    private let valid = "%7B%22port%22%3A23019%2C%22hosts%22%3A%5B%22Mac.local%22%2C%2230.172.1.2%22%5D%7D"

    private func parse(_ json: String) -> PairingLink? {
        PairingLink.parse(base + "&lan=" + json.addingPercentEncoding(withAllowedCharacters: .alphanumerics)!)
    }

    func testOnlyNewLanEndpointsCountAsChanged() throws {
        let link = try XCTUnwrap(PairingLink.parse(base + "&lan=" + valid))
        let hosts = ["30.172.1.2", "mac.local"]
        XCTAssertTrue(link.changesLan(nil))
        XCTAssertTrue(link.changesLan(LanCandidates(port: 23020, hosts: hosts)))
        XCTAssertTrue(link.changesLan(LanCandidates(port: 23019, hosts: ["old.local"])))
        XCTAssertFalse(link.changesLan(LanCandidates(port: 23019, hosts: hosts, tailnet: ["100.64.0.1"])))
        XCTAssertFalse(try XCTUnwrap(PairingLink.parse(base)).changesLan(link.lan))
        XCTAssertFalse(try XCTUnwrap(PairingLink.parse("alma://connect?k=test&e2e=1&lan=" + valid)).changesLan(nil))
    }

    func testScan() throws {
        let link = try XCTUnwrap(PairingLink.parse(base + "&lan=" + valid))
        let lan = try XCTUnwrap(link.lan)
        XCTAssertEqual(lan, LanCandidates(port: 23019, hosts: ["Mac.local", "30.172.1.2"]))
        XCTAssertEqual(lan.url(host: lan.hosts[1])?.absoluteString, "ws://30.172.1.2:23019/__alma_e2e__")
        XCTAssertEqual(link.target.absoluteString, "https://relay.invalid")
        XCTAssertEqual(link.code, "test")
    }

    func testRemoteOnlyDetectionKeepsLocalEnterpriseAddress() {
        let host = "30.172.1.2"
        let refreshed = LanCandidates(port: 23019, hosts: [host], publicHosts: [host, "203.0.114.1"])
        XCTAssertFalse(refreshed.isRemoteOnly(host))
        XCTAssertTrue(refreshed.isRemoteOnly("203.0.114.1"))
    }

    func testSaveStoresLanCandidatesAndDropsRemoteForLanOnly() throws {
        let code = "pairing-lan-test-\(UUID().uuidString)"
        let relayNet = "home-\(code)", directNet = "cafe-\(code)"
        RouteMemory.remember(code: code, network: relayNet, route: .relay, host: nil)
        RouteMemory.remember(code: code, network: directNet, route: .direct, host: "192.168.1.2")
        defer {
            RouteMemory.forget(code: code, network: relayNet)
            RouteMemory.forget(code: code, network: directNet)
        }
        let relayLink = try XCTUnwrap(PairingLink.parse(base.replacingOccurrences(of: "k=test", with: "k=\(code)") + "&lan=" + valid))
        LanCandidateStore.save(LanCandidates(port: 23019, hosts: ["old.local"], tailnet: ["100.64.0.1"], publicHosts: ["203.0.114.1"]), code: code)
        let savedRelay = try PairingStore.save(relayLink)
        defer {
            PairingStore.remove(savedRelay.id)
            LanCandidateStore.save(nil, code: code)
        }
        XCTAssertEqual(
            LanCandidateStore.load(code: code),
            LanCandidates(port: 23019, hosts: ["Mac.local", "30.172.1.2"], tailnet: ["100.64.0.1"], publicHosts: ["203.0.114.1"])
        )
        XCTAssertNil(RouteMemory.last(code: code, network: relayNet))
        XCTAssertEqual(RouteMemory.last(code: code, network: directNet)?.route, .direct)

        let localLink = try XCTUnwrap(PairingLink.parse("alma://connect?k=\(code)&e2e=1&lan=" + valid))
        let savedLocal = try PairingStore.save(localLink)
        defer { PairingStore.remove(savedLocal.id) }
        XCTAssertEqual(
            LanCandidateStore.load(code: code),
            LanCandidates(port: 23019, hosts: ["Mac.local", "30.172.1.2"])
        )
    }

    func testParsesLanOnlyLinkWithoutRelayURL() throws {
        let local = try XCTUnwrap(PairingLink.parse("alma://connect?k=test&e2e=1&lan=" + valid))
        XCTAssertTrue(local.isLanOnly)
        XCTAssertEqual(local.target, PairingLink.lanOnlyTarget)
        XCTAssertEqual(local.host, String(localized: "Local network"))
        XCTAssertNil(PairingPresenceProbe.url(for: local))
        XCTAssertNil(PairingLink.parse("alma://connect?k=test&e2e=1"))
        let loopbackRelay = try XCTUnwrap(PairingLink.parse("alma://connect?u=http%3A%2F%2F127.0.0.1%3A1&k=test&e2e=1&lan=" + valid))
        XCTAssertFalse(loopbackRelay.isLanOnly)
        XCTAssertEqual(loopbackRelay.host, "127.0.0.1")
    }

    func testFiltersDeduplicatesAndCapsLanHosts() throws {
        let link = try XCTUnwrap(parse(#"{"port":23019,"hosts":["Mac.local","mac.LOCAL","127.0.0.1","169.254.1.2","example.org","10.0.0.1","192.168.1.2","30.172.1.7","100.64.0.1"]}"#))
        XCTAssertEqual(link.lan?.hosts, ["Mac.local", "10.0.0.1", "192.168.1.2", "30.172.1.7"])
    }

    func testIgnoresHintWhenUnencryptedOrMalformed() throws {
        for raw in [base.replacingOccurrences(of: "&e2e=1", with: "") + "&lan=" + valid,
                    base.replacingOccurrences(of: "k=test", with: "k=") + "&lan=" + valid,
                    base.replacingOccurrences(of: "e2e=1", with: "e2e=0") + "&lan=" + valid] {
            let link = try XCTUnwrap(PairingLink.parse(raw))
            XCTAssertNil(link.lan)
        }
        for bad in ["not-json", #"{"port":0,"hosts":["Mac.local"]}"#, #"{"port":23019,"hosts":["127.0.0.1"]}"#] {
            let link = try XCTUnwrap(parse(bad))
            XCTAssertNil(link.lan, bad)
            XCTAssertTrue(link.e2e)
        }
    }
}
