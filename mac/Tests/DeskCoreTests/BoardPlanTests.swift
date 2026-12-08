import Foundation
import Testing
@testable import DeskCore

@Suite struct BoardPlanTests {
    private let now = Date()

    @Test func listsFocusThenBackgroundByRankAndWaitingAfterAndNeverParked() {
        var s = Snapshot()
        s.tracks = [
            Track(id: "1", name: "bg", mode: "background", rank: 1),
            Track(id: "2", name: "f2", mode: "focus", rank: 3),
            Track(id: "3", name: "f1", mode: "focus", rank: 2),
            Track(id: "4", name: "w", mode: "waiting", rank: 0, waitingOn: "Alex"),
            Track(id: "5", name: "p", mode: "parked", rank: 0),
            Track(id: "6", name: "shownWaiting", mode: "focus", shownMode: "waiting", rank: 9),
        ]
        #expect(BoardPlan.openBriefs(s).map(\.track.name) == ["f1", "f2", "bg", "w", "shownWaiting"])
    }

    @Test func leavesEmptyLinesOutAndFallsBackForNow() {
        var s = Snapshot()
        s.tracks = [
            Track(id: "1", name: "a", goal: "  ", today: "", where: nil),
            Track(id: "2", name: "b", goal: "G", today: "T", where: "W"),
            Track(id: "3", name: "c"),
        ]
        s.sessions = [
            Session(id: "s3", track: "3", status: "working", activity: "Bash: swift test"),
            Session(id: "s1", track: "1", status: "done", lastAnswer: "**All** done\nmore", seenAt: Date()),
        ]
        let briefs = BoardPlan.openBriefs(s)
        #expect(briefs[0].goal == nil && briefs[0].today == nil)
        #expect(briefs[0].now == "All done")
        #expect(briefs[1].goal == "G" && briefs[1].now == "W" && briefs[1].today == "T")
        #expect(briefs[2].now != nil && briefs[2].goal == nil)
        #expect(briefs[2].chip == .working)
    }

    @Test func linksAreTitledByHostAndLastPathPart() {
        var s = Snapshot()
        s.tracks = [Track(id: "1", name: "a", links: ["https://github.com/acme/pantry-api/pull/418", "https://example.com", "https://ci.example.com/acme/pipelines", "ftp://x.y/z", "nonsense"])]
        #expect(BoardPlan.openBriefs(s)[0].links.map(\.title) == ["github.com #418", "example.com", "ci.example.com pipelines"])
    }

    @Test func carriesTheCheckAndThePersonWaitedOn() {
        var s = Snapshot()
        s.tracks = [Track(id: "1", name: "a", waitingOn: "Sam", check: TrackCheck(text: "pr 12 approved", answer: "no"))]
        let brief = BoardPlan.openBriefs(s)[0]
        #expect(brief.check?.summary == "pr 12 approved: no")
        #expect(brief.person == "Sam")
    }

    @Test func countsTodaysHandledEntries() {
        let day = 86400.0
        let entries = [Handled(id: "a", at: now, kind: "answered"), Handled(id: "b", at: now, kind: "nudged"), Handled(id: "c", at: now.addingTimeInterval(-3 * day), kind: "nudged")]
        #expect(BoardPlan.handledToday(entries, now: now).map(\.id) == ["a", "b"])
    }

    @Test func aWorkingSessionGivesTheCardItsLiveLine() {
        var s = Snapshot()
        s.tracks = [Track(id: "1", name: "a")]
        s.sessions = [Session(id: "s", track: "1", status: "working", activity: "Bash: cd mac && swift test")]
        #expect(BoardPlan.openBriefs(s)[0].live == "Running swift test")
        s.sessions[0].status = "done"
        #expect(BoardPlan.openBriefs(s)[0].live == nil)
    }
}
