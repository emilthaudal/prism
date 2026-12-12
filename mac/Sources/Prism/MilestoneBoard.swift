import DeskCore
import SwiftUI

/// A card per open track with its goal and how far it is. The sidebar says what the track does
/// now; this says where it is going, how much is done and what comes next.
struct MilestoneSection: View {
    var store: DeskStore
    var model: WindowModel
    /// The cards, the ones with an open question first.
    var briefs: [TrackBrief]
    var snapshot: Snapshot
    var needsYou: [Question]
    /// The question the composer has.
    var active: String?
    var now: Date
    /// The cards folded out to their checklist. A click folds a card out and back; it never changes what the
    /// conversation shows, which only the sidebar does (Emil, 27 Nov).
    @State private var opened: Set<String> = []
    @Environment(\.accessibilityReduceMotion) private var reduce

    var body: some View {
        let _ = BodyProbe.hit("milestones")
        if !briefs.isEmpty {
            SectionHeading("Tracks", count: briefs.count)
            BoardGroup {
                ForEach(briefs) { brief in track(brief) }
            }
            // A demo script folds a card with `milestones:ID`.
            .onChange(of: model.foldRequest) { _, request in
                if let target = request?.target, target.hasPrefix("milestones:") { toggle(String(target.dropFirst("milestones:".count))) }
            }
        }
    }

    /// One surface per track: the card, and under it what the track asks of Emil.
    private func track(_ brief: TrackBrief) -> some View {
        let asks = needsYou.filter { $0.track == brief.id }
        return VStack(alignment: .leading, spacing: Space.none) {
            // The asks sit beside the fold button, not in it: no button inside a button.
            MilestoneCard(brief: brief, open: opened.contains(brief.id), now: now, toggle: { toggle(brief.id) }) { branch in
                Task { await store.sendMessage(Landing.message(track: brief.track.name, branch: branch)) }
            }
            .targetID("milestones:\(brief.id)")
            ForEach(Array(Set(asks.map(\.dialog))).sorted(), id: \.self) { dialog in
                StagedBar(store: store, dialog: dialog).padding(.horizontal, Theme.boardCardPadding).padding(.bottom, Space.s)
            }
            ForEach(asks) { q in
                QuestionCard(store: store, question: q, track: snapshot.track(q.track), session: snapshot.session(q.session), selected: q.id == active, now: now, inline: true) { model.pick(q.id) }
                    .arrives(q.id)
            }
        }
        .overlay {
            RoundedRectangle(cornerRadius: Theme.cardRadius, style: .continuous)
                .strokeBorder(.tint, lineWidth: 1.5)
                .opacity(asks.contains { $0.id == active } ? 1 : 0)
                .animation(Motion.fades(Motion.settle, reduce: reduce), value: active)
                .geometryGroup()
                .allowsHitTesting(false)
        }
    }

    private func toggle(_ id: String) {
        withAnimation(Motion.moves(Motion.quick, reduce: reduce)) {
            if opened.contains(id) { opened.remove(id) } else { opened.insert(id) }
        }
    }
}

struct MilestoneCard: View {
    var brief: TrackBrief
    /// Open shows every milestone, the check and the links; closed shows the rail and the next one.
    var open: Bool
    var now: Date
    var toggle: () -> Void
    /// Lands the branch: sends the desk the message that merges it.
    var land: (String) -> Void

    @Environment(\.lanes) private var lanes
    private var steps: [Milestone] { brief.track.milestones ?? [] }
    /// The rail's dots and the checklist's marks are the same marks: folding out moves each dot to its line.
    @Namespace private var marks

    var body: some View {
        Button(action: toggle) { card }
            .buttonStyle(RowButtonStyle(fill: Theme.cardFill, radius: Theme.cardRadius, informs: true))
    }

