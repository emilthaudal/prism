import Foundation
import Testing
@testable import DeskCore

@Suite struct FlowLayoutTests {
    private let now = Date(timeIntervalSince1970: 1_800_000_000)
    private func pr(_ n: Int, _ state: String, hoursAgo: Double) -> TrackPR {
        TrackPR(pr: "acme/api#\(n)", title: "t", state: state, since: now.addingTimeInterval(-hoursAgo * 3600))
    }
    private func plan(_ tracks: [Track], sessions: [Session] = []) -> FlowPlan {
        FlowPlan.of(BoardPlan.cards(Snapshot(tracks: tracks, sessions: sessions)))
    }

    @Test func youAndOthersShrinkToAGutterOnlyWhileEmpty() {
        let empty = plan([Track(id: "1", name: "a", prs: [pr(1, "green", hoursAgo: 1)])])
        let widths = FlowLayout.widths(in: empty, total: 1000, head: 220, gutter: 96)
        #expect(widths.map(\.column) == FlowColumn.allCases)
        #expect(widths.filter(\.gutter).map(\.column) == [.you, .others])
        #expect(widths.filter(\.gutter).allSatisfy { $0.width == 96 })
        let share = (1000.0 - 220 - 192) / 6
        #expect(widths.filter { !$0.gutter }.allSatisfy { abs($0.width - share) < 0.001 })

        let busy = plan([Track(id: "1", name: "a", waitingOn: "Alex"), Track(id: "2", name: "b", prs: [pr(1, "green", hoursAgo: 1)])])
        let busyWidths = FlowLayout.widths(in: busy, total: 1000, head: 220, gutter: 96)
        #expect(busyWidths.filter(\.gutter).map(\.column) == [.you])
        #expect(abs(busyWidths.map(\.width).reduce(0, +) + 220 - 1000) < 0.001)
    }

    @Test func columnsKeepTheirMinimumWhenTheWindowIsNarrow() {
        let p = plan([Track(id: "1", name: "a", prs: [pr(1, "green", hoursAgo: 1)])])
        let widths = FlowLayout.widths(in: p, total: 600, head: 220, gutter: 96, minimum: 130)
        #expect(widths.filter { !$0.gutter }.allSatisfy { $0.width == 130 })
        #expect(widths.filter(\.gutter).allSatisfy { $0.width == 96 })
    }

    @Test func theFixtureGridFollowsItsPlan() throws {
        let plan = FlowPlan.of(BoardPlan.cards(try loadFixture()))
        let widths = FlowLayout.widths(in: plan, total: 1000, head: 220, gutter: 96)
        for w in widths { #expect(w.gutter == (FlowLayout.gutterColumns.contains(w.column) && plan.count(w.column) == 0)) }
        #expect(abs(widths.map(\.width).reduce(0, +) + 220 - 1000) < 0.001)
    }

    @Test func statsAndCalloutNameTheBottleneck() {
        let p = plan([
            Track(id: "1", name: "a", prs: [pr(1, "green", hoursAgo: 14), pr(2, "green", hoursAgo: 2)]),
            Track(id: "2", name: "b", prs: [pr(3, "green", hoursAgo: 3)]),
        ], sessions: [Session(id: "s", track: "2", status: "working")])
        let stats = FlowStats.of(p, needsYou: 2)
        #expect(stats.bottleneck == .review)
        #expect(stats.bottleneckCount == 3)
        #expect(stats.working == 1)
        #expect(stats.needsYou == 2)
        #expect(stats.oldestSince == now.addingTimeInterval(-14 * 3600))
        let callout = FlowCallout.of(p, now: now)
        #expect(callout?.text == "3 PRs from 2 tracks wait on review. The oldest, api #1, has waited 14 hours.")
        #expect(callout?.oldest.pr == "acme/api#1")
    }

    @Test func noBottleneckNoCallout() {
        let p = plan([Track(id: "1", name: "a", prs: [pr(1, "green", hoursAgo: 1)])])
        #expect(FlowStats.of(p, needsYou: 0).bottleneck == nil)
        #expect(FlowCallout.of(p, now: now) == nil)
    }
}
