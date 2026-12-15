import Foundation

/// The Flow overview's columns, in order (mac/DESIGN.md, "The board's model").
public enum FlowColumn: String, CaseIterable, Sendable, Comparable {
    case agent, you, others, ci, review, approved, staging, production

    public static func < (a: FlowColumn, b: FlowColumn) -> Bool { allCases.firstIndex(of: a)! < allCases.firstIndex(of: b)! }

    public var title: String {
        switch self {
        case .agent: "Agent"
        case .you: "You"
        case .others: "Others"
        case .ci: "CI"
        case .review: "Review"
        case .approved: "Approved"
        case .staging: "Staging"
        case .production: "Production"
        }
    }

    /// The columns where work waits on someone: the ones that can be the bottleneck.
    public var waits: Bool { ![.agent, .production].contains(self) }

    init?(_ stage: TrackPR.Stage) {
        switch stage {
        case .ci: self = .ci
        case .review: self = .review
        case .approved: self = .approved
        case .staging: self = .staging
        case .production: self = .production
        case .done: return nil
        }
    }
}

/// One card on the Flow grid: a track's holder, or one of its PRs.
public struct FlowToken: Identifiable, Equatable, Sendable {
    public enum Kind: Equatable, Sendable {
        case holder(HolderLine)
        case pr(TrackPR)
    }

    public var kind: Kind
    public var column: FlowColumn
    /// When it got here: a PR's stage time, a holder's last move.
    public var since: Date?
    public var id: String {
        switch kind {
        case .holder: "holder"
        case .pr(let pr): pr.pr
        }
    }
}

/// A track's row: every open track has one, with at least its holder's token, so no track is ever off the grid.
public struct FlowRow: Identifiable, Equatable, Sendable {
    public var brief: TrackBrief
    public var tokens: [FlowToken]
    public var id: String { brief.id }
    /// Nothing will wake the track: the row is drawn in warn.
    public var stalled: Bool { brief.holder.holder == .stalled }

    public func tokens(in column: FlowColumn) -> [FlowToken] { tokens.filter { $0.column == column } }
}

/// The whole portfolio laid out by where its work waits, and the one stage holding the most of it.
public struct FlowPlan: Equatable, Sendable {
    public var rows: [FlowRow]
    /// The waiting column with the most tokens (two or more), ties to the one waiting longest; nil when none.
    public var bottleneck: FlowColumn?

    public func count(_ column: FlowColumn) -> Int { rows.reduce(0) { $0 + $1.tokens(in: column).count } }

    /// Every open PR on the grid.
    public var prs: [TrackPR] {
        rows.flatMap(\.tokens).compactMap { if case .pr(let pr) = $0.kind { pr } else { nil } }
    }

    /// The oldest token in a column.
    public func oldest(in column: FlowColumn) -> FlowToken? {
        rows.flatMap { $0.tokens(in: column) }.filter { $0.since != nil }.min { $0.since! < $1.since! }
    }

    public static func of(_ briefs: [TrackBrief]) -> FlowPlan {
        let rows = briefs.map { brief -> FlowRow in
            var tokens = brief.openPRs.compactMap { pr in FlowColumn(pr.stage).map { FlowToken(kind: .pr(pr), column: $0, since: pr.since) } }
            let holder: FlowColumn?
            switch brief.holder.holder {
            case .you: holder = .you
            // In the column that can't be the bottleneck: no decision waits while he is on it.
            case .agent, .discussing: holder = .agent
            case .others, .watching, .stalled: holder = .others
            // A PR stage the track's PRs already show needs no token of its own; one only the check names does.
            case .stage(let stage): holder = FlowColumn(stage).flatMap { column in tokens.contains { $0.column == column } ? nil : column }
            }
            if let holder { tokens.insert(FlowToken(kind: .holder(brief.holder), column: holder, since: brief.lastMoved), at: 0) }
            return FlowRow(brief: brief, tokens: tokens)
        }
        var plan = FlowPlan(rows: rows, bottleneck: nil)
        plan.bottleneck = FlowColumn.allCases.filter { $0.waits && plan.count($0) >= 2 }.max { a, b in
            let (ca, cb) = (plan.count(a), plan.count(b))
            if ca != cb { return ca < cb }
            return (plan.oldest(in: a)?.since ?? .distantFuture) > (plan.oldest(in: b)?.since ?? .distantFuture)
        }
        return plan
    }
}

