import AppKit
import DeskCore
import SwiftUI

/// The Timeline window (figure D): a diagnostic view of the last twelve hours per open track, for finding stuck tracks
/// and tool faults. Separate from the main window, opened from Window > Timeline.
struct TimelineWindowView: View {
    var store: DeskStore
    @State private var events: [TrackEvent] = []

    static let nameWidth: CGFloat = 220
    static let laneHeight: CGFloat = 64
    private static let markY: CGFloat = 32
    private static let labelY: CGFloat = 50
    private static let gapY: CGFloat = 12
    private static let hit: CGFloat = 18
    /// More stalled tracks than this scroll, so the lanes keep the window.
    private static let stalledRows = 4

    var body: some View {
        SwiftUI.TimelineView(.everyMinute) { _ in content }
            .task(id: store.snapshot.seq) {
                let since = store.now.addingTimeInterval(-TimelinePlan.window)
                if let fresh = try? await store.client.activity(since: since) { events = fresh }
            }
            .frame(minWidth: 720, minHeight: 360)
            .background { PrismWall().ignoresSafeArea().overlay(Theme.paper.ignoresSafeArea()) }
            .tint(Theme.accent)
    }

    private var content: some View {
        let plan = TimelinePlan.of(store.snapshot, events: events, now: store.now)
        return VStack(alignment: .leading, spacing: Space.l) {
            stalled(plan)
            VStack(spacing: Space.none) {
                axis(plan)
                ScrollView {
                    VStack(spacing: Space.none) {
                        ForEach(plan.lanes) { lane in self.lane(lane, plan: plan) }
                    }
                }
            }
            .overlay { nowLine(plan) }
        }
        .padding(.horizontal, Space.xl)
        .padding(.bottom, Space.l)
        .padding(.top, Space.xl)
    }

    // MARK: Stalled now

    private func stalled(_ plan: TimelinePlan) -> some View {
        VStack(alignment: .leading, spacing: Space.s) {
            Text("Stalled now").font(.prismLead).foregroundStyle(Theme.ink)
            if plan.stalled.isEmpty {
                Text("Nothing is stuck.").font(.body).foregroundStyle(Theme.ink3)
            } else {
                let list = VStack(alignment: .leading, spacing: Space.s) { ForEach(plan.stalled) { row in
                    HStack(spacing: Space.s) {
                        StatusDash(color: Theme.warn)
                        LaneChip(color: Theme.lane(store.lanes[row.id]), height: Space.m)
                        Text(row.brief.track.name).font(.prismName).foregroundStyle(Theme.ink).lineLimit(1)
                        Text(Self.sinceMoved(row.brief.lastMoved, now: plan.now)).font(.prismMeta).foregroundStyle(Theme.warn).lineLimit(1)
                    } } }
                if plan.stalled.count > Self.stalledRows { ScrollView { list }.frame(height: CGFloat(Self.stalledRows) * 26) } else { list }
            }
        }
    }

    static func sinceMoved(_ moved: Date?, now: Date) -> String {
        guard let moved else { return "no move on record" }
        let ago = Theme.ago(moved, now: now)
        return ago == "now" ? "just moved" : "last moved \(ago) ago"
    }

    // MARK: Axis

    private func axis(_ plan: TimelinePlan) -> some View {
        HStack(spacing: Space.none) {
            Color.clear.frame(width: Self.nameWidth, height: 1)
            GeometryReader { geo in
                ZStack(alignment: .topLeading) {
                    ForEach(Self.ticks(plan, width: geo.size.width).filter { abs(plan.x($0, width: geo.size.width) - plan.x(plan.now, width: geo.size.width)) > 56 }, id: \.self) { tick in
                        Text(tick.formatted(Self.clock)).font(.prismMeta).foregroundStyle(Theme.ink3).fixedSize()
                            .position(x: plan.x(tick, width: geo.size.width), y: Space.m)
                    }
                }
            }
        }
        .frame(height: Space.xl)
    }

    private static let clock = Date.FormatStyle(date: .omitted, time: .omitted).locale(Theme.locale).hour(.twoDigits(amPM: .omitted)).minute(.twoDigits)

    /// The full hours on the axis; every second one when an hour is narrower than its label.
    static func ticks(_ plan: TimelinePlan, width: CGFloat) -> [Date] {
        let cal = Calendar.current
        guard var t = cal.nextDate(after: plan.start, matching: DateComponents(minute: 0, second: 0), matchingPolicy: .nextTime) else { return [] }
        var out: [Date] = []
        while t <= plan.axisEnd { out.append(t); t = t.addingTimeInterval(3600) }
        let perHour = width / CGFloat(plan.axisEnd.timeIntervalSince(plan.start) / 3600)
        return perHour < 44 ? out.enumerated().filter { $0.offset % 2 == 0 }.map(\.element) : out
    }

