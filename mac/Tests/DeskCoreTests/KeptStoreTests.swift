import Foundation
import Testing
@testable import DeskCore

@Suite struct KeptStoreTests {
    @Test func keptAnswersRoundTripAndLetGoRemovesThem() throws {
        let suite = "KeptStoreTests-\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let store = KeptStore(defaults: defaults)
        #expect(store.read().isEmpty)
        store.write(["m79", "m71"])
        #expect(KeptStore(defaults: defaults).read() == ["m79", "m71"])
        store.write(["m71"])
        #expect(store.read() == ["m71"])
    }
}
