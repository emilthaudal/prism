import Testing
@testable import DeskCore

@Suite struct PRNameTests {
    @Test func aPullRequestReadsAsRepoAndNumber() {
        #expect(PRName.short("whiteaway/navision-communication-service#718") == "navision-communication #718")
        #expect(PRName.short("acme/pantry-api#418") == "pantry-api #418")
        #expect(PRName.short("https://github.com/acme/pantry-api/pull/418") == "pantry-api #418")
        #expect(PRName.short("pantry-api#7") == "pantry-api #7")
        #expect(PRName.short("#6133") == "#6133")
    }

    @Test func aCheckReadsInWords() {
        #expect(TrackCheck(text: "pr 6133 approved").wakeLine == "Wakes when #6133 is approved")
        #expect(TrackCheck(text: "ci main green").wakeLine == "Wakes when CI on main is green")
        #expect(TrackCheck(text: "tuesday").wakeLine == "Watching: tuesday")
    }

    @Test func linksSplitIntoPullsAndJiraKeys() {
        #expect(BriefLink("https://github.com/acme/pantry-api/pull/418")?.isPull == true)
        #expect(BriefLink("https://whiteaway.atlassian.net/browse/AS-2370")?.jiraKey == "AS-2370")
        #expect(BriefLink("https://circleci.com/pipelines")?.jiraKey == nil)
    }
}
