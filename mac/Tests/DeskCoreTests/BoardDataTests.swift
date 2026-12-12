import Foundation
import Testing
@testable import DeskCore

@Suite struct BoardDataTests {
    @Test func decodesHeadlinePRsAndReachedTimes() throws {
        let s = try loadFixture()
        let recipe = try #require(s.tracks.first { $0.name == "recipe-search" })
        #expect(recipe.headline == "Refund rules live in pantry-api")
        let pr = try #require(recipe.prs?.first)
        #expect(pr.pr == "acme/pantry-api#418")
        #expect(pr.title == "Add refund rules")
        #expect(pr.since == DeskJSON.parseDate("2026-11-24T12:51:00Z"))
        #expect(recipe.milestones?.map(\.reachedAt) == ["2026-11-24T10:02:00Z", "2026-11-24T11:40:00Z", "2026-11-24T12:51:00Z"].map(DeskJSON.parseDate))
        let invoice = try #require(s.tracks.first { $0.name == "invoice-export" })
        #expect(invoice.milestones?[1].reachedAt == nil)
        let platform = try #require(s.tracks.first { $0.name == "metrics-trial" })
        #expect(platform.headline == nil && platform.prs == nil)
    }

    @Test func computesStagesFromStateAndDeployState() throws {
        let s = try loadFixture()
        let stages = Dictionary(uniqueKeysWithValues: s.tracks.flatMap { $0.prs ?? [] }.map { ($0.pr, $0.stage) })
        #expect(stages["whiteaway/shop-api#212"] == .ci)
        #expect(stages["acme/pantry-api#57"] == .review)
        #expect(stages["acme/invoices#88"] == .review)
        #expect(stages["acme/pantry-api#418"] == .approved)
        #expect(stages["acme/app-template-node#9"] == .staging)
        #expect(stages["acme/briefs#12"] == .production)
        #expect(stages["bun/queue-api#31"] == .done)
        let now = Date()
        #expect(TrackPR(pr: "a/b#1", state: "red", since: now).stage == .ci)
        #expect(TrackPR(pr: "a/b#1", state: "closed", since: now).stage == .done)
        #expect(TrackPR(pr: "a/b#1", state: "merged", deployState: "none", since: now).stage == .approved)
        #expect(TrackPR.Stage.ci < .production)
    }

    @Test func fixtureServesTheEventsLogSinceATime() async throws {
        let url = URL(fileURLWithPath: #filePath).deletingLastPathComponent().appendingPathComponent("../../../mock/serve-fixture.json").standardized
        let client = try FixtureClient.load(url)
        let all = try await client.activity(since: .distantPast)
        #expect(all.count == 9)
        #expect(all == all.sorted { $0.at < $1.at })
        let late = await client.activity(since: DeskJSON.parseDate("2026-11-24T13:00:00Z")!)
        #expect(late.map(\.text).contains("acme/pantry-api#57 green"))
        #expect(!late.map(\.text).contains("reached: Route found"))
    }

    @Test func decodesTheEventsReply() throws {
        let json = #"{"events":[{"at":"2026-11-24T12:51:00Z","track":"recipe-search","kind":"pr","text":"acme/pantry-api#418 approved"}]}"#
        struct Reply: Decodable { var events: [TrackEvent] }
        let r = try DeskJSON.decoder().decode(Reply.self, from: Data(json.utf8))
        #expect(r.events == [TrackEvent(at: DeskJSON.parseDate("2026-11-24T12:51:00Z")!, track: "recipe-search", kind: "pr", text: "acme/pantry-api#418 approved")])
    }
}
