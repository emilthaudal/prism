import Foundation

/// How the Flow overview lays its columns out and what its header and callout say (mac/DESIGN.md, "The board's model").
public enum FlowLayout {
    /// The columns that shrink to a gutter while nothing is in them.
    public static let gutterColumns: Set<FlowColumn> = [.you, .others]

    public static func isGutter(_ column: FlowColumn, in plan: FlowPlan) -> Bool {
        gutterColumns.contains(column) && plan.count(column) == 0
    }

    /// The columns in order with the width each gets: a gutter its fixed width, the rest an equal share of what is left,
    /// never under `minimum` (the grid then runs wider than `total` and scrolls).
    public static func widths(in plan: FlowPlan, total: Double, head: Double, gutter: Double, minimum: Double = 0) -> [(column: FlowColumn, width: Double, gutter: Bool)] {
        let gutters = FlowColumn.allCases.filter { isGutter($0, in: plan) }
        let flexible = FlowColumn.allCases.count - gutters.count
        let share = flexible > 0 ? max(minimum, (total - head - gutter * Double(gutters.count)) / Double(flexible)) : 0
        return FlowColumn.allCases.map { column in
            let isGutter = gutters.contains(column)
            return (column, isGutter ? gutter : share, isGutter)
        }
    }
}

/// The four numbers at the Flow header's trailing edge.
public struct FlowStats: Equatable, Sendable {
    public var needsYou: Int
    public var working: Int
    public var bottleneck: FlowColumn?
    public var bottleneckCount: Int
    /// When the bottleneck's oldest token got there; the view says how long ago.
    public var oldestSince: Date?

    public static func of(_ plan: FlowPlan, needsYou: Int) -> FlowStats {
        let column = plan.bottleneck
        return FlowStats(
            needsYou: needsYou,
            working: plan.rows.filter { $0.brief.holder.holder == .agent }.count,
            bottleneck: column,
            bottleneckCount: column.map(plan.count) ?? 0,
            oldestSince: column.flatMap { plan.oldest(in: $0)?.since }
        )
    }
}

/// The line under the grid when PRs pile up in one stage: how many, from how many tracks, and the oldest.
public struct FlowCallout: Equatable, Sendable {
    public var text: String
    public var oldest: TrackPR

    /// Only a PR stage can be a callout; a pile of decisions or of tracks waiting on people has no PR to open.
    public static func of(_ plan: FlowPlan, now: Date) -> FlowCallout? {
        guard let column = plan.bottleneck, let stage = [TrackPR.Stage.ci, .review, .approved, .staging].first(where: { FlowColumn($0) == column }) else { return nil }
        let held = plan.rows.map { row in row.tokens(in: column).compactMap { token -> TrackPR? in if case .pr(let pr) = token.kind { pr } else { nil } } }
        let prs = held.flatMap { $0 }
        guard let oldest = prs.min(by: { $0.since < $1.since }) else { return nil }
        let tracks = held.filter { !$0.isEmpty }.count
        let waited = Words.hours(now.timeIntervalSince(oldest.since))
        let text = "\(prs.count) \(prs.count == 1 ? "PR" : "PRs") from \(tracks) \(tracks == 1 ? "track" : "tracks") wait on \(stage.waitWords). The oldest, \(PRName.short(oldest.pr)), has waited \(waited)."
        return FlowCallout(text: text, oldest: oldest)
    }
}
