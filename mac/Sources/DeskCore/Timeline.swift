import Foundation

/// One thing that happened to a track, drawn as a mark on its lane.
public struct TimelineMark: Identifiable, Equatable, Sendable {
    public enum Kind: String, Sendable {
        /// A session's report, from the conversation.
        case report
        /// A PR changing stage (the events log).
        case pr
        case milestone
        /// A check or mode change (the events log).
        case check
        /// A decision of the track asked.
        case question
        /// The desk acting on the track: its handled-log entries.
        case nudge

        /// What survives when two labels collide: what needs Emil, then the desk, then progress, then chatter.
        var priority: Int {
            switch self {
            case .question: 5
            case .nudge: 4
            case .milestone, .pr: 3
            case .report: 2
            case .check: 1
            }
        }
    }

    public var id: String
    public var at: Date
    public var kind: Kind
    /// The whole text, for the tooltip.
    public var text: String
    /// A few words under the mark.
    public var label: String
}

/// A stretch of time on a lane.
public struct TimelineSpan: Equatable, Sendable {
    public var start: Date
    public var end: Date
    public var duration: TimeInterval { end.timeIntervalSince(start) }
}

/// A long stretch with no event on an open track.
public struct TimelineGap: Equatable, Sendable {
    public var span: TimelineSpan
    /// "8.7 h: nothing happened"
    public var label: String
}

/// One open track's last twelve hours.
public struct TimelineLane: Identifiable, Equatable, Sendable {
    public var brief: TrackBrief
    /// Oldest first.
    public var marks: [TimelineMark]
    /// When a session of the track was probably working.
    public var working: [TimelineSpan]
    /// From the oldest open PR's stage time, else from the track's last event, until now.
    public var wait: TimelineSpan?
    public var gaps: [TimelineGap]
    public var id: String { brief.id }
}

/// The Timeline window (figure D): every open track's last twelve hours, built from the events log, the snapshot's
/// handled log and report entries, and its open questions, for finding stuck tracks and tool faults.
public struct TimelinePlan: Equatable, Sendable {
    public static let window: TimeInterval = 12 * 3600
    /// The axis runs this far past now, so the newest marks and labels have room.
    public static let ahead: TimeInterval = 3600
    /// No event for longer than this on an open track is a gap.
    public static let gapAfter: TimeInterval = 3 * 3600
    /// A wait shorter than this is not drawn.
    static let minWait: TimeInterval = 30 * 60
    /// Every event stands for this much work around it; spans closer than `joinWithin` are one.
    static let workAround: TimeInterval = 5 * 60
    static let joinWithin: TimeInterval = 20 * 60
    static let labelLimit = 28

    public var start: Date
    public var now: Date
    public var axisEnd: Date { now.addingTimeInterval(Self.ahead) }
    public var lanes: [TimelineLane]
    /// Open tracks nothing will wake, the one idle longest first.
    public var stalled: [FlowRow]

    /// `events` is `GET /v1/activity` since `now - window`; the rest comes from the snapshot. Working spans are
    /// approximate: the server logs no session start or stop, so each report, handled entry and event of the track
    /// stands for ten minutes of work around it, and a session working now extends the last span to now.
    public static func of(_ snapshot: Snapshot, events: [TrackEvent], now: Date) -> TimelinePlan {
        let start = now.addingTimeInterval(-window)
        let briefs = BoardPlan.cards(snapshot)
        var byName: [String: String] = [:]
        for t in snapshot.tracks { byName[t.id] = t.id; byName[t.name] = t.id }
        var marks: [String: [TimelineMark]] = [:]
        func add(_ track: String?, _ id: String, _ at: Date?, _ kind: TimelineMark.Kind, _ text: String, label: String? = nil) {
            guard let track = track.flatMap({ byName[$0] }), let at, at >= start, at <= now else { return }
            marks[track, default: []].append(TimelineMark(id: id, at: at, kind: kind, text: text, label: label ?? shortLabel(text)))
        }
        for (i, e) in events.enumerated() {
            switch e.kind {
            case "milestones": add(e.track, "event-\(i)", e.at, .milestone, e.text, label: shortLabel(e.text.replacingOccurrences(of: "reached: ", with: "")))
            case "pr":
                let parts = e.text.split(separator: " ", maxSplits: 1).map(String.init)
                add(e.track, "event-\(i)", e.at, .pr, e.text, label: shortLabel(([PRName.short(parts[0])] + parts.dropFirst()).joined(separator: " ")))
            default: add(e.track, "event-\(i)", e.at, .check, e.text)
            }
        }
        for entry in snapshot.conversation where entry.role == "report" {
            add(entry.track ?? snapshot.session(entry.session)?.track, entry.id, entry.at, .report, entry.text)
        }
        for h in snapshot.handled where h.undone != true { add(h.track, h.id, h.at, .nudge, h.did ?? h.kind ?? "") }
        for q in snapshot.questions { add(q.track, q.id, q.createdAt, .question, q.question, label: q.id) }

        let lanes = briefs.map { brief -> TimelineLane in
            let own = (marks[brief.id] ?? []).sorted { $0.at < $1.at }
            let working = brief.holder.holder == .agent ? own.map(\.at) + [now] : own.map(\.at)
            return TimelineLane(brief: brief, marks: own, working: spans(around: working, start: start, now: now),
                                wait: wait(brief, lastEvent: own.last?.at, start: start, now: now), gaps: gaps(own.map(\.at), start: start, now: now))
        }
        let stalled = FlowPlan.of(briefs).rows.filter(\.stalled).sorted { ($0.brief.lastMoved ?? .distantPast) < ($1.brief.lastMoved ?? .distantPast) }
        return TimelinePlan(start: start, now: now, lanes: lanes, stalled: stalled)
    }

