import Foundation
import Testing
@testable import DeskCore

@Suite struct TimelineTests {
    private let now = Date(timeIntervalSince1970: 1_800_000_000)
    private func ago(_ hours: Double) -> Date { now.addingTimeInterval(-hours * 3600) }
    private func ev(_ hours: Double, _ kind: String = "pr", _ text: String = "acme/api#7 green", track: String = "1") -> TrackEvent {
        TrackEvent(at: ago(hours), track: track, kind: kind, text: text)
    }
    private func plan(_ tracks: [Track] = [Track(id: "1", name: "alpha")], sessions: [Session] = [], events: [TrackEvent] = [], handled: [Handled] = [], conversation: [ConversationEntry] = [], questions: [Question] = []) -> TimelinePlan {
        TimelinePlan.of(Snapshot(tracks: tracks, sessions: sessions, questions: questions, conversation: conversation, handled: handled), events: events, now: now)
    }

    @Test func marksComeFromEventsReportsHandledAndQuestions() {
        let p = plan(
            sessions: [Session(id: "s1", track: "1")],
            events: [ev(5, "milestones", "reached: Route found"), ev(4), ev(10, "check", "armed"), ev(30)],
            handled: [Handled(id: "h1", at: ago(2), track: "1", kind: "nudged", did: "Reminded alpha"), Handled(id: "h2", at: ago(1), track: "1", kind: "closed", did: "x", undone: true)],
            conversation: [ConversationEntry(id: "m1", at: ago(3), role: "report", text: "Branch is pushed. More.", session: "s1"), ConversationEntry(id: "m2", at: ago(3), role: "desk", text: "no")],
            questions: [Question(id: "D1", track: "1", question: "Merge?", createdAt: ago(0.5))]
        )
        let marks = p.lanes[0].marks
        #expect(marks.map(\.kind) == [.check, .milestone, .pr, .report, .nudge, .question])
        #expect(marks[1].label == "Route found")
        #expect(marks[2].label == "api #7 green")
        #expect(marks[3].label == "Branch is pushed")
    }

    @Test func aGapOverThreeHoursIsLabelledWithItsLength() {
        let p = plan(events: [ev(11.5), ev(2.8, "milestones", "reached: x"), ev(2.0)])
        let gaps = p.lanes[0].gaps
        #expect(gaps.count == 1)
        #expect(gaps[0].label == "8.7 h: nothing happened")
        #expect(abs(gaps[0].span.duration - 8.7 * 3600) < 1)
    }

    @Test func aTrackWithoutEventsIsOneGapOverTheWindowAndAnEventEndsTheTail() {
        #expect(plan().lanes[0].gaps.map(\.label) == ["12.0 h: nothing happened"])
        let tail = plan(events: [ev(0.2), ev(4)]).lanes[0].gaps
        #expect(tail.map(\.label) == ["8.0 h: nothing happened", "3.8 h: nothing happened"])
    }

    @Test func eventsExactlyThreeHoursApartAreNotAGap() {
        let g = TimelinePlan.gaps([ago(9), ago(6), ago(3), now], start: ago(12), now: now)
        #expect(g.isEmpty)
    }

    @Test func aPRWaitRunsFromItsStageTimeToNow() {
        let pr = TrackPR(pr: "acme/api#7", state: "green", since: ago(14))
        let p = plan([Track(id: "1", name: "a", prs: [pr])], events: [ev(1)])
        #expect(p.lanes[0].wait == TimelineSpan(start: ago(12), end: now))
        let recent = TrackPR(pr: "acme/api#8", state: "green", since: ago(2))
        #expect(plan([Track(id: "1", name: "a", prs: [recent])]).lanes[0].wait == TimelineSpan(start: ago(2), end: now))
    }

    @Test func withoutAPRTheWaitRunsFromTheLastEventUnlessTheAgentWorks() {
        let waiting = Track(id: "1", name: "a", waitingOn: "Alex")
        #expect(plan([waiting], events: [ev(5)]).lanes[0].wait == TimelineSpan(start: ago(5), end: now))
        #expect(plan([waiting], events: [ev(0.2)]).lanes[0].wait == nil)
        let working = [Session(id: "s", track: "1", status: "working")]
        #expect(plan([waiting], sessions: working, events: [ev(5)]).lanes[0].wait == nil)
    }

    @Test func eventsCloseTogetherAreOneWorkingSpan() {
        let spans = TimelinePlan.spans(around: [ago(5), ago(5 - 0.25), ago(2)], start: ago(12), now: now)
        #expect(spans.count == 2)
        #expect(spans[0].start == ago(5).addingTimeInterval(-300))
        #expect(spans[0].end == ago(4.75).addingTimeInterval(300))
    }

    @Test func aWorkingSessionExtendsTheLastSpanToNow() {
        let p = plan(sessions: [Session(id: "s", track: "1", status: "working")], events: [ev(0.1)])
        #expect(p.lanes[0].working.count == 1)
        #expect(p.lanes[0].working[0].end == now)
    }

    @Test func parkedTracksGetNoLaneAndStalledTracksAreListedOldestFirst() {
        let p = plan([Track(id: "1", name: "a", mode: "parked"), Track(id: "2", name: "b", updatedAt: ago(5)), Track(id: "3", name: "c", updatedAt: ago(9)), Track(id: "4", name: "d", waitingOn: "Alex")])
        #expect(p.lanes.map(\.id).sorted() == ["2", "3", "4"])
        #expect(p.stalled.map(\.id) == ["3", "2"])
    }

    @Test func aCollidingLabelIsDroppedForTheStrongerMark() {
        let p = plan(events: [ev(6.0, "check", "armed the check"), ev(5.95, "milestones", "reached: Route found"), ev(1, "pr", "acme/api#7 green")])
        let lane = p.lanes[0]
        let shown = p.visibleLabels(in: lane, width: 1000)
        let ids = Dictionary(uniqueKeysWithValues: lane.marks.map { ($0.kind, $0.id) })
        #expect(shown.contains(ids[.milestone]!))
        #expect(!shown.contains(ids[.check]!))
        #expect(shown.contains(ids[.pr]!))
        #expect(p.visibleLabels(in: lane, width: 40).count < 3)
    }

    @Test func aLabelStaysInsideTheAxis() {
        let p = plan(events: [ev(0, "pr", "acme/api#7 green")])
        #expect(p.visibleLabels(in: p.lanes[0], width: 400).count == 1)
        #expect(p.visibleLabels(in: p.lanes[0], width: 20).count == 1)
    }

    @Test func aLongLabelIsCutAtTheEnd() {
        #expect(TimelinePlan.shortLabel("Reminded weekly-brief that the dashboard refresh was due") == "Reminded weekly-brief that\u{2026}")
    }
}
