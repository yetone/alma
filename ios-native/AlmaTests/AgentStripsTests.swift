import XCTest
@testable import Alma

/// The bars over a herdr chat's composer, and when a phone folds them into one pill (alma-releases#1177).
final class AgentStripsTests: XCTestCase {
    private func plan(_ done: Int, _ of: Int) -> AgentPlan {
        AgentPlan(steps: (0..<of).map { .init(text: "step \($0)", status: $0 < done ? "completed" : "pending") })
    }

    private func swarm(blocked: Bool) throws -> SwarmSnapshot {
        try XCTUnwrap(SwarmSnapshot(JSONValue.parse("""
        {"etag":"e1","total":0,"swarm":{"id":"s1","title":"Ship it","done":null,"counts":{"working":1}},
         "members":[{"name":"coordinator","role":"coordinator","state":"waiting"},
                    {"name":"api","parent":"coordinator","state":"\(blocked ? "blocked" : "working")"},
                    {"name":"old","parent":"coordinator","state":"killed"}],
         "posts":[],"edges":[]}
        """)))
    }

    private func lead(_ stands: [String]) throws -> LeadLinks {
        let rows: [JSONValue] = stands.enumerated().map { i, s in
            ["ref": .string("herdr:p\(i + 1)"), "n": .number(Double(i + 1)), "agent": "claude", "state": .string(s)]
        }
        return try XCTUnwrap(LeadLinks(["etag": "1", "ref": "herdr:p1", "children": .array(rows)]))
    }

    func testEachSaysItsNumber() throws {
        let parts = AgentStrips.parts(plan: plan(1, 5), swarm: try swarm(blocked: false), legion: nil, lead: try lead(["working", "idle"]))
        XCTAssertEqual(parts.map(\.kind), [.tasks, .swarm, .lead])
        XCTAssertEqual(parts.map(\.words), ["1/5", "2", "2"], "the killed member is not counted")
        XCTAssertEqual(parts[0].fraction, 0.2)
        XCTAssertFalse(parts.contains(where: \.needsYou))
    }

    func testWhatWaitsOnThePersonShowsOnThePill() throws {
        let parts = AgentStrips.parts(plan: nil, swarm: try swarm(blocked: true), legion: nil, lead: try lead(["needs_you"]))
        XCTAssertEqual(parts.map(\.needsYou), [true, true])
    }

    func testAPhoneKeepsOneBarOverItsComposer() throws {
        let one = AgentStrips.parts(plan: plan(1, 5), swarm: nil, legion: nil, lead: nil)
        let two = AgentStrips.parts(plan: plan(1, 5), swarm: nil, legion: nil, lead: try lead(["working"]))
        XCTAssertFalse(AgentStrips.folds([], workingRow: true, roomy: false))
        XCTAssertFalse(AgentStrips.folds(one, workingRow: false, roomy: false), "one bar alone stays as it is")
        XCTAssertTrue(AgentStrips.folds(one, workingRow: true, roomy: false))
        XCTAssertTrue(AgentStrips.folds(two, workingRow: false, roomy: false))
        XCTAssertFalse(AgentStrips.folds(two, workingRow: true, roomy: true), "an iPad has the height to spare")
    }

    func testATapOpensTheStripsOrTheOnlyPage() throws {
        let tasks = AgentStrips.parts(plan: plan(0, 2), swarm: nil, legion: nil, lead: nil)
        let threads = AgentStrips.parts(plan: nil, swarm: nil, legion: nil, lead: try lead(["working"]))
        XCTAssertTrue(AgentStrips.opens(tasks))
        XCTAssertFalse(AgentStrips.opens(threads))
        XCTAssertTrue(AgentStrips.opens(tasks + threads))
    }
}