/// The board's pulse (figure B): one two-tone sentence ranking the portfolio, and the PRs by stage for its flow bar.
public struct Pulse: Equatable, Sendable {
    /// Set in ink: "Nothing needs you." or "2 need you."
    public var lead: String
    /// Set in the second grey: who works, and where work is stuck.
    public var rest: String
    /// Open PRs per stage, in stage order, for the flow bar; stages with none are left out.
    public var stages: [(stage: TrackPR.Stage, count: Int)]
    public var working: Int
    public var needsYou: Int

    public static func == (a: Pulse, b: Pulse) -> Bool {
        a.lead == b.lead && a.rest == b.rest && a.working == b.working && a.needsYou == b.needsYou
            && a.stages.map(\.stage) == b.stages.map(\.stage) && a.stages.map(\.count) == b.stages.map(\.count)
    }

    /// `needsYou` counts everything waiting on Emil (Snapshot.waitingOnYou), not only what the track cards hold.
    public static func of(_ plan: FlowPlan, needsYou: Int, now: Date) -> Pulse {
        let working = plan.rows.filter { $0.brief.holder.holder == .agent }.count
        let prs = plan.prs
        let stages = TrackPR.Stage.allCases.compactMap { stage -> (TrackPR.Stage, Int)? in
            let n = prs.filter { $0.stage == stage }.count
            return n > 0 ? (stage, n) : nil
        }
        let lead = needsYou == 0 ? "Nothing needs you." : "\(Words.count(needsYou, capitalised: true)) \(needsYou == 1 ? "needs" : "need") you."
        var rest: [String] = []
        switch working {
        case 0: rest.append("No agent is working.")
        case 1: rest.append("One agent is working.")
        default: rest.append("\(Words.count(working, capitalised: true)) agents are working.")
        }
        if let column = plan.bottleneck {
            let n = plan.count(column)
            var line = switch column {
            case .you: "You are the bottleneck: \(Words.count(n)) \(n == 1 ? "decision waits" : "decisions wait") on you"
            case .others: "Other people are the bottleneck: \(Words.count(n)) \(n == 1 ? "track waits" : "tracks wait") on them"
            default: "\(column.title) is the bottleneck: \(Words.count(n)) \(n == 1 ? "PR waits" : "PRs wait") there"
            }
            if let since = plan.oldest(in: column)?.since, now.timeIntervalSince(since) >= 3600 {
                line += ", the oldest for \(Words.hours(now.timeIntervalSince(since)))"
            }
            rest.append(line + ".")
        }
        let stalled = plan.rows.filter(\.stalled).count
        if stalled > 0 { rest.append("\(Words.count(stalled, capitalised: true)) \(stalled == 1 ? "track has" : "tracks have") nothing to wake \(stalled == 1 ? "it" : "them").") }
        return Pulse(lead: lead, rest: rest.joined(separator: " "), stages: stages, working: working, needsYou: needsYou)
    }
}

/// Small numbers as words, the way a sentence says them.
enum Words {
    static func count(_ n: Int, capitalised: Bool = false) -> String {
        let names = ["no", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten"]
        guard n >= 0, n < names.count else { return String(n) }
        let w = names[n]
        return capitalised ? w.prefix(1).uppercased() + w.dropFirst() : w
    }

    /// "14 hours", "an hour", "2 days".
    static func hours(_ interval: TimeInterval) -> String {
        let h = Int(interval / 3600)
        if h < 2 { return "an hour" }
        if h < 48 { return "\(h) hours" }
        return "\(h / 24) days"
    }
}
