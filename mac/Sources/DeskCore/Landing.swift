import Foundation

/// What a track's card says about getting its work landed: in review for a whiteaway track, ready to land for a
/// personal one.
public enum Landing: Equatable, Sendable {
    /// The next milestone follows a PR. `url` is nil when none can be found.
    case inReview(pr: String, state: String?, url: URL?, changes: Changes?)
    /// A finished session's branch is not in main, and the track has no milestone left.
    case ready(branch: String, changes: Changes)

    /// The snapshot holds no folder or remote for a track (`where` is a status note), so a track counts as
    /// whiteaway when a milestone PR or a link of it names the whiteaway org.
    public static func isWhiteaway(_ track: Track) -> Bool {
        let named = (track.milestones ?? []).compactMap(\.pr) + (track.links ?? [])
        return named.contains { $0.localizedCaseInsensitiveContains("whiteaway") }
    }

    /// `sessions` are the track's own.
    public static func of(_ track: Track, sessions: [Session]) -> Landing? {
        let ready = sessions
            .filter { $0.state == .done && !$0.isLanded && $0.changes?.branch != nil }
            .max { ($0.updatedAt ?? .distantPast) < ($1.updatedAt ?? .distantPast) }
        if isWhiteaway(track) {
            let open = sessions.filter { $0.changes != nil && !$0.isLanded }.max { ($0.updatedAt ?? .distantPast) < ($1.updatedAt ?? .distantPast) }
            if let next = track.nextMilestone, let pr = next.pr {
                return .inReview(pr: pr, state: next.prState, url: url(pr: pr, links: track.links ?? []), changes: open?.changes)
            }
            // No milestone names the PR (as-2015): a finished branch and the track's newest pull link say it is in review.
            guard let open, let link = (track.links ?? []).last(where: { $0.contains("/pull/") }), let target = URL(string: link) else { return nil }
            let parts = target.pathComponents
            let pr = parts.count >= 4 ? "\(parts[parts.count - 3])#\(parts[parts.count - 1])" : link
            return .inReview(pr: pr, state: nil, url: target, changes: open.changes)
        }
        guard track.nextMilestone == nil, let changes = ready?.changes, let branch = changes.branch else { return nil }
        return .ready(branch: branch, changes: changes)
    }

    /// The desk message that lands a branch.
    public static func message(track: String, branch: String) -> String {
        "Land \(track): merge \(branch) into main."
    }

    /// `owner/repo#N` is GitHub's pull N; a PR written as a link is that link; else the track's link to pull N.
    public static func url(pr: String, links: [String]) -> URL? {
        let text = pr.trimmingCharacters(in: .whitespaces)
        if text.hasPrefix("http") { return URL(string: text) }
        guard let hash = text.lastIndex(of: "#"), let number = Int(text[text.index(after: hash)...]) else { return nil }
        let repo = text[..<hash]
        if repo.split(separator: "/").count == 2 { return URL(string: "https://github.com/\(repo)/pull/\(number)") }
        return links.first { $0.hasSuffix("/pull/\(number)") }.flatMap { URL(string: $0) }
    }
}
