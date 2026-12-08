import Foundation
import Testing
@testable import DeskCore

@Suite struct BoardCardsTests {
    private func snapshot(questions: [Question]) -> Snapshot {
        Snapshot(tracks: [
            Track(id: "1", name: "a", rank: 1),
            Track(id: "2", name: "b", rank: 2),
            Track(id: "3", name: "c", rank: 3),
            Track(id: "9", name: "parked", mode: "parked", rank: 4),
        ], questions: questions)
    }

    @Test func tracksWithAnOpenQuestionComeFirstAndOtherwiseKeepThePlansOrder() {
        #expect(BoardPlan.cards(snapshot(questions: [])).map(\.id) == ["1", "2", "3"])
        #expect(BoardPlan.cards(snapshot(questions: [Question(id: "D1", track: "3", question: "?"), Question(id: "D2", track: "2", question: "?")])).map(\.id) == ["2", "3", "1"])
    }

    @Test func aQuestionNoCardHoldsStaysLooseAndTheRestAreInTheirTrack() {
        let qs = [Question(id: "D1", track: "2", question: "?"), Question(id: "D2", question: "?"), Question(id: "D3", track: "9", question: "?"), Question(id: "D4", track: "nope", question: "?")]
        let s = snapshot(questions: qs)
        let cards = BoardPlan.cards(s)
        let board = Board(s)
        #expect(BoardPlan.loose(board.needsYou, cards: cards).map(\.id).sorted() == ["D2", "D3", "D4"])
        let placed = BoardPlan.placements(board, cards: cards)
        #expect(placed["D1"] == "track:2" && placed["D2"] == "needsYou")
    }

    @Test func answeringTheLastQuestionMovesTheCardBackAndChangesItsPlacement() {
        let ask = Question(id: "D1", track: "3", question: "?")
        let asked = snapshot(questions: [ask])
        var answered = ask
        answered.answer = AnswerRecord(option: 0)
        let after = snapshot(questions: [answered])
        #expect(BoardPlan.cards(after).map(\.id) == ["1", "2", "3"])
        #expect(BoardPlan.placements(Board(asked), cards: BoardPlan.cards(asked)) != BoardPlan.placements(Board(after), cards: BoardPlan.cards(after)))
    }

    private func landed(_ id: String) -> Session { Session(id: id, status: "done", changes: Changes(added: 1, removed: 0, branch: "b-\(id)", merged: true)) }

    @Test func dismissedSessionsLeaveTheLandedFold() {
        let s = Snapshot(sessions: [landed("a"), landed("b")])
        #expect(Board(s).landed.map(\.id) == ["a", "b"])
        #expect(Board(s, dismissed: ["a"]).landed.map(\.id) == ["b"])
    }

    @Test func dismissalsPruneToSessionsStillInTheSnapshot() {
        var d = LandedDismissals()
        d.dismiss(["a", "gone"])
        #expect(d.pruned(to: ["a", "b"]).ids == ["a"])
    }

    @Test func dismissalsSurviveARelaunch() {
        let defaults = UserDefaults(suiteName: "prism-dismissals-\(UUID().uuidString)")!
        let store = LandedDismissalStore(defaults: defaults)
        #expect(store.read().ids.isEmpty)
        store.write(LandedDismissals(ids: ["a", "b"]))
        #expect(LandedDismissalStore(defaults: defaults).read().ids == ["a", "b"])
    }

    @MainActor @Test func theStoreHidesDismissedLandedSessionsAndForgetsGoneOnes() async throws {
        let defaults = UserDefaults(suiteName: "prism-dismissals-\(UUID().uuidString)")!
        let snap = Snapshot(sessions: [landed("a"), landed("b")])
        let store = DeskStore(client: ScriptedClient(snapshots: [snap], batches: []))
        store.keepDismissals(in: LandedDismissalStore(defaults: defaults))
        _ = try await store.syncOnce()
        #expect(store.board.landed.count == 2)
        store.dismissLanded(["a"])
        #expect(store.board.landed.map(\.id) == ["b"])
        #expect(LandedDismissalStore(defaults: defaults).read().ids == ["a"])
        store.dismissLanded(store.board.landed.map(\.id))
        #expect(store.board.landed.isEmpty)
    }
}

@Suite struct TrackChipTests {
    private func done(_ branch: String? = "emi-1") -> Session {
        Session(id: "s", track: "1", status: "done", changes: Changes(added: 1, removed: 0, branch: branch, merged: false), seenAt: Date())
    }
    private func chip(_ t: Track, _ sessions: [Session], questions: [Question] = []) -> StatusChip {
        Sidebar.row(t, sessions: sessions, questions: questions, all: questions).chip
    }

    @Test func aPersonalTrackWithAFinishedBranchIsReady() {
        #expect(chip(Track(id: "1", name: "t"), [done()]) == .ready)
    }

    @Test func aWhiteawayTrackWithAPRIsInReview() {
        let t = Track(id: "1", name: "t", milestones: [Milestone(title: "PR", pr: "whiteaway/x#1")])
        #expect(chip(t, [done()]) == .inReview)
    }

    @Test func questionErrorWaitingOnAndWorkingKeepPrecedence() {
        let t = Track(id: "1", name: "t")
        let q = Question(id: "D1", track: "1", question: "?")
        #expect(chip(t, [done()], questions: [q]) == .question)
        #expect(chip(t, [done(), Session(id: "e", track: "1", status: "error")]) == .error)
        #expect(chip(Track(id: "1", name: "t", waitingOn: "Alex"), [done()]) == .waitingOn("Alex", since: nil))
        var working = done()
        working.status = "working"
        #expect(chip(t, [working]) == .working)
    }

    @Test func aTrackWithNothingToLandKeepsItsSessionChip() {
        #expect(chip(Track(id: "1", name: "t"), [done(nil)]) == .done)
    }
}