    private func nowLine(_ plan: TimelinePlan) -> some View {
        HStack(spacing: Space.none) {
            Color.clear.frame(width: Self.nameWidth)
            GeometryReader { geo in
                let x = plan.x(plan.now, width: geo.size.width)
                Rectangle().fill(Theme.question).frame(width: 1.5).position(x: x, y: geo.size.height / 2)
                Text("now").font(.prismMeta).foregroundStyle(Theme.question).fixedSize().position(x: x - Space.l, y: Space.m)
            }
        }
        .allowsHitTesting(false)
    }

    // MARK: Lanes

    private func lane(_ lane: TimelineLane, plan: TimelinePlan) -> some View {
        let color = Theme.lane(store.lanes[lane.id])
        let steps = lane.brief.track.milestones ?? []
        return HStack(spacing: Space.none) {
            VStack(alignment: .leading, spacing: Space.xs) {
                HStack(spacing: Space.s) {
                    LaneChip(color: color)
                    Text(lane.brief.track.name).font(.prismName).foregroundStyle(Theme.ink).lineLimit(1).truncationMode(.tail)
                }
                if !steps.isEmpty {
                    Text("\(lane.brief.track.milestonesDone) of \(steps.count)").font(.prismMeta).foregroundStyle(Theme.ink3)
                        .padding(.leading, Theme.laneChip.width + Space.s)
                }
            }
            .padding(.trailing, Space.m)
            .frame(width: Self.nameWidth, alignment: .leading)
            GeometryReader { geo in track(lane, plan: plan, color: color, width: geo.size.width) }
        }
        .frame(height: Self.laneHeight)
        .overlay(alignment: .top) { Rectangle().fill(Theme.hairline).frame(height: 1) }
    }

    private func track(_ lane: TimelineLane, plan: TimelinePlan, color: Color, width: CGFloat) -> some View {
        let shown = plan.visibleLabels(in: lane, width: width)
        return ZStack(alignment: .topLeading) {
            ForEach(Self.ticks(plan, width: width), id: \.self) { tick in
                Rectangle().fill(Theme.hairline).frame(width: 1).position(x: plan.x(tick, width: width), y: Self.laneHeight / 2)
            }
            if let wait = lane.wait {
                Path { p in
                    p.move(to: CGPoint(x: plan.x(wait.start, width: width), y: Self.markY))
                    p.addLine(to: CGPoint(x: plan.x(wait.end, width: width), y: Self.markY))
                }
                .stroke(Theme.warn.opacity(0.6), style: StrokeStyle(lineWidth: 2, dash: [4, 4]))
            }
            ForEach(Array(lane.working.enumerated()), id: \.offset) { _, span in
                let x0 = plan.x(span.start, width: width), x1 = plan.x(span.end, width: width)
                Capsule().fill(color.opacity(0.3)).overlay(Capsule().strokeBorder(color.opacity(0.5), lineWidth: 1))
                    .frame(width: max(x1 - x0, 10), height: 10)
                    .position(x: (x0 + x1) / 2, y: Self.markY)
            }
            ForEach(lane.gaps, id: \.span.start) { gap in
                let mid = plan.x(gap.span.start.addingTimeInterval(gap.span.duration / 2), width: width)
                Text(gap.label).font(.prismMeta).foregroundStyle(Theme.warn).fixedSize()
                    .position(x: min(max(mid, 80), max(80, width - 80)), y: Self.gapY)
            }
            ForEach(lane.marks) { mark in
                let x = plan.x(mark.at, width: width)
                markShape(mark.kind)
                    .frame(width: Self.hit, height: Self.hit)
                    .contentShape(Rectangle())
                    .help("\(mark.at.formatted(Theme.reached)): \(mark.text)")
                    .position(x: x, y: Self.markY)
                if shown.contains(mark.id) {
                    let w = CGFloat(mark.label.count) * 6.6
                    Text(mark.label).font(.prismMeta).foregroundStyle(Theme.ink2).fixedSize().allowsHitTesting(false)
                        .position(x: min(max(x, w / 2), max(w / 2, width - w / 2)), y: Self.labelY)
                }
            }
        }
        .frame(width: width, height: Self.laneHeight, alignment: .topLeading)
    }

    @ViewBuilder private func markShape(_ kind: TimelineMark.Kind) -> some View {
        switch kind {
        case .report, .pr, .check: Dot(color: Theme.ink)
        case .question: StatusDiamond(color: Theme.question)
        case .nudge: StatusDiamond(color: Theme.warn)
        case .milestone: Capsule().fill(Theme.ink).frame(width: Theme.laneRail, height: 10)
        }
    }
}
