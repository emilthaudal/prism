import Foundation

/// Who has a track's work, exactly one at a time (mac/DESIGN.md, "The board's model").
public enum Holder: Hashable, Sendable {
    /// An open question, or a blocked session.
    case you
    /// Emil discusses one of its decisions in Rex: neither waiting on him nor working on its own.
    case discussing
    /// A session of the track is working.
    case agent
    /// `waiting_on` names a person or a team.
    case others(String)
    /// A PR the track waits on, at this stage (never `.done`).
    case stage(TrackPR.Stage)
    /// A check on something that is not a PR; the check's text.
    case watching(String)
    /// Nothing will wake the track.
    case stalled
}

/// The holder with the sentence the card says about it: the state, then the reason.
public struct HolderLine: Equatable, Sendable {
    public var holder: Holder
    /// "Waits on review", "Agent", "Needs you", "Stalled": the state, set in ink.
    public var lead: String
    /// "3 PRs", "asking Conveyor to deploy", "D1222": the reason, set in the second grey; nil when there is none.
    public var detail: String?
    /// What joins them: ": " after a name, " · " after a state.
    public var separator: String

    public var sentence: String { detail.map { lead + separator + $0 } ?? lead }

    /// First match wins: you, agent, others, a PR stage, watching, stalled. `questions` are the open ones of this track,
    /// `sessions` its own.
    public static func of(_ track: Track, sessions: [Session], questions: [Question]) -> HolderLine {
        if let q = questions.first(where: { $0.isDiscussing && $0.track == track.id }) {
            return HolderLine(holder: .discussing, lead: "Discussing", detail: q.id, separator: ": ")
        }
        let asking = questions.filter { $0.isOpen && $0.track == track.id }
        let blocked = sessions.filter { $0.state == .blocked }
        if !asking.isEmpty || !blocked.isEmpty {
            let detail: String
            if asking.count == 1 { detail = asking[0].id } else if asking.count > 1 { detail = "\(asking.count) decisions" } else { detail = "a blocked session" }
            return HolderLine(holder: .you, lead: "Needs you", detail: detail, separator: ": ")
        }
        if let working = sessions.filter({ $0.state == .working }).max(by: { ($0.updatedAt ?? .distantPast) < ($1.updatedAt ?? .distantPast) }) {
            let doing = working.liveActivity.map(Activity.readable).map { $0.prefix(1).lowercased() + $0.dropFirst() }
            return HolderLine(holder: .agent, lead: "Agent", detail: doing ?? "working", separator: ": ")
        }
        if let person = track.waitingOnPerson {
            return HolderLine(holder: .others(person), lead: "Waits on " + person, detail: nil, separator: " · ")
        }
        let open = (track.prs ?? []).filter { $0.stage != .done }
        let count = open.count > 1 ? "\(open.count) PRs" : nil
        if let stage = checkedStage(track.check) ?? open.map(\.stage).min() {
            return HolderLine(holder: .stage(stage), lead: "Waits on " + stage.waitWords, detail: count, separator: " · ")
        }
        if let check = track.check {
            return HolderLine(holder: .watching(check.text), lead: "Watching", detail: check.watchWords, separator: ": ")
        }
        return HolderLine(holder: .stalled, lead: "Stalled", detail: "nothing will wake it", separator: ": ")
    }

    /// The stage a `pr N green|approved|merged` check waits for.
    private static func checkedStage(_ check: TrackCheck?) -> TrackPR.Stage? {
        let w = (check?.text ?? "").split(separator: " ").map(String.init)
        guard w.count == 3, w[0] == "pr", Int(w[1]) != nil else { return nil }
        switch w[2] {
        case "green": return .ci
        case "approved": return .review
        case "merged": return .approved
        default: return nil
        }
    }

    /// The newest of the track's own update, its sessions' updates and its PRs' stage changes.
    public static func lastMoved(_ track: Track, sessions: [Session]) -> Date? {
        let all = [track.updatedAt] + sessions.map(\.updatedAt) + (track.prs ?? []).map { Optional($0.since) }
        return all.compactMap { $0 }.max()
    }
}

extension TrackPR.Stage {
    /// What a track at this stage waits on, in words.
    public var waitWords: String {
        switch self {
        case .ci: "CI"
        case .review: "review"
        case .approved: "merge"
        case .staging: "staging"
        case .production: "production"
        case .done: "nothing"
        }
    }

    /// The stage's name on a PR's row.
    public var label: String {
        switch self {
        case .ci: "CI"
        case .review: "review"
        case .approved: "approved"
        case .staging: "staging"
        case .production: "production"
        case .done: "done"
        }
    }
}

extension TrackCheck {
    /// The check on something that is not a PR, in words: "CI on main", else the text as written.
    fileprivate var watchWords: String {
        let w = text.split(separator: " ").map(String.init)
        if w.count == 3, w[0] == "ci", w[2] == "green" { return "CI on \(w[1])" }
        return text
    }
}