    private var card: some View {
        let lane = Theme.lane(lanes[brief.id])
        return VStack(alignment: .leading, spacing: Space.s) {
            HStack(spacing: Space.s) {
                LaneChip(color: lane)
                Text(brief.track.name).font(.body.weight(.medium)).lineLimit(1).truncationMode(.tail).layoutPriority(1)
                Spacer(minLength: Space.xs)
                if !steps.isEmpty {
                    Text("\(brief.track.milestonesDone) of \(steps.count)").font(.prismMeta).foregroundStyle(.secondary).monospacedDigit().fixedSize()
                }
            }
            if let goal = brief.goal {
                Text(goal).font(.body).foregroundStyle(.secondary).lineLimit(2).truncationMode(.tail).frame(maxWidth: .infinity, alignment: .leading)
            }
            if steps.isEmpty {
                // No milestones written: today's plan is the nearest thing to "how far".
                if let today = brief.today { labelled("Today", today) }
                if let landing = brief.landing { landingLine(landing) }
            } else if open {
                VStack(alignment: .leading, spacing: Space.xs) {
                    ForEach(Array(steps.enumerated()), id: \.offset) { i, step in row(i, step, next: i == brief.track.milestonesDone, lane: lane) }
                }
                .padding(.top, Space.xxs)
                staleNote
                if let landing = brief.landing { landingLine(landing) }
            } else {
                MilestoneRail(steps: steps, lane: lane, marks: marks).padding(.vertical, Space.xxs)
                if let next = brief.track.nextMilestone {
                    HStack(alignment: .firstTextBaseline, spacing: Space.s) {
                        Text("Next").font(.body).foregroundStyle(.secondary)
                        nextTitle(next.title)
                        Spacer(minLength: 0)
                    }
                    staleNote
                    if let landing = brief.landing { landingLine(landing) }
                } else if let landing = brief.landing {
                    landingLine(landing)
                } else {
                    labelled("Done", steps.last?.title ?? "")
                }
            }
            if let live = brief.live {
                HStack(spacing: Space.s) {
                    MilestoneMark(state: .next, lane: lane, size: MilestoneMark.dot)
                    Text(live).font(.prismMono).foregroundStyle(.secondary).lineLimit(1).truncationMode(.tail)
                    Spacer(minLength: 0)
                }
            }
            if open {
                if let check = brief.check {
                    Text(check.wakeLine + (check.ranAt.map { " · checked " + Theme.ago($0, now: now) + " ago" } ?? ""))
                        .font(.prismMeta).foregroundStyle(.secondary).lineLimit(2)
                }
                let keys = brief.links.filter { $0.jiraKey != nil }
                if !keys.isEmpty {
                    WrapLayout(spacing: Space.s) {
                        ForEach(keys) { link in JiraChip(key: link.jiraKey ?? "", url: link.url) }
                    }
                }
            }
        }
        .padding(Theme.boardCardPadding)
        // While the card grows, the checklist shows only as far as the card has got.
        .clipShape(RoundedRectangle(cornerRadius: Theme.cardRadius, style: .continuous))
    }

    /// The next milestone's name, the same text closed ("Next Merged") and in the checklist: it moves, it is not redrawn.
    private func nextTitle(_ title: String) -> some View {
        Text(title).font(.body).lineLimit(1).truncationMode(.tail)
            .matchedGeometryEffect(id: "next", in: marks, properties: .position, anchor: .leading)
    }

    /// Quiet, and only once the milestones have sat over a day while the track moved on.
    @ViewBuilder
    private var staleNote: some View {
        if let changed = brief.track.staleMilestonesAt(now: now) {
            Text("milestones set \(Theme.ago(changed, now: now)) ago").font(.prismMeta).foregroundStyle(.secondary)
        }
    }

