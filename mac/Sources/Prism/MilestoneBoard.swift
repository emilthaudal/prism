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
    /// Open shows the checklist with its times, "Wakes when" and the links; closed shows the progress line and the next step.
    var open: Bool
    var now: Date
    var toggle: () -> Void
    /// Lands the branch: sends the desk the message that merges it.
    var land: (String) -> Void

    @Environment(\.lanes) private var lanes
    @Environment(\.accessibilityReduceMotion) private var reduce
    private var steps: [Milestone] { brief.track.milestones ?? [] }

    var body: some View {
        Button(action: toggle) { card }
            .buttonStyle(RowButtonStyle(fill: Theme.cardFill, radius: Theme.cardRadius, informs: true))
    }

    private var card: some View {
        let lane = Theme.lane(lanes[brief.id])
        return VStack(alignment: .leading, spacing: Space.s) {
            HStack(spacing: Space.s) {
                LaneChip(color: lane)
                Text(brief.track.name).font(.prismName).lineLimit(1).truncationMode(.tail).layoutPriority(1)
                Spacer(minLength: Space.xs)
                if let moved = brief.lastMoved {
                    Text(Theme.ago(moved, now: now)).font(.prismMeta).monospacedDigit().fixedSize()
                        .foregroundStyle(now.timeIntervalSince(moved) > Theme.staleAfter ? Theme.warn : Theme.ink2)
                }
            }
            holderLine
            if let lead = brief.summaryLead {
                (Text(lead).foregroundStyle(Theme.ink) + Text(brief.summaryRest.map { " · " + $0 } ?? "").foregroundStyle(Theme.ink2))
                    .font(.body).lineLimit(2).frame(maxWidth: .infinity, alignment: .leading)
            }
            ForEach(brief.openPRs) { pr in
                PRRow(pr: pr, url: Landing.url(pr: pr.pr, links: brief.track.links ?? []), now: now)
            }
            if steps.isEmpty {
                if let today = brief.today { labelled("Today", today) }
                if let landing = brief.landing { landingLine(landing) }
            } else if open {
                VStack(alignment: .leading, spacing: Space.xs) {
                    ForEach(Array(steps.enumerated()), id: \.offset) { i, step in row(step, next: i == brief.track.milestonesDone, lane: lane) }
                }
                .padding(.top, Space.xxs)
                staleNote
                if let landing = brief.landing { landingLine(landing) }
            } else {
                MilestoneBar(steps: steps, lane: lane)
                if let next = brief.track.nextMilestone {
                    HStack(alignment: .firstTextBaseline, spacing: Space.s) {
                        (Text("Next: ").foregroundStyle(Theme.ink2) + Text(next.title).foregroundStyle(Theme.ink))
                            .font(.body).lineLimit(2).frame(maxWidth: .infinity, alignment: .leading)
                        Text("\(brief.track.milestonesDone) of \(steps.count)").font(.prismMeta).foregroundStyle(Theme.ink2).fixedSize()
                    }
                    staleNote
                    if let landing = brief.landing { landingLine(landing) }
                } else if let landing = brief.landing {
                    landingLine(landing)
                } else {
                    labelled("Done", steps.last?.title ?? "")
                }
            }
            if open { openExtras }
        }
        .padding(Theme.boardCardPadding)
        // While the card grows, the checklist shows only as far as the card has got.
        .clipShape(RoundedRectangle(cornerRadius: Theme.cardRadius, style: .continuous))
    }

    /// Who has the track: the mark and the sentence, crossfading when the holder changes.
    private var holderLine: some View {
        HStack(alignment: .top, spacing: Space.s) {
            Text("A").font(.body).hidden().frame(width: Theme.dotSize).overlay { HolderMark(holder: brief.holder.holder) }
            (Text(brief.holder.lead).foregroundStyle(Theme.ink) + Text(brief.holder.detail.map { brief.holder.separator + $0 } ?? "").foregroundStyle(Theme.ink2))
                .font(.body).lineLimit(2).frame(maxWidth: .infinity, alignment: .leading)
        }
        .id(brief.holder.holder)
        .transition(.opacity)
        .animation(Motion.fades(Motion.settle, reduce: reduce), value: brief.holder.holder)
    }

    /// "Wakes when", then the Jira keys and the other links as quiet chips. A pull link is in its PR's row.
    @ViewBuilder
    private var openExtras: some View {
        if let check = brief.check {
            Text(check.wakeLine + (check.ranAt.map { ran in
                    let ago = Theme.ago(ran, now: now)
                    return ago == "now" ? " · checked just now" : " · checked \(ago) ago"
                } ?? ""))
                .font(.prismMeta).foregroundStyle(Theme.ink2).lineLimit(2)
        }
        let links = brief.links.filter { !$0.isPull }
        if !links.isEmpty {
            WrapLayout(spacing: Space.s) {
                ForEach(links) { link in LinkChip(title: link.jiraKey ?? link.title, url: link.url) }
            }
        }
    }

    /// Quiet, and only once the milestones have sat over a day while the track moved on.
    @ViewBuilder
    private var staleNote: some View {
        if let changed = brief.track.staleMilestonesAt(now: now) {
            Text("milestones set \(Theme.ago(changed, now: now)) ago").font(.prismMeta).foregroundStyle(Theme.ink2)
        }
    }

    /// The card's last line: a PR in review, or a finished branch to land.
    @ViewBuilder
    private func landingLine(_ landing: Landing) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: Space.s) {
            switch landing {
            case .inReview(let pr, let state, let url, let changes):
                let name = [PRName.short(pr), state].compactMap { $0 }.joined(separator: " · ")
                Text("In review").font(.prismMeta).foregroundStyle(Theme.ink2)
                if let url { PRLink(title: name, url: url) } else { Text(name).font(.prismMeta).lineLimit(1) }
                Spacer(minLength: Space.xs)
                if let changes { DiffStat(changes: changes).fixedSize() }
            case .ready(let branch, let changes):
                Text("Ready").font(.body).foregroundStyle(Theme.ink2)
                Text(branch).font(.prismMono).foregroundStyle(Theme.ink2).lineLimit(1).truncationMode(.middle)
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
            Text(label).font(.body).foregroundStyle(Theme.ink2)
            Text(text).font(.body).lineLimit(2).frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    /// A checklist step: its mark, its name (the next one in ink and marked), its PR, and when it was reached.
    private func row(_ step: Milestone, next: Bool, lane: Color) -> some View {
        HStack(alignment: .top, spacing: Space.s) {
            Text("A").font(.body).hidden().frame(width: MilestoneMark.dot).overlay { MilestoneMark(state: step.done ? .reached : next ? .next : .later, lane: lane, size: MilestoneMark.dot) }
            VStack(alignment: .leading, spacing: Space.xxs) {
                HStack(alignment: .firstTextBaseline, spacing: Space.s) {
                    Text(step.title).font(.body).foregroundStyle(step.done ? Theme.ink3 : next ? Theme.ink : Theme.ink2).lineLimit(next ? nil : 2)
                    if next { Text("next").font(.prismMeta).foregroundStyle(Theme.ink2).fixedSize() }
                }
                if let pr = step.pr {
                    let name = [PRName.short(pr), step.prState].compactMap { $0 }.joined(separator: " · ")
                    if let url = Landing.url(pr: pr, links: brief.track.links ?? []) { PRLink(title: name, url: url) } else { Text(name).font(.prismMeta).foregroundStyle(Theme.ink2).lineLimit(1) }
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            if let at = step.reachedAt {
                Text(at.formatted(Theme.reached)).font(.prismMeta).foregroundStyle(Theme.ink3).fixedSize()
            }
        }
    }
}

/// The holder's mark, from the app's own shapes: a diamond for Emil, a breathing dot while the agent works, a ring for
/// someone else or a PR stage or a watch, a short bar for a stalled track.
struct HolderMark: View {
    var holder: Holder
    @Environment(\.accessibilityReduceMotion) private var reduce
    @State private var dim = false

    var body: some View {
        switch holder {
        case .you: StatusDiamond(color: Theme.question)
        case .agent: Dot(color: Theme.done).opacity(dim && !reduce ? 0.35 : 1)
            .animation(reduce ? nil : Motion.breathe, value: dim)
            .onAppear { dim = true }
        case .others, .stage, .watching: Dot(color: Theme.warn, hollow: true)
        case .stalled: StatusDash(color: Theme.warn)
        }
    }
}

/// One open PR: its name, the five-step pipe and the stage with its age.
struct PRRow: View {
    var pr: TrackPR
    var url: URL?
    var now: Date

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: Space.s) {
            Group {
                if let url { PRLink(title: PRName.short(pr.pr), url: url, lines: 2) } else { Text(PRName.short(pr.pr)).font(.prismMeta).foregroundStyle(Theme.ink2).lineLimit(2) }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            PRPipe(stage: pr.stage)
            Text("\(pr.stage.label) · \(Theme.ago(pr.since, now: now))").font(.prismMeta).foregroundStyle(Theme.ink2).lineLimit(1).fixedSize()
        }
    }
}

/// CI, Review, Approved, Staging, Production: the steps passed in ink3, the one it waits at in warn, the rest in ink4.
struct PRPipe: View {
    var stage: TrackPR.Stage
    @Environment(\.accessibilityReduceMotion) private var reduce
    private static let steps = TrackPR.Stage.allCases.filter { $0 != .done }

    var body: some View {
        let at = Self.steps.firstIndex(of: stage) ?? Self.steps.count
        HStack(spacing: Space.xxs) {
            ForEach(Array(Self.steps.enumerated()), id: \.offset) { i, _ in
                // Production is where a PR is meant to end up: its step reads as passed, not as waiting.
                Capsule().fill(i < at ? Theme.ink3 : i == at ? (stage == .production ? Theme.done : Theme.warn) : Theme.ink4).frame(width: 14, height: 4)
            }
        }
        .animation(Motion.fades(Motion.settle, reduce: reduce), value: stage)
        .accessibilityElement()
        .accessibilityLabel("At \(stage.label)")
    }
}

/// The PR's name as a link: pointer and underline under the cursor, the URL as its tooltip.
struct PRLink: View {
    var title: String
    var url: URL
    /// A long repo name wraps at its hyphens rather than cut off.
    var lines = 1
    @State private var hovering = false

    var body: some View {
        Button { NSWorkspace.shared.open(url) } label: {
            Text(title).font(.prismMeta).underline(hovering).lineLimit(lines).multilineTextAlignment(.leading).foregroundStyle(Theme.accent)
        }
        .buttonStyle(.plain)
        .onHover { inside in
            hovering = inside
            if inside { NSCursor.pointingHand.push() } else { NSCursor.pop() }
        }
        .help(url.absoluteString)
    }
}

/// A Jira key or another link (CircleCI, a dashboard) as a quiet capsule: no border, a faint fill, opens it.
struct LinkChip: View {
    var title: String
    var url: URL

    var body: some View {
        Button { NSWorkspace.shared.open(url) } label: {
            Text(title).font(.prismMeta).foregroundStyle(Theme.ink2).lineLimit(1)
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
                if size >= Self.listed { Circle().strokeBorder(Theme.ink4, lineWidth: 1.5) } else { Circle().strokeBorder(Theme.ink4, lineWidth: 1.2) }
            }
        }
        .frame(width: size, height: size)
    }
}

/// The milestones as one line of segments in the track's colour: reached ones full, the next one part filled.
struct MilestoneBar: View {
    var steps: [Milestone]
    var lane: Color
    @Environment(\.accessibilityReduceMotion) private var reduce
    private static let nextFill = 0.5

    var body: some View {
        let done = steps.filter(\.done).count
        HStack(spacing: Space.xxs) {
            ForEach(Array(steps.enumerated()), id: \.offset) { i, _ in
                let fill = i < done ? 1 : i == done ? Self.nextFill : 0
                Capsule().fill(Theme.ink4.opacity(0.5)).frame(height: 4)
                    .overlay(alignment: .leading) {
                        GeometryReader { g in Capsule().fill(lane).frame(width: g.size.width * fill) }
                    }
            }
        }
        .animation(Motion.fades(Motion.settle, reduce: reduce), value: done)
        .accessibilityElement()
        .accessibilityLabel("\(done) of \(steps.count) milestones reached")
    }
}
