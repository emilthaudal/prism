import Foundation
import Testing
@testable import DeskCore

@Suite struct DigestTests {
    @Test func digestListsMergesThenScopeThenTheRest() {
        let qs = [
            Question(id: "D1", question: "Rename it?"),
            Question(id: "D2", question: "Change of scope?"),
            Question(id: "D3", question: "Merge #9?"),
        ]
        #expect(Question.digestOrder(qs).map(\.id) == ["D3", "D2", "D1"])
    }

    @Test func heldDecodesAndDefaultsToNil() throws {
        let held = try JSONDecoder().decode(Question.self, from: Data(#"{"id":"D1","question":"q","held":true}"#.utf8))
        let plain = try JSONDecoder().decode(Question.self, from: Data(#"{"id":"D2","question":"q"}"#.utf8))
        #expect(held.held == true && plain.held == nil)
    }
}
