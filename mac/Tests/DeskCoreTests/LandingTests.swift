import Foundation
import Testing
@testable import DeskCore

@Suite struct LandingTests {
    private func ready(_ branch: String = "emi-1", merged: Bool = false) -> Session {
        Session(id: "s", track: "1", status: "done", changes: Changes(added: 3, removed: 1, files: 1, branch: branch, merged: merged))
    }

    @Test func aPersonalTrackWithNoMilestoneLeftAndAReadySessionLands() {
        let done = [Milestone(title: "a", done: true)]
        #expect(Landing.of(Track(id: "1", name: "t", milestones: done), sessions: [ready()]) == .ready(branch: "emi-1", changes: ready().changes!))
        #expect(Landing.of(Track(id: "1", name: "t"), sessions: [ready()]) != nil)
    }

    @Test func nothingLandsMidTrackOrWhenMergedOrNotDone() {
        let mid = Track(id: "1", name: "t", milestones: [Milestone(title: "a", done: true), Milestone(title: "b")])
        #expect(Landing.of(mid, sessions: [ready()]) == nil)
        #expect(Landing.of(Track(id: "1", name: "t"), sessions: [ready(merged: true)]) == nil)
        var working = ready()
        working.status = "working"
        #expect(Landing.of(Track(id: "1", name: "t"), sessions: [working]) == nil)
    }

    @Test func aWhiteawayTrackShowsItsPRAndNeverLands() throws {
        let t = Track(id: "1", name: "t", milestones: [Milestone(title: "a", done: true), Milestone(title: "Draft PR", pr: "whiteaway/shop-api#212", prState: "draft")])
        #expect(Landing.isWhiteaway(t))
        let landing = try #require(Landing.of(t, sessions: [ready()]))
        guard case .inReview(let pr, let state, let url, let changes) = landing else { Issue.record("not in review"); return }
        #expect(pr == "whiteaway/shop-api#212" && state == "draft")
        #expect(url == URL(string: "https://github.com/whiteaway/shop-api/pull/212"))
        #expect(changes?.added == 3)
        // Everything done and a ready session: still no Land.
        let finished = Track(id: "1", name: "t", milestones: [Milestone(title: "a", done: true, pr: "whiteaway/x#1")])
        #expect(Landing.of(finished, sessions: [ready()]) == nil)
    }

    @Test func aWhiteawayPRKnownOnlyFromTheTracksLinksIsInReview() {
        let t = Track(id: "1", name: "as-2015", links: ["AS-2015", "https://github.com/whiteaway/order-service/pull/768"])
        #expect(Landing.of(t, sessions: [ready()]) == .inReview(pr: "order-service#768", state: nil, url: URL(string: "https://github.com/whiteaway/order-service/pull/768"), changes: ready().changes))
        #expect(Landing.of(t, sessions: []) == nil)
    }

    @Test func aPRWithoutARepoTakesItsLinkOrNoButton() {
        #expect(Landing.url(pr: "#7", links: ["https://github.com/whiteaway/x/pull/7"]) == URL(string: "https://github.com/whiteaway/x/pull/7"))
        #expect(Landing.url(pr: "#7", links: []) == nil)
        #expect(Landing.url(pr: "PR seven", links: []) == nil)
    }

    @Test func milestonesGoStaleAfterADayOnlyWhileTheTrackMovesOn() throws {
        let now = Date(timeIntervalSince1970: 1_800_000_000)
        func track(changed: TimeInterval?, updated: TimeInterval) -> Track {
            Track(id: "1", name: "t", updatedAt: now.addingTimeInterval(-updated), milestones: [Milestone(title: "a")], milestonesChangedAt: changed.map { now.addingTimeInterval(-$0) })
        }
        #expect(track(changed: 2 * 86400, updated: 3600).staleMilestonesAt(now: now) == now.addingTimeInterval(-2 * 86400))
        #expect(track(changed: 3600, updated: 60).staleMilestonesAt(now: now) == nil)
        #expect(track(changed: 2 * 86400, updated: 3 * 86400).staleMilestonesAt(now: now) == nil)
        #expect(track(changed: nil, updated: 60).staleMilestonesAt(now: now) == nil)
    }

    @Test func theSnapshotDecodesMilestonesChangedAtAsOptional() throws {
        let json = #"{"id":"1","name":"t","mode":"focus","milestones_changed_at":"2026-11-21T09:00:00Z"}"#
        let t = try DeskJSON.decoder().decode(Track.self, from: Data(json.utf8))
        #expect(t.milestonesChangedAt == ISO8601DateFormatter().date(from: "2026-11-21T09:00:00Z"))
        #expect(try DeskJSON.decoder().decode(Track.self, from: Data(#"{"id":"1","name":"t","mode":"focus"}"#.utf8)).milestonesChangedAt == nil)
    }

    @Test func theLandMessageNamesTrackAndBranch() {
        #expect(Landing.message(track: "recipe-search", branch: "emi-377") == "Land recipe-search: merge emi-377 into main.")
    }

    @MainActor @Test func landingPostsTheMessageToTheFixtureDesk() async throws {
        let client = FixtureClient(snapshot: try loadFixture())
        let store = DeskStore(client: client)
        #expect(await store.sendMessage(Landing.message(track: "recipe-search", branch: "emi-377")))
        let last = await client.snapshot().conversation.last
        #expect(last?.role == "emil" && last?.text == "Land recipe-search: merge emi-377 into main.")
    }

    @Test func theFixtureShowsLandInReviewAndLive() throws {
        let briefs = BoardPlan.openBriefs(try loadFixture())
        let by = Dictionary(uniqueKeysWithValues: briefs.map { ($0.track.name, $0) })
        if case .ready(let branch, _)? = by["recipe-search"]?.landing { #expect(branch == "emi-377") } else { Issue.record("no Land") }
        if case .inReview(let pr, _, _, _)? = by["scanner-skips-shop-api"]?.landing { #expect(pr == "whiteaway/shop-api#212") } else { Issue.record("no In review") }
        #expect(by["bun-rollout"]?.live == "Running a command")
    }
}
