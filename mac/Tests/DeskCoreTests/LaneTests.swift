import Testing
@testable import DeskCore

@Suite struct LaneTests {
    @Test func aTrackKeepsItsLane() {
        // Pinned values: a change to the hash would recolour every track Emil knows by its colour.
        #expect(Lane.of("recipe-search") == .blue)
        #expect(Lane.of("bun-rollout") == .amber)
        #expect(Lane.of("scanner-skips-shop-api") == .teal)
        #expect(Lane.of("prism-redesign") == .teal)
    }

    @Test func fiveOpenTracksShareNoColour() {
        let ids = ["a", "b", "c", "d", "e"]
        let lanes = Lanes(order: ids)
        #expect(Set(ids.map { lanes[$0] }).count == 5)
        #expect(Lanes(order: ids + ["f"])["f"] == lanes["a"])
    }

    @Test func tracksSpreadOverAllFiveLanes() {
        let lanes = Set((0..<200).map { Lane.of("track-\($0)") })
        #expect(lanes.count == Lane.allCases.count)
    }
}