    static func spans(around times: [Date], start: Date, now: Date) -> [TimelineSpan] {
        var out: [TimelineSpan] = []
        for t in times.sorted() {
            let span = TimelineSpan(start: max(start, t.addingTimeInterval(-workAround)), end: min(now, t.addingTimeInterval(workAround)))
            if let last = out.last, span.start.timeIntervalSince(last.end) <= joinWithin {
                out[out.count - 1].end = max(last.end, span.end)
            } else {
                out.append(span)
            }
        }
        return out
    }

    static func wait(_ brief: TrackBrief, lastEvent: Date?, start: Date, now: Date) -> TimelineSpan? {
        let from: Date
        if let pr = brief.openPRs.map(\.since).min() {
            from = pr
        } else if brief.holder.holder != .agent {
            from = lastEvent ?? start
        } else {
            return nil
        }
        let span = TimelineSpan(start: max(start, from), end: now)
        return span.duration >= minWait ? span : nil
    }

    static func gaps(_ times: [Date], start: Date, now: Date) -> [TimelineGap] {
        let edges = [start] + times.sorted() + [now]
        return zip(edges, edges.dropFirst()).compactMap { a, b in
            let hours = b.timeIntervalSince(a) / 3600
            guard b.timeIntervalSince(a) > gapAfter else { return nil }
            return TimelineGap(span: TimelineSpan(start: a, end: b), label: String(format: "%.1f h: nothing happened", hours))
        }
    }

    /// The first words of a line, cut at the end (never in the middle), for a label under a mark.
    static func shortLabel(_ text: String) -> String {
        let line = text.split(whereSeparator: \.isNewline).first.map(String.init) ?? text
        let plain = line.replacingOccurrences(of: "`", with: "").replacingOccurrences(of: "**", with: "").trimmingCharacters(in: .whitespaces)
        let sentence = plain.range(of: ". ").map { String(plain[..<$0.lowerBound]) } ?? plain
        return sentence.count > labelLimit ? sentence.prefix(labelLimit - 1).trimmingCharacters(in: .whitespaces) + "\u{2026}" : sentence
    }

    /// Where a point in time falls on an axis `width` wide.
    public func x(_ date: Date, width: Double) -> Double {
        date.timeIntervalSince(start) / axisEnd.timeIntervalSince(start) * width
    }

    /// The marks of a lane whose labels fit on an axis `width` wide: a label that would run into a stronger one
    /// (question, nudge, milestone and PR, report, check; the newer first among equals) is dropped. Each label is
    /// as wide as its characters at `charWidth`, centred on its mark and kept inside the axis.
    public func visibleLabels(in lane: TimelineLane, width: Double, charWidth: Double = 6.6, spacing: Double = 8) -> Set<String> {
        var placed: [(from: Double, to: Double)] = []
        var shown: Set<String> = []
        for mark in lane.marks.sorted(by: { ($0.kind.priority, $0.at) > ($1.kind.priority, $1.at) }) {
            let w = Double(mark.label.count) * charWidth
            let centre = min(max(x(mark.at, width: width), w / 2), max(w / 2, width - w / 2))
            let box = (from: centre - w / 2 - spacing / 2, to: centre + w / 2 + spacing / 2)
            if placed.contains(where: { $0.from < box.to && box.from < $0.to }) { continue }
            placed.append(box)
            shown.insert(mark.id)
        }
        return shown
    }
}
