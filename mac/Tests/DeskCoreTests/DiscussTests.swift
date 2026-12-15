import Foundation
import Testing
@testable import DeskCore

/// Discuss takes a decision out of the queue without answering it, and the hand back settles it.
@MainActor struct DiscussTests {
    private func fixture() throws -> Snapshot {
        var s = try loadFixture()
        s.questions.append(Question(id: "D30", track: "114", from: "agent", question: "44 orders are stuck. Which fix?", options: [Option(label: "script"), Option(label: "redrive")], recommended: 0, createdAt: Date(timeIntervalSince1970: 1_795_000_000), canDiscuss: true))
        return s
    }

    @Test func aDiscussedDecisionIsNeitherOpenNorAnswered() async throws {
        let client = FixtureClient(snapshot: try fixture())
        try await client.perform(.discuss(question: "D30"))
        var s = await client.snapshot()
        let q = try #require(s.question("D30"))
        #expect(q.isDiscussing && !q.isOpen && q.answer == nil)
        #expect(q.chipSummary == "being discussed in Rex")
        let board = Board(s)
        #expect(board.discussing.map(\.id) == ["D30"])
        #expect(!board.needsYou.contains { $0.id == "D30" })
        #expect(BoardPlan.cards(s).first { $0.id == "114" }?.holder.sentence == "Discussing: D30")
        #expect(FlowPlan.of(BoardPlan.cards(s)).rows.first { $0.id == "114" }?.tokens(in: .you).isEmpty == true)
        let session = try #require(s.sessions.first { $0.track == "114" && $0.isEmils })
        try await client.perform(.handback(session: session.id))
        s = await client.snapshot()
        #expect(s.question("D30")?.answer?.note == "discussed in Rex")
        #expect(Board(s).discussing.isEmpty)
    }

    @Test func onlyACardsQuestionCanBeDiscussed() async throws {
        let client = FixtureClient(snapshot: try fixture())
        await #expect(throws: ClientError.self) { try await client.perform(.discuss(question: "D15")) }
        #expect(DeskAction.discuss(question: "D30").request.path == "v1/questions/D30/discuss")
        #expect(Keys.command(for: KeyPress(characters: "d"), editing: false) == .discuss)
        #expect(Keys.command(for: KeyPress(characters: "d"), editing: true) == nil)
    }

    @Test func theServersFieldsDecode() throws {
        let json = #"{"id":"D30","question":"Q?","discussing_at":"2026-12-15T10:00:00Z"}"#
        let q = try DeskJSON.decoder().decode(Question.self, from: Data(json.utf8))
        #expect(q.isDiscussing)
    }
}
