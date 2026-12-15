import DeskCore
import SwiftUI

/// The Flow overview (figure C): every open track as a row, every holder and PR as a token in the column where the work
/// waits. The bottleneck column wears the prism ring. It fills the window's content in place of the conversation and the board.
struct FlowView: View {
    var store: DeskStore
    var model: WindowModel
    @State private var width: CGFloat = 0
    @Environment(\.colorScheme) private var scheme
    @Environment(\.lanes) private var lanes

    var body: some View {
        let _ = BodyProbe.hit("flow")
        let work = store.work
        let now = store.now
        let plan = FlowPlan.of(BoardPlan.cards(work))
        let pulse = Pulse.of(plan, needsYou: store.board.needsYou.count, now: now)
        let stats = FlowStats.of(plan, needsYou: pulse.needsYou)
        ScrollView {
            VStack(alignment: .leading, spacing: Space.xl) {
                header(pulse, stats, now: now)
                if plan.rows.isEmpty {
                    Text("No open tracks.").font(.body).foregroundStyle(Theme.ink3)
                } else {
                    grid(plan, now: now)
                }
                if let callout = FlowCallout.of(plan, now: now) { calloutLine(callout) }
            }
            .padding(.horizontal, Space.xl)
            .padding(.top, Space.xxl)
            .padding(.bottom, Space.xl)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width = $0 }
    }

    // MARK: Header

    private func header(_ pulse: Pulse, _ stats: FlowStats, now: Date) -> some View {
        HStack(alignment: .top, spacing: Space.xl) {
            (Text(pulse.lead).foregroundStyle(Theme.ink) + Text(" " + pulse.rest).foregroundStyle(Theme.ink2))
                .font(.prismDisplay)
                .frame(maxWidth: .infinity, alignment: .leading)
            HStack(alignment: .top, spacing: Space.xl) {
                stat("\(stats.needsYou)", "needs you", color: stats.needsYou > 0 ? Theme.question : Theme.ink)
                stat("\(stats.working)", "working", color: Theme.ink)
                stat(stats.bottleneck == nil ? "\u{2013}" : "\(stats.bottleneckCount)", stats.bottleneck.map(Self.bottleneckLabel) ?? "no bottleneck", color: stats.bottleneck == nil ? Theme.ink4 : Theme.warn)
                stat(stats.oldestSince.map { Theme.ago($0, now: now) } ?? "\u{2013}", "oldest wait", color: stats.oldestSince == nil ? Theme.ink4 : Theme.ink)
            }
            .fixedSize()
        }
    }

    private static func bottleneckLabel(_ column: FlowColumn) -> String {
        switch column {
        case .you: "decisions"
        case .others: "tracks waiting"
        default: "in \(column.title)"
        }
    }

    private func stat(_ number: String, _ label: String, color: Color) -> some View {
        VStack(alignment: .leading, spacing: Space.xxs) {
            Text(number).font(.prismStat).foregroundStyle(color)
            Text(label).font(.prismMeta).foregroundStyle(Theme.ink2)
        }
    }

    // MARK: Grid

    private func grid(_ plan: FlowPlan, now: Date) -> some View {
        let inner = max(0, width - 2 * Space.xl)
        let columns = FlowLayout.widths(in: plan, total: inner, head: Theme.flowHeadWidth, gutter: Theme.flowGutterWidth, minimum: Theme.flowColumnMinWidth)
        let gridWidth = Theme.flowHeadWidth + columns.reduce(0) { $0 + $1.width }
        return ScrollView(.horizontal) { gridBody(plan, columns: columns, now: now).frame(width: gridWidth) }
    }

    private func gridBody(_ plan: FlowPlan, columns: [(column: FlowColumn, width: Double, gutter: Bool)], now: Date) -> some View {
        VStack(alignment: .leading, spacing: Space.none) {
            HStack(alignment: .firstTextBaseline, spacing: Space.none) {
                Text("Tracks").font(.prismMeta).foregroundStyle(Theme.ink3).frame(width: Theme.flowHeadWidth, alignment: .leading)
                ForEach(columns, id: \.column) { c in
                    columnTitle(c.column, plan: plan, bottleneck: plan.bottleneck == c.column).frame(width: c.width, alignment: .leading)
                }
            }
            .padding(.vertical, Space.s)
            ForEach(plan.rows) { row in
                Rectangle().fill(Theme.hairline).frame(height: 1)
                rowView(row, columns: columns, now: now)
            }
        }
        .overlay(alignment: .topLeading) {
            if let bottleneck = plan.bottleneck, let at = columns.firstIndex(where: { $0.column == bottleneck }) {
                let x = Theme.flowHeadWidth + columns[..<at].reduce(0) { $0 + $1.width }
                RoundedRectangle(cornerRadius: Space.m, style: .continuous)
                    .strokeBorder(AngularGradient(colors: PrismWall.stops(scheme), center: .center), lineWidth: 1.5)
                    .frame(width: columns[at].width)
                    .frame(maxHeight: .infinity)
                    .offset(x: x)
                    .allowsHitTesting(false)
            }
        }
    }

    private func columnTitle(_ column: FlowColumn, plan: FlowPlan, bottleneck: Bool) -> some View {
        let n = plan.count(column)
        let gutter = FlowLayout.isGutter(column, in: plan)
        return HStack(spacing: Space.xs) {
            Text(column.title).font(.prismMeta).foregroundStyle(bottleneck ? Theme.ink : gutter ? Theme.ink3 : Theme.ink2).lineLimit(1)
            if !gutter { Text("\(n)").font(.prismMeta).foregroundStyle(Theme.ink3) }
        }
        .padding(.horizontal, Space.m)
    }