    /// The card's last line: a PR in review, or a finished branch to land.
    @ViewBuilder
    private func landingLine(_ landing: Landing) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: Space.s) {
            switch landing {
            case .inReview(let pr, let state, let url, let changes):
                let name = [PRName.short(pr), state].compactMap { $0 }.joined(separator: " · ")
                Text("In review").font(.prismMeta).foregroundStyle(.secondary)
                if let url { PRLink(title: name, url: url) } else { Text(name).font(.prismMeta).lineLimit(1) }
                Spacer(minLength: Space.xs)
                if let changes { DiffStat(changes: changes).fixedSize() }
            case .ready(let branch, let changes):
                Text("Ready").font(.body).foregroundStyle(.secondary)
                Text(branch).font(.prismMono).foregroundStyle(.secondary).lineLimit(1).truncationMode(.middle)
                Spacer(minLength: Space.xs)
                DiffStat(changes: changes)
                Button("Land") { land(branch) }
                    .buttonStyle(.borderedProminent)
                    .controlSize(.small)
            }
        }
    }

    private func labelled(_ label: String, _ text: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: Space.s) {
            Text(label).font(.body).foregroundStyle(.secondary)
            Text(text).font(.body).lineLimit(1).truncationMode(.tail)
            Spacer(minLength: 0)
        }
    }

    private func row(_ i: Int, _ step: Milestone, next: Bool, lane: Color) -> some View {
        HStack(spacing: Space.s) {
            MilestoneMark(state: step.done ? .reached : next ? .next : .later, lane: lane, size: MilestoneMark.listed)
                .matchedGeometryEffect(id: i, in: marks)
            if next {
                nextTitle(step.title)
            } else {
                Text(step.title).font(.body).foregroundStyle(step.done ? .secondary : .primary).lineLimit(1).truncationMode(.tail)
            }
            if next { Text("next").font(.prismMeta).foregroundStyle(.secondary) }
            Spacer(minLength: 0)
            if let pr = step.pr {
                let name = [PRName.short(pr), step.prState].compactMap { $0 }.joined(separator: " · ")
                if let url = Landing.url(pr: pr, links: brief.track.links ?? []) { PRLink(title: name, url: url) } else { Text(name).font(.prismMeta).foregroundStyle(.secondary).lineLimit(1) }
            }
        }
    }
}

/// The PR's name as a link: pointer and underline under the cursor, the URL as its tooltip.
struct PRLink: View {
    var title: String
    var url: URL
    @State private var hovering = false

    var body: some View {
        Button { NSWorkspace.shared.open(url) } label: {
            Text(title).font(.prismMeta).underline(hovering).lineLimit(1).foregroundStyle(Theme.accent)
        }
        .buttonStyle(.plain)
        .onHover { inside in
            hovering = inside
            if inside { NSCursor.pointingHand.push() } else { NSCursor.pop() }
        }
        .help(url.absoluteString)
    }
}

/// A Jira key as a quiet capsule: no border, a faint fill, opens the issue.
struct JiraChip: View {
    var key: String
    var url: URL

    var body: some View {
        Button { NSWorkspace.shared.open(url) } label: {
            Text(key).font(.prismMeta).foregroundStyle(.secondary)
                .padding(.horizontal, Space.s)
                .frame(height: Theme.chipHeight)
                .background(.quaternary, in: Capsule())
        }
        .buttonStyle(.plain)
        .help(url.absoluteString)
    }
}

/// One milestone's mark, the same in the rail and in the checklist: filled in the track's colour when reached, a ring for the next, faint after it.
struct MilestoneMark: View {
    enum State { case reached, next, later }
    var state: State
    var lane: Color
    var size: CGFloat
    static let dot: CGFloat = 8
    static let listed: CGFloat = 14

    var body: some View {
        Group {
            switch state {
            case .reached:
                Circle().fill(lane)
            case .next: Circle().strokeBorder(lane, lineWidth: 2)
            // A faint dot on the rail; in the list a hairline ring, so an open step doesn't read as a grey blob.
            case .later:
                if size >= Self.listed { Circle().strokeBorder(.tertiary, lineWidth: 1.5) } else { Circle().fill(.quaternary) }
            }
        }
        .frame(width: size, height: size)
    }
}

/// The milestones as a line of dots in the track's colour.
struct MilestoneRail: View {
    var steps: [Milestone]
    var lane: Color
    var marks: Namespace.ID

    var body: some View {
        let done = steps.filter(\.done).count
        HStack(spacing: Space.xxs) {
            ForEach(Array(steps.enumerated()), id: \.offset) { i, _ in
                if i > 0 {
                    Capsule().fill(i <= done ? AnyShapeStyle(lane.opacity(i < done ? 1 : 0.45)) : AnyShapeStyle(.quaternary)).frame(height: 2)
                }
                MilestoneMark(state: i < done ? .reached : i == done ? .next : .later, lane: lane, size: MilestoneMark.dot)
                    .matchedGeometryEffect(id: i, in: marks)
            }
        }
        .accessibilityElement()
        .accessibilityLabel("\(done) of \(steps.count) milestones reached")
    }
}
