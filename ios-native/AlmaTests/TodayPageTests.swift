import SwiftUI
import UIKit
import XCTest
@testable import Alma

/// Today's page is a lazy stack of single rows (postmortem/703): a week of
/// runs costs what the screen shows.
@MainActor
final class TodayPageTests: XCTestCase {
    private func run(_ i: Int, status: String = "done") -> PersonalTodayRow {
        PersonalTodayRow(.object([
            "id": .string("r\(i)"), "kind": .string("routine"), "title": .string("Run \(i)"), "status": .string(status),
            "summary": .string("What came of run \(i)"),
            "at": .string(Date(timeIntervalSince1970: 1_800_000_000 - Double(i) * 3600).ISO8601Format()),
        ]))!
    }

    private func page(waiting: Int = 5, items: Int = 74, quiet: Int = 204) -> PersonalToday {
        var p = PersonalToday()
        p.items = (0..<items).map { run($0) }
        // Waiting ones are the day's too, under the same ids.
        p.attention = (0..<waiting).map { run($0, status: "failed") }
        p.quiet = (1000..<1000 + quiet).map { run($0) }
        return p
    }

    private func rows(_ lines: [TodayLine]) -> Int {
        lines.filter { if case .row = $0.kind { true } else { false } }.count
    }

    func testEveryRunIsALineAndEveryCardIsClosed() {
        for span in TodaySpan.allCases {
            let shut = TodayLine.lines(page(), span: span, quietOpen: false)
            XCTAssertEqual(rows(shut), 79)
            XCTAssertEqual(shut.last?.kind, .quiet(count: 204))
            XCTAssertEqual(shut.last?.last, true)
            let open = TodayLine.lines(page(), span: span, quietOpen: true)
            XCTAssertEqual(rows(open), 283)
            for lines in [shut, open] {
                XCTAssertEqual(Set(lines.map(\.id)).count, lines.count, "two lines share an id")
                // A card opens after a header or at the quiet line, and what
                // follows its end is a new section.
                var inCard = false
                for l in lines {
                    if case .header = l.kind { XCTAssertFalse(inCard); continue }
                    XCTAssertEqual(l.first, !inCard, l.id)
                    inCard = !l.last
                }
                XCTAssertFalse(inCard)
            }
        }
        XCTAssertEqual(TodayLine.lines(PersonalToday(), span: .today, quietOpen: false).map(\.kind), [.empty(.today)])
    }

    /// A run that is still going is its own section above "Needs you": its
    /// row carries the progress, and the day does not read as empty.
    func testRunningRunsComeFirstAndAreNotLost() {
        var p = page(waiting: 1, items: 1, quiet: 0)
        p.active = [
            PersonalTodayRow(.object([
                "id": .string("live"), "kind": .string("routine"), "title": .string("Evening sweep"),
                "status": .string("running"), "summary": .string("Three sites checked, two to go"),
                "at": .string(Date(timeIntervalSince1970: 1_800_000_100).ISO8601Format()),
            ]))!,
        ]
        p.running = 1
        XCTAssertFalse(p.isEmpty)
        let lines = TodayLine.lines(p, span: .today, quietOpen: false)
        XCTAssertEqual(lines.first?.kind, .header(.active, count: 1))
        guard case let .row(row, _)? = lines.dropFirst().first?.kind else {
            return XCTFail("no running row")
        }
        XCTAssertEqual(row.id, "live")
        XCTAssertEqual(row.statusLabel, String(localized: "In progress"))
        XCTAssertEqual(row.detail, "Three sites checked, two to go")
        XCTAssertTrue(lines.contains(where: { if case .header(.needsYou, _) = $0.kind { true } else { false } }))
        // Only a running run and nothing else: the page is not "empty".
        var only = PersonalToday()
        only.active = p.active
        XCTAssertFalse(only.isEmpty)
        let single = TodayLine.lines(only, span: .today, quietOpen: false)
        XCTAssertFalse(single.contains(where: { if case .empty = $0.kind { true } else { false } }))
        XCTAssertEqual(single.filter { if case .row = $0.kind { true } else { false } }.count, 1)
    }

    /// The new answer carries rows; the old one still carries the count.
    func testReadsActiveRunsAndKeepsTheLegacyCount() {
        let page = PersonalToday(.object([
            "running": .number(1),
            "active": .array([.object([
                "id": .string("live"), "kind": .string("routine"), "title": .string("Evening sweep"),
                "status": .string("running"), "summary": .string("Three sites checked, two to go"),
                "at": .string("2026-11-25T11:55:00.000Z"), "startedAt": .string("2026-11-25T11:55:00.000Z"),
                "runThreadId": .string("t-live"),
            ])]),
            "attention": [], "items": [], "quiet": [],
        ]))
        XCTAssertFalse(page.isEmpty)
        XCTAssertEqual(page.running, 1)
        XCTAssertEqual(page.active.first?.id, "live")
        XCTAssertEqual(page.active.first?.statusLabel, String(localized: "In progress"))
        XCTAssertEqual(page.active.first?.detail, "Three sites checked, two to go")
        XCTAssertEqual(page.active.first?.runThreadId, "t-live")
        let old = PersonalToday(.object(["running": .number(2), "attention": [], "items": [], "quiet": []]))
        XCTAssertEqual(old.running, 2)
        XCTAssertTrue(old.active.isEmpty)
        XCTAssertTrue(old.isEmpty)
    }

    func testAWeekOfRunsMakesOnlyTheRowsNearTheScreen() throws {
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.first as? UIWindowScene)
        let app = AppModel(), model = PersonalTodayModel()
        model.devSeed(page())
        let from = BodyStats.todayRows
        let window = UIWindow(windowScene: scene)
        window.rootViewController = UIHostingController(rootView: TodayView(model: model) { _ in }.environment(app))
        window.makeKeyAndVisible()
        window.layoutIfNeeded()
        defer { window.isHidden = true; window.rootViewController = nil }
        RunLoop.main.run(until: Date().addingTimeInterval(0.5))
        let made = BodyStats.todayRows - from
        print("TODAYROWS made \(made)")
        XCTAssertGreaterThan(made, 5, "the page isn't on screen")
        XCTAssertLessThan(made, 45, "the page made its rows far from the screen")
    }
}