    private func rowView(_ row: FlowRow, columns: [(column: FlowColumn, width: Double, gutter: Bool)], now: Date) -> some View {
        HStack(alignment: .top, spacing: Space.none) {
            rowHead(row).frame(width: Theme.flowHeadWidth, alignment: .topLeading)
            ForEach(columns, id: \.column) { c in
                VStack(alignment: .leading, spacing: Space.xs) {
                    ForEach(row.tokens(in: c.column)) { token in tokenView(token, row: row, now: now) }
                }
                .padding(.horizontal, Space.s)
                .frame(width: c.width, alignment: .topLeading)
            }
        }
        .padding(.vertical, Space.m)
    }

    private func rowHead(_ row: FlowRow) -> some View {
        let brief = row.brief
        let steps = brief.track.milestones ?? []
        return Button { model.selection = .track(brief.id) } label: {
            HStack(alignment: .top, spacing: Space.s) {
                LaneChip(color: Theme.lane(lanes[brief.id]))
                VStack(alignment: .leading, spacing: Space.xs) {
                    Text(brief.track.name).font(.prismName).foregroundStyle(row.stalled ? Theme.warn : Theme.ink)
                        .lineLimit(2).fixedSize(horizontal: false, vertical: true)
                    if let text = brief.summaryLead {
                        Text(text).font(.body).foregroundStyle(Theme.ink2).lineLimit(2).fixedSize(horizontal: false, vertical: true)
                    }
                    if !steps.isEmpty { MilestoneBar(steps: steps, lane: Theme.lane(lanes[brief.id])).frame(maxWidth: 120) }
                }
                Spacer(minLength: Space.none)
            }
            .padding(Space.s)
            .background(RoundedRectangle(cornerRadius: Space.s, style: .continuous).fill(row.stalled ? Theme.warn.opacity(0.08) : .clear))
            .contentShape(Rectangle())
        }
        .buttonStyle(RowButtonStyle(radius: Space.s, informs: true))
        .padding(.trailing, Space.s)
        .help("Show \(brief.track.name) in the sidebar")
    }

    // MARK: Tokens

    @ViewBuilder
    private func tokenView(_ token: FlowToken, row: FlowRow, now: Date) -> some View {
        switch token.kind {
        case .pr(let pr): PRToken(pr: pr, url: Landing.url(pr: pr.pr, links: row.brief.track.links ?? []), now: now)
        case .holder(let line): HolderToken(line: line, stalled: row.stalled)
        }
    }

    // MARK: Callout

    private func calloutLine(_ callout: FlowCallout) -> some View {
        let links = store.work.tracks.flatMap { $0.links ?? [] }
        return HStack(alignment: .firstTextBaseline, spacing: Space.m) {
            Text(callout.text).font(.body).foregroundStyle(Theme.ink)
            if let url = Landing.url(pr: callout.oldest.pr, links: links) { LinkChip(title: "Open in GitHub", url: url) }
        }
    }
}

/// An open PR as a small card: its name and age, then its title.
private struct PRToken: View {
    var pr: TrackPR
    var url: URL?
    var now: Date

    private var name: some View { Text(PRName.short(pr.pr)).font(.prismMono).foregroundStyle(Theme.ink) }
    private var age: some View {
        Text(Theme.ago(pr.since, now: now)).font(.prismMeta).fixedSize()
            .foregroundStyle(now.timeIntervalSince(pr.since) > Theme.staleAfter ? Theme.warn : Theme.ink3)
    }

    var body: some View {
        Button { if let url { NSWorkspace.shared.open(url) } } label: {
            VStack(alignment: .leading, spacing: Space.xxs) {
                // The age sits at the trailing edge; a name too long for that line takes its own and the age goes under it.
                ViewThatFits(in: .horizontal) {
                    HStack(alignment: .firstTextBaseline, spacing: Space.xs) { name.fixedSize(); Spacer(minLength: Space.xxs); age }
                    VStack(alignment: .leading, spacing: Space.xxs) { name.fixedSize(horizontal: false, vertical: true); age }
                }
                if !pr.title.isEmpty { Text(pr.title).font(.prismMeta).foregroundStyle(Theme.ink2).lineLimit(1) }
            }
            .padding(Space.s)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .buttonStyle(RowButtonStyle(fill: Theme.cardFill, radius: Space.s, card: true))
        .help(url?.absoluteString ?? pr.pr)
    }
}

/// The track's holder as a token: its mark and the words, with a dashed edge, since it is not a PR.
private struct HolderToken: View {
    var line: HolderLine
    var stalled: Bool

    var body: some View {
        let color = stalled ? Theme.warn : Theme.ink2
        HStack(alignment: .firstTextBaseline, spacing: Space.s) {
            Text("A").font(.body).hidden().frame(width: Theme.dotSize).overlay { HolderMark(holder: line.holder) }
            Text(words).font(.body).foregroundStyle(color).lineLimit(2).fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: Space.none)
        }
        .padding(Space.s)
        .overlay { RoundedRectangle(cornerRadius: Space.s, style: .continuous).strokeBorder(stalled ? Theme.warn : Theme.hairline, style: StrokeStyle(lineWidth: 1, dash: [3, 3])) }
    }

    private var words: String {
        switch line.holder {
        case .you: line.detail ?? line.lead
        case .discussing: line.sentence
        case .agent: line.detail ?? "working"
        case .others(let person): person
        case .watching: line.detail ?? line.lead
        case .stalled: "Stalled"
        case .stage: line.lead
        }
    }
}
