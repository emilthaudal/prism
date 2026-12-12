import DeskCore
import SwiftUI

/// The top of the board (figure B): the pulse sentence and the flow bar of open PRs by stage.
struct PulseView: View {
    var pulse: Pulse

    var body: some View {
        VStack(alignment: .leading, spacing: Space.s) {
            (Text(pulse.lead).foregroundStyle(Theme.ink) + Text(" " + pulse.rest).foregroundStyle(Theme.ink2))
                .font(.prismLead)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
            if !pulse.stages.isEmpty {
                FlowBar(stages: pulse.stages)
                legend
            }
        }
        .boardText()
    }

    private var legend: some View {
        WrapLayout(spacing: Space.m) {
            ForEach(pulse.stages, id: \.stage) { item in
                HStack(spacing: Space.xs) {
                    Circle().fill(FlowBar.color(item.stage)).frame(width: Space.xs + Space.xxs, height: Space.xs + Space.xxs)
                    Text("\(item.count) \(FlowBar.name(item.stage))").font(.prismMeta.monospacedDigit()).foregroundStyle(Theme.ink3)
                }
                .fixedSize()
            }
        }
    }
}

/// One capsule per stage, as wide as its count.
struct FlowBar: View {
    var stages: [(stage: TrackPR.Stage, count: Int)]
    static let height: CGFloat = 6

    var body: some View {
        GeometryReader { geo in
            let gaps = Space.xxs * CGFloat(max(0, stages.count - 1))
            let total = CGFloat(stages.reduce(0) { $0 + $1.count })
            HStack(spacing: Space.xxs) {
                ForEach(stages, id: \.stage) { item in
                    Capsule().fill(Self.color(item.stage)).frame(width: (geo.size.width - gaps) * CGFloat(item.count) / total)
                }
            }
        }
        .frame(height: Self.height)
    }

    static func color(_ stage: TrackPR.Stage) -> Color {
        switch stage {
        case .ci: Theme.warn.opacity(0.65)
        case .review: Theme.warn
        case .approved: Theme.warn.opacity(0.4)
        case .staging: Theme.ink3
        case .production, .done: Theme.done
        }
    }

    static func name(_ stage: TrackPR.Stage) -> String {
        switch stage {
        case .ci: "CI"
        case .review: "review"
        case .approved: "approved"
        case .staging: "staging"
        case .production: "production"
        case .done: "done"
        }
    }
}

/// "Since you looked": the newest four things that changed, on a quiet sunk fill. The handled log opens from its header.
struct SinceSection: View {
    var digest: AwayDigest
    var handled: Int
    var model: WindowModel
    var openHandled: () -> Void
    @Environment(\.lanes) private var lanes

    var body: some View {
        VStack(alignment: .leading, spacing: Space.s) {
            HStack(alignment: .firstTextBaseline, spacing: Space.s) {
                Text(digest.sinceHeading).font(.prismMeta).foregroundStyle(Theme.ink3)
                Text("\(digest.timeline.count)").font(.prismMeta.monospacedDigit()).foregroundStyle(Theme.ink3)
                Spacer(minLength: Space.s)
                if handled > 0 {
                    Button("\(handled) handled", action: openHandled)
                        .buttonStyle(.plain)
                        .font(.prismMeta.monospacedDigit())
                        .foregroundStyle(Theme.ink2)
                }
            }
            VStack(alignment: .leading, spacing: Space.xxs) {
                ForEach(digest.recent) { entry in line(entry) }
            }
        }
        .padding(Theme.boardCardPadding)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: Theme.cardRadius, style: .continuous).fill(Theme.cardFill))
    }

    @ViewBuilder
    private func line(_ entry: AwayEntry) -> some View {
        if let target = entry.session.map({ SidebarItem.session($0) }) ?? entry.track.map({ SidebarItem.track($0) }) {
            Button { model.selection = target } label: { row(entry) }.buttonStyle(.plain)
        } else {
            row(entry)
        }
    }

    private func row(_ entry: AwayEntry) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: Space.s) {
            Text(Away.clock(entry.at, digest.timeZone)).font(.prismMeta.monospacedDigit()).foregroundStyle(Theme.ink3)
                .frame(width: Space.xxl + Space.xs, alignment: .leading)
            if let track = entry.lane { LaneChip(color: Theme.lane(lanes[track]), height: Space.m).alignmentGuide(.firstTextBaseline) { $0[.bottom] - 2 } }
            Text(entry.title).font(.body).foregroundStyle(Theme.ink).lineLimit(1).truncationMode(.tail)
            Spacer(minLength: Space.none)
        }
        .contentShape(Rectangle())
        .help([entry.title, entry.detail].compactMap { $0 }.joined(separator: "\n"))
    }
}
