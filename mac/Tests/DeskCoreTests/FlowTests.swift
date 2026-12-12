import Foundation
import Testing
@testable import DeskCore

@Suite struct FlowTests {
    private let now = Date(timeIntervalSince1970: 1_800_000_000)
    private func pr(_ n: Int, _ state: String, deploy: String = "", hoursAgo: Double = 1) -> TrackPR {
        TrackPR(pr: "acme/api#\(n)", state: state, deployState: deploy, since: now.addingTimeInterval(-hoursAgo * 3600))
    }
    private func plan(_ tracks: [Track], sessions: [Session] = [], questions: [Question] = []) -> FlowPlan {
        FlowPlan.of(BoardPlan.cards(Snapshot(tracks: tracks, sessions: sessions, questions: questions)))
    }

    @Test func everyOpenTrackHasARowWithAtLeastOneToken() {
        let p = plan([
            Track(id: "1", name: "idle"),
            Track(id: "2", name: "person", waitingOn: "Alex"),
            Track(id: "3", name: "watch", check: TrackCheck(text: "ci main green")),
            Track(id: "4", name: "prs", prs: [pr(1, "green"), pr(2, "approved")]),
        ])
        #expect(p.rows.count == 4)
        #expect(p.rows.allSatisfy { !$0.tokens.isEmpty })
        #expect(p.rows.first { $0.brief.track.name == "idle" }?.stalled == true)
        #expect(p.rows.first { $0.brief.track.name == "person" }?.tokens.map(\.column) == [.others])
        #expect(p.rows.first { $0.brief.track.name == "watch" }?.tokens.map(\.column) == [.others])
    }

    @Test func prsSitInTheirStageAndTheHolderDoesNotRepeatThem() {
        let p = plan([Track(id: "1", name: "a", prs: [pr(1, "green"), pr(2, "approved"), pr(3, "merged", deploy: "deploying")])])
        let row = p.rows[0]
        #expect(row.tokens.map(\.column) == [.review, .approved, .staging])
    }

    @Test func aWorkingTrackShowsTheAgentBesideItsPRs() {
        let p = plan([Track(id: "1", name: "a", prs: [pr(1, "green")])], sessions: [Session(id: "s", track: "1", status: "working")])
        #expect(p.rows[0].tokens.map(\.column) == [.agent, .review])
    }

    @Test func theBottleneckIsTheFullestWaitingColumnTiesToTheOldest() {
        let p = plan([
            Track(id: "1", name: "a", prs: [pr(1, "green", hoursAgo: 14), pr(2, "green", hoursAgo: 2)]),
            Track(id: "2", name: "b", prs: [pr(3, "merged", deploy: "waiting", hoursAgo: 1), pr(4, "merged", deploy: "held", hoursAgo: 1)]),
            Track(id: "3", name: "c", prs: [pr(5, "merged", deploy: "production"), pr(6, "merged", deploy: "production"), pr(7, "merged", deploy: "production")]),
        ])
        #expect(p.bottleneck == .review)
        #expect(p.count(.production) == 3)
    }

    @Test func noBottleneckUnderTwo() {
        #expect(plan([Track(id: "1", name: "a", prs: [pr(1, "green")])]).bottleneck == nil)
    }

    @Test func thePulseRanksNeedsYouThenWorkThenTheBottleneck() {
        let p = plan([
            Track(id: "1", name: "a", prs: [pr(1, "green", hoursAgo: 14), pr(2, "green")]),
            Track(id: "2", name: "b", prs: [pr(3, "green")]),
            Track(id: "3", name: "c"),
        ], sessions: [Session(id: "s", track: "2", status: "working")])
        let pulse = Pulse.of(p, needsYou: 0, now: now)
        #expect(pulse.lead == "Nothing needs you.")
        #expect(pulse.rest == "One agent is working. Review is the bottleneck: three PRs wait there, the oldest for 14 hours. One track has nothing to wake it.")
        #expect(pulse.stages.map(\.stage) == [.review] && pulse.stages.map(\.count) == [3])
        #expect(Pulse.of(p, needsYou: 2, now: now).lead == "Two need you.")
    }
}
