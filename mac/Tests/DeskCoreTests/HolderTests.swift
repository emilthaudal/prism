import Foundation
import Testing
@testable import DeskCore

@Suite struct HolderTests {
    private let t0 = Date(timeIntervalSince1970: 1_800_000_000)
    private func pr(_ n: Int, _ state: String, deploy: String = "", done: Bool = false, since: Date? = nil) -> TrackPR {
        TrackPR(pr: "acme/api#\(n)", state: state, deployState: deploy, since: since ?? t0, done: done)
    }
    private func line(_ track: Track, sessions: [Session] = [], questions: [Question] = []) -> HolderLine {
        HolderLine.of(track, sessions: sessions, questions: questions)
    }

    @Test func anOpenQuestionOfTheTrackIsYours() {
        let l = line(Track(id: "1", name: "a"), questions: [Question(id: "D1222", track: "1", question: "?")])
        #expect(l.holder == .you && l.sentence == "Needs you: D1222")
        let two = line(Track(id: "1", name: "a"), questions: [Question(id: "D1", track: "1", question: "?"), Question(id: "D2", track: "1", question: "?")])
        #expect(two.sentence == "Needs you: 2 decisions")
    }

    @Test func anAnsweredOrForeignQuestionIsNotYours() {
        var answered = Question(id: "D1", track: "1", question: "?")
        answered.answer = AnswerRecord(option: 0)
        let l = line(Track(id: "1", name: "a"), questions: [answered, Question(id: "D2", track: "2", question: "?")])
        #expect(l.holder == .stalled)
    }

    @Test func aBlockedSessionIsYours() {
        let l = line(Track(id: "1", name: "a"), sessions: [Session(id: "s", track: "1", status: "blocked")])
        #expect(l.holder == .you && l.sentence == "Needs you: a blocked session")
    }

    @Test func aWorkingSessionIsTheAgentsAndSaysWhatItDoes() {
        let s = Session(id: "s", track: "1", status: "working", activity: "mcp__conveyor__request_deploy_approval: x")
        let l = line(Track(id: "1", name: "a"), sessions: [s])
        #expect(l.holder == .agent && l.sentence == "Agent: asking Conveyor to deploy")
        #expect(line(Track(id: "1", name: "a"), sessions: [Session(id: "s", track: "1", status: "working")]).sentence == "Agent: working")
    }

    @Test func waitingOnAPersonIsOthers() {
        let l = line(Track(id: "1", name: "a", waitingOn: "Alex"), sessions: [Session(id: "s", track: "1", status: "idle")])
        #expect(l.holder == .others("Alex") && l.sentence == "Waits on Alex")
    }

    @Test func theChecksPRWordsPickTheStage() {
        func stage(_ text: String) -> Holder { line(Track(id: "1", name: "a", check: TrackCheck(text: text))).holder }
        #expect(stage("pr 5 green") == .stage(.ci))
        #expect(stage("pr 5 approved") == .stage(.review))
        #expect(stage("pr 5 merged") == .stage(.approved))
    }

    @Test func withoutACheckTheLeastAdvancedOpenPRSetsTheStageAndCountsThem() {
        let track = Track(id: "1", name: "a", prs: [pr(1, "approved"), pr(2, "green"), pr(3, "green", deploy: "deploying"), pr(4, "merged", deploy: "production", done: true)])
        let l = line(track)
        #expect(l.holder == .stage(.review) && l.sentence == "Waits on review · 3 PRs")
        #expect(line(Track(id: "1", name: "a", prs: [pr(1, "open")])).sentence == "Waits on CI")
        #expect(line(Track(id: "1", name: "a", prs: [pr(1, "merged", deploy: "held")])).holder == .stage(.staging))
        #expect(line(Track(id: "1", name: "a", prs: [pr(1, "merged", deploy: "production")])).holder == .stage(.production))
    }

    @Test func aCheckOnSomethingThatIsNotAPRIsWatching() {
        let l = line(Track(id: "1", name: "a", check: TrackCheck(text: "ci main green"), prs: [pr(1, "green", done: true)]))
        #expect(l.holder == .watching("ci main green") && l.sentence == "Watching: CI on main")
        #expect(line(Track(id: "1", name: "a", check: TrackCheck(text: "p95 under 300ms"))).sentence == "Watching: p95 under 300ms")
    }

    @Test func nothingLeftIsStalled() {
        let l = line(Track(id: "1", name: "a", prs: [pr(1, "merged", done: true)]), sessions: [Session(id: "s", track: "1", status: "done")])
        #expect(l.holder == .stalled && l.sentence == "Stalled: nothing will wake it")
    }

    @Test func theOrderIsYouAgentOthersStageWatchingStalled() {
        let ask = Question(id: "D1", track: "1", question: "?")
        let working = Session(id: "s", track: "1", status: "working")
        let full = Track(id: "1", name: "a", waitingOn: "Alex", check: TrackCheck(text: "pr 5 approved"), prs: [pr(5, "green")])
        #expect(line(full, sessions: [working], questions: [ask]).holder == .you)
        #expect(line(full, sessions: [working]).holder == .agent)
        #expect(line(full).holder == .others("Alex"))
        var noPerson = full
        noPerson.waitingOn = nil
        #expect(line(noPerson).holder == .stage(.review))
        noPerson.check = TrackCheck(text: "p95 under 300ms")
        noPerson.prs = nil
        #expect(line(noPerson).holder == .watching("p95 under 300ms"))
        noPerson.check = nil
        #expect(line(noPerson).holder == .stalled)
    }

    @Test func lastMovedIsTheNewestOfTrackSessionsAndPRs() {
        let track = Track(id: "1", name: "a", updatedAt: t0, prs: [pr(1, "green", since: t0.addingTimeInterval(300))])
        let s = Session(id: "s", track: "1", updatedAt: t0.addingTimeInterval(100))
        #expect(HolderLine.lastMoved(track, sessions: [s]) == t0.addingTimeInterval(300))
        let quiet = Track(id: "1", name: "a", updatedAt: t0)
        #expect(HolderLine.lastMoved(quiet, sessions: [s]) == t0.addingTimeInterval(100))
        #expect(HolderLine.lastMoved(Track(id: "2", name: "b"), sessions: []) == nil)
    }

    @Test func theParagraphLeadsWithTheHeadlineElseTheGoalAndFollowsWithTheWhere() {
        func summary(_ t: Track) -> [String?] { let s = BoardPlan.summary(t); return [s.lead, s.rest] }
        #expect(summary(Track(id: "1", name: "a", goal: "G", where: "W", headline: "H")) == ["H", "W"])
        #expect(summary(Track(id: "1", name: "a", goal: "G", headline: "H")) == ["H", "G"])
        #expect(summary(Track(id: "1", name: "a", goal: "G", where: "W")) == ["G", "W"])
        #expect(summary(Track(id: "1", name: "a", goal: "G", headline: "G")) == ["G", nil])
        #expect(summary(Track(id: "1", name: "a")) == [nil, nil])
    }

    @Test func theBoardsBriefCarriesTheHolderAndTheTimeFromTheSnapshot() throws {
        let cards = BoardPlan.cards(try loadFixture())
        #expect(!cards.isEmpty)
        #expect(cards.allSatisfy { $0.lastMoved != nil || $0.track.updatedAt == nil })
    }
}
