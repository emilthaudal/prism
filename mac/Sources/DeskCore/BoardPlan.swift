import Foundation

/// A link on a track's card: where it goes and a short title for its button.
public struct BriefLink: Equatable, Sendable, Identifiable {
    public var url: URL
    /// The host and the last path part: "github.com #418", "circleci.com pipelines", "github.com" for a bare host.
    public var title: String
    public var id: String { url.absoluteString }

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

    static func brief(_ row: SidebarTrack, sessions: [Session]) -> TrackBrief {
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
            landing: Landing.of(row.track, sessions: sessions)
        )
    }

    /// A brief per focus, background and waiting track without a live loop, whatever the board's state.
    public static func openBriefs(_ s: Snapshot) -> [TrackBrief] {
        let looping = Set(LoopBrief.all(s).compactMap { $0.track?.id })
        return Sidebar(s).sections.filter { ["focus", "background", "waiting"].contains($0.mode) }.flatMap(\.tracks).filter { !looping.contains($0.track.id) }.map { row in brief(row, sessions: s.sessions.filter { $0.track == row.track.id }) }
    }

    static func text(_ s: String?) -> String? {
        guard let t = s?.trimmingCharacters(in: .whitespacesAndNewlines), !t.isEmpty else { return nil }
        return t
    }
}
