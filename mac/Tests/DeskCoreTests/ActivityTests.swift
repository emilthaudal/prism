import Testing
@testable import DeskCore

@Suite struct ActivityTests {
    @Test func toolsReadAsWhatTheyDo() {
        #expect(Activity.readable("mcp__conveyor__request_deploy_approval: x") == "Asking Conveyor to deploy")
        #expect(Activity.readable("Bash: cd mac && swift test") == "Running a command")
        #expect(Activity.readable("Bash") == "Running a command")
        #expect(Activity.readable("Read: Board.swift") == "Reading files")
        for t in ["Edit", "Write", "MultiEdit"] { #expect(Activity.readable("\(t): a.go") == "Editing code") }
        #expect(Activity.readable("Grep: func title") == "Searching the code")
        #expect(Activity.readable("Glob: **/*.swift") == "Searching the code")
        #expect(Activity.readable("WebFetch: https://docs.example.com/x") == "Reading the web")
        #expect(Activity.readable("WebSearch: x") == "Reading the web")
        #expect(Activity.readable("Agent: review the diff") == "Running a subagent")
        #expect(Activity.readable("Task: x") == "Running a subagent")
        #expect(Activity.readable("mcp__linear__save_issue: x") == "Using linear")
        #expect(Activity.readable("Mystery: x") == "Working")
    }
}
