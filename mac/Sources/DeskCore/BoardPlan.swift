import Foundation

/// A link on a track's card: where it goes and a short title for its button.
public struct BriefLink: Equatable, Sendable, Identifiable {
    public var url: URL
    /// The host and the last path part: "github.com #418", "circleci.com pipelines", "github.com" for a bare host.
    public var title: String
    public var id: String { url.absoluteString }
    /// A pull request link: it opens from the PR's own text, not from a button.
    public var isPull: Bool { url.pathComponents.contains("pull") }
    /// The Jira key a browse link names ("AS-2370"), else nil.
    public var jiraKey: String? {
        guard let last = url.pathComponents.last, last.range(of: #"^[A-Z][A-Z0-9]+-\d+$"#, options: .regularExpression) != nil else { return nil }
        return last
    }

    init?(_ text: String) {
        guard let url = URL(string: text.trimmingCharacters(in: .whitespaces)), url.scheme == "https" || url.scheme == "http", let host = url.host() else { return nil }
        self.url = url
        let last = url.pathComponents.last { $0 != "/" }
        let part = last.map { Int($0) != nil ? "#" + $0 : $0 }
        title = [host, part].compactMap { $0 }.joined(separator: " ")
    }
}

/// One open track on the quiet board: what it is for, where it stands and what it waits on.
public struct TrackBrief: Equatable, Sendable, Identifiable {
    public var track: Track
    /// The track's chip as the sidebar shows it folded.
    public var chip: StatusChip
    public var goal: String?
    /// What the track says it is doing, else its session's live activity, else its last answer.
    public var now: String?
    public var today: String?
    public var check: TrackCheck?
    /// Who the track waits on, if anybody.
    public var person: String?
    public var links: [BriefLink]
    /// What a working session of the track does now, as a person would say it.
    public var live: String?
    public var landing: Landing?
    /// Who has the track's work, and the sentence for it.
    public var holder: HolderLine
    /// The card's paragraph: the headline (else the goal) leads, the track's where (else its goal) follows.
    public var summaryLead: String?
    public var summaryRest: String?
    /// When the track last moved: its own update, a session's or a PR's, whichever is newest.
    public var lastMoved: Date?
    /// The PRs still on their way, in the snapshot's order.
    public var openPRs: [TrackPR] { (track.prs ?? []).filter { $0.stage != .done } }
    public var id: String { track.id }
    /// Whether the card says anything beyond the track's state: a goal, today's plan, a check or links.
    public var hasPlan: Bool { goal != nil || today != nil || check != nil || !links.isEmpty }
}

/// One live overnight loop on the board.
public struct LoopBrief: Equatable, Sendable, Identifiable {
    public var session: Session
    public var loop: Loop
    public var track: Track?
    public var id: String { session.id }
    public var name: String { track?.name ?? session.displayName }
    public var goal: String? { track?.goal.flatMap(BoardPlan.text) }
    /// What the session does now, else what it last said.
    public var now: String? { session.liveActivity.map(Activity.readable) ?? session.lastAnswerGist }

    /// Every session whose loop is running or paused, in the snapshot's order.
    public static func all(_ s: Snapshot) -> [LoopBrief] {
        s.sessions.compactMap { session in
            guard let loop = session.loop, loop.isLive else { return nil }
            return LoopBrief(session: session, loop: loop, track: s.track(session.track))
        }
    }
}

/// The board's cards: a brief per open track.
public enum BoardPlan {
    /// The handled entries of today's calendar day.
    public static func handledToday(_ entries: [Handled], now: Date) -> [Handled] {
        entries.filter { $0.at.map { Calendar.current.isDate($0, inSameDayAs: now) } ?? false }
    }

    static func brief(_ row: SidebarTrack, sessions: [Session], questions: [Question] = []) -> TrackBrief {
        let summary = summary(row.track)
        let working = sessions.filter { $0.liveActivity != nil }.max { ($0.updatedAt ?? .distantPast) < ($1.updatedAt ?? .distantPast) }
        return TrackBrief(
            track: row.track,
            chip: row.chip,
            goal: text(row.track.goal),
            now: text(row.track.where) ?? row.primary?.liveActivity.map(Activity.readable) ?? row.primary?.lastAnswerGist,
            today: text(row.track.today),
            check: row.track.check,
            person: row.track.waitingOnPerson,
            links: (row.track.links ?? []).compactMap(BriefLink.init),
            live: working?.liveActivity.map(Activity.readable),
            landing: Landing.of(row.track, sessions: sessions),
            holder: HolderLine.of(row.track, sessions: sessions, questions: questions),
            summaryLead: summary.lead,
            summaryRest: summary.rest,
            lastMoved: HolderLine.lastMoved(row.track, sessions: sessions)
        )
    }

    /// With a headline: it, then the where, else the goal. Without: the goal, then the where.
    static func summary(_ t: Track) -> (lead: String?, rest: String?) {
        let goal = text(t.goal), place = text(t.where)
        let headline = text(t.headline)
        let lead = headline ?? goal
        let follows = headline == nil ? [place] : [place, goal]
        return (lead, follows.compactMap { $0 }.first { $0 != lead })
    }

    /// A brief per focus, background and waiting track without a live loop, whatever the board's state.
    public static func openBriefs(_ s: Snapshot) -> [TrackBrief] {
        let looping = Set(LoopBrief.all(s).compactMap { $0.track?.id })
        return Sidebar(s).sections.filter { ["focus", "background", "waiting"].contains($0.mode) }.flatMap(\.tracks).filter { !looping.contains($0.track.id) }.map { row in brief(row, sessions: s.sessions.filter { $0.track == row.track.id }, questions: s.openQuestions + s.discussedQuestions) }
    }

    /// The board's track cards: a track with an open question first, then the rest, each in the plan's own order.
    public static func cards(_ s: Snapshot) -> [TrackBrief] {
        let asking = Set(s.openQuestions.compactMap(\.track))
        let briefs = openBriefs(s)
        return briefs.filter { asking.contains($0.id) } + briefs.filter { !asking.contains($0.id) }
    }

    /// The open questions no card holds: desk decisions, checks, and tracks that are not on the board.
    public static func loose(_ questions: [Question], cards: [TrackBrief]) -> [Question] {
        let held = Set(cards.map(\.id))
        return questions.filter { $0.track.map(held.contains) != true }
    }

    /// The board's placements, with a question a track card holds placed in that card.
    public static func placements(_ board: Board, cards: [TrackBrief]) -> [String: String] {
        var out = board.placements
        let held = Set(cards.map(\.id))
        for q in board.needsYou { if let track = q.track, held.contains(track) { out[q.id] = "track:\(track)" } }
        return out
    }

    static func text(_ s: String?) -> String? {
        guard let t = s?.trimmingCharacters(in: .whitespacesAndNewlines), !t.isEmpty else { return nil }
        return t
    }
}
