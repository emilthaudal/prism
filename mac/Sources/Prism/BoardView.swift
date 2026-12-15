import DeskCore
import SwiftUI

/// The board: Needs you, Reports, Tracks with their milestones, Loops, and Landed folded.
struct BoardView: View {
    var store: DeskStore
    var model: WindowModel
    var board: Board
    @State private var landedOpen = false
    @State private var handledShown = false
    /// Where each card sat before the latest change, to tell a card leaving or changing section from one arriving.
    @State private var before: [String: String] = [:]
    @State private var primed = false
    /// A demo script brings the Landed heading into view to hover it (EMI-482).
    @State private var scroll = ScrollPosition()
    @State private var recent: Set<String> = []
    @Environment(\.accessibilityReduceMotion) private var reduce
    /// Entries handled on today's calendar day; the sheet lists the full log.
    static func handledToday(_ entries: [Handled], now: Date) -> Int {
        BoardPlan.handledToday(entries, now: now).count
    }

    /// The track's name, or "Prism" for what the desk noted for itself.
    static func handledName(_ entry: Handled, in s: Snapshot) -> String {
        if entry.track == "desk" { return "Prism" }
        return s.track(entry.track)?.name ?? entry.track ?? ""
    }

    var body: some View {
        // The work, not the whole snapshot: a report or message arriving in the chat leaves the board alone (EMI-504).
        let _ = BodyProbe.hit("board")
        let s = store.work
        let now = store.now
        let active = model.activeQuestion(in: s)?.id
        let cards = BoardPlan.cards(s)
        let loose = BoardPlan.loose(board.needsYou, cards: cards)
        let placements = BoardPlan.placements(board, cards: cards)
        let motion = motion(from: before, to: placements)
        let loops = LoopBrief.all(s)
        ScrollView {
            VStack(alignment: .leading, spacing: Space.m) {
                let digest = Away.digest(lastLooked: model.away.since, now: now, snapshot: s)
                let handled = Self.handledToday(s.handled, now: now)
                title(now: now, handled: digest == nil ? handled : 0, loops: loops.isEmpty)
                PulseView(pulse: Pulse.of(FlowPlan.of(cards), needsYou: s.waitingOnYou, now: now))
                if let digest {
                    SinceSection(digest: digest, handled: s.handled.isEmpty ? 0 : handled, model: model) { handledShown = true }.arrives("away")
                }
                // What a track card holds is in its card; this is the rest, and counts only itself (the title line counts all).
                if !loose.isEmpty {
                    SectionHeading("Needs you", count: loose.count)
                    ForEach(Array(Set(loose.map(\.dialog))).sorted(), id: \.self) { dialog in
                        StagedBar(store: store, dialog: dialog).padding(.leading, Space.m)
                    }
                    ForEach(loose) { q in
                        QuestionCard(store: store, question: q, track: s.track(q.track), session: s.session(q.session), selected: q.id == active, now: now) { model.pick(q.id) }.equatable()
                            .arrives(q.id)
                    }
                }
                if !board.discussing.isEmpty {
                    SectionHeading("Being discussed", count: board.discussing.count)
                    ForEach(board.discussing) { q in
                        DiscussingRow(store: store, question: q, track: s.track(q.track))
                            .arrives(q.id)
                    }
                }
                if !board.queued.isEmpty {
                    SectionHeading("Answered, waiting to send", count: board.queued.count)
                    ForEach(board.queued) { q in
                        QueuedRow(question: q, track: s.track(q.track), now: now)
                            .arrives(q.id)
                    }
                }
                if !board.reports.isEmpty {
                    SectionHeading("Reports", count: board.reports.count)
                    BoardGroup {
                        ForEach(board.reports) { session in
                            DoneReport(store: store, session: session) { model.selection = .session(session.id) }.equatable()
                                .arrives(session.id)
                        }
                    }
                }
                KeptSection(store: store, model: model)
                // A card per open track with its goal and milestones, then the loops. What a session does now is the
                // sidebar's to say, so the board has no In flight list (EMI-481).
                MilestoneSection(store: store, model: model, briefs: cards, snapshot: s, needsYou: board.needsYou, active: active, now: now)
                LoopsSection(store: store, model: model, loops: loops, now: now)
                if !board.landed.isEmpty {
                    FoldHeading(title: "Landed", count: board.landed.count, open: landedOpen, target: "landed", toggle: toggleLanded, trailing: "Clear") {
                        store.dismissLanded(board.landed.map(\.id))
                    }
                    if landedOpen {
                        VStack(spacing: Space.xs) {
                            ForEach(board.landed) { session in
                                LaneRow(session: session, detail: session.changes?.branch ?? "merged", dismiss: { store.dismissLanded([session.id]) }).equatable()
                                    .arrives(session.id)
                            }
                        }
                        .padding(.top, Space.xs)
                    }
                }
            }
            .scrollTargetLayout()
            .padding(Space.l)
            .environment(\.arrivals, motion.arrivals)
            .animation(motion.layout, value: placements)
        }
        .scrollPosition($scroll)
        .sheet(isPresented: $handledShown) { HandledSheet(store: store, now: now) }
        .onChange(of: model.hoveredTarget) { _, target in
            if let target, Self.foldTargets.contains(target) { scroll.scrollTo(id: target, anchor: .center) }
        }
        .onAppear {
            before = placements
            primed = true
        }
        .onChange(of: placements) { old, new in
            recent = Set(new.filter { old[$0.key] != $0.value }.keys)
            before = new
        }
        .onChange(of: model.foldRequest) { _, request in
            switch request?.target {
            case "landed": toggleLanded()
            default: break
            }
        }
    }

    /// The targets a demo script scrolls into view before hovering them.
    private static let foldTargets: Set<String> = ["landed"]

    /// How the board changes: a session changing section settles, a card leaving closes the gap as it fades, a card
    /// arriving makes room. Nothing animates on first load or while the window is not on screen.
    private func motion(from old: [String: String], to new: [String: String]) -> (arrivals: Arrivals, layout: Animation?) {
        guard model.windowVisible, primed else { return (Arrivals(), nil) }
        let moved = new.contains { id, section in old[id].map { $0 != section } ?? false }
        let left = old.keys.contains { new[$0] == nil }
        let layout = moved ? Motion.settle : (left ? Motion.quick : Motion.arrive)
        let fresh = Set(new.filter { old[$0.key] != $0.value }.keys).union(recent)
        return (Arrivals(fade: moved ? Motion.settle : Motion.fade, fresh: fresh, leaving: reduce ? nil : Motion.fade), Motion.moves(layout, reduce: reduce))
    }

    /// "Board" and the time at the trailing edge; the handled log's button sits here only while "Since you looked" is not up to hold it.
    private func title(now: Date, handled: Int, loops: Bool) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: Space.s) {
            Text("Board").font(.prismTitle)
            Spacer(minLength: Space.s)
            if !store.work.handled.isEmpty && !model.away.showing {
                Button("Today: \(handled) handled") { handledShown = true }
                    .buttonStyle(.plain)
                    .font(.body.monospacedDigit())
                    .foregroundStyle(Theme.ink2)
            }
            if loops { OvernightButton(model: model) }
            Text(now.formatted(.dateTime.weekday(.abbreviated).hour().minute().locale(Theme.locale))).font(.prismMeta.monospacedDigit()).foregroundStyle(Theme.ink3)
        }
        .boardText()
    }

    private func toggleLanded() {
        withAnimation(Motion.moves(Motion.quick, reduce: reduce)) { landedOpen.toggle() }
    }
}

/// Everything the desk handled, newest first; Undo works on a row as it did on the board.
struct HandledSheet: View {
    var store: DeskStore
    var now: Date
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        let s = store.work
        VStack(alignment: .leading, spacing: Space.m) {
            HStack {
                Text("Handled").font(.prismTitle)
                Spacer(minLength: Space.s)
                Button("Done") { dismiss() }.keyboardShortcut(.cancelAction)
            }
            ScrollView {
                VStack(alignment: .leading, spacing: Space.none) {
                    ForEach(s.handled.reversed()) { entry in
                        HandledRow(store: store, entry: entry, trackName: BoardView.handledName(entry, in: s), now: now)
                    }
                }
                .padding(.horizontal, -Space.m)
            }
        }
        .padding(Space.l)
        .frame(width: 440, height: 480)
    }
}

/// A board section's heading that folds its rows: the chevron on the text edge and a shade that fits the label.
struct FoldHeading: View {
    var title: String
    var count: Int
    var open: Bool
    /// The demo scripts' name for it (`hover`, `fold`), and the id the board scrolls to.
    var target: String
    var toggle: () -> Void
    /// A plain button at the trailing edge, such as "Clear".
    var trailing: String? = nil
    var trailingAction: () -> Void = {}

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: Space.s) {
            fold
            if let trailing {
                Spacer(minLength: Space.s)
                Button(trailing, action: trailingAction).buttonStyle(.link).font(.prismMeta)
            }
        }
        .padding(.horizontal, Space.m - Space.s)
        .padding(.top, Space.m - Space.xs)
        .padding(.trailing, trailing == nil ? 0 : Space.s)
    }

    private var fold: some View {
        Button(action: toggle) {
            HStack(alignment: .firstTextBaseline, spacing: Space.xs) {
                Image(systemName: "chevron.right")
                    .font(.prismMeta.weight(.medium))
                    .foregroundStyle(Theme.ink2)
                    .rotationEffect(.degrees(open ? 90 : 0))
                SectionHeading(title, count: count, bare: true)
            }
            // The shade is the label's own box: even padding inside it, and the chevron on the text edge.
            .padding(.horizontal, Space.s)
            .padding(.vertical, Space.xs)
        }
        .buttonStyle(RowButtonStyle())
        .targetID(target)
        .id(target)
    }
}

/// A board section's rows as one soft sheet, with a hairline between them: five tracks read as one object, and a
/// milestone card that folds out grows inside it (EMI-480).
struct BoardGroup<Content: View>: View {
    @ViewBuilder var content: Content

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: Theme.cardRadius, style: .continuous)
        VStack(alignment: .leading, spacing: Space.none) {
            Group(subviews: content) { rows in
                ForEach(Array(rows.enumerated()), id: \.element.id) { i, row in
                    if i > 0 { Rectangle().fill(Theme.hairline).frame(height: 1).padding(.horizontal, Theme.boardCardPadding) }
                    // One piece as the board moves: the row settles at its new place as a whole, instead of each text,
                    // label and button inside it animating its own frame (which slid them apart and set every line again
                    // on each frame of the move).
                    row.geometryGroup()
                }
            }
        }
        .background(Theme.cardFill, in: shape)
        .clipShape(shape)
    }
}

struct SectionHeading: View {
    var title: String
    var count: String

    /// Inside a button that pads its own label: no padding here, so a hover shade fits the text.
    var bare = false

    init(_ title: String, count: Int, bare: Bool = false) {
        self.title = title
        self.count = "\(count)"
        self.bare = bare
    }

    init(_ title: String, detail: String) {
        self.title = title
        self.count = detail
    }

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: Space.s) {
            Text(title).font(.body.weight(.medium)).foregroundStyle(Theme.ink2)
            Text(count).font(.body.monospacedDigit()).foregroundStyle(Theme.ink2)
        }
        .padding(.top, bare ? 0 : Space.m)
        .padding(.horizontal, bare ? 0 : Space.m)
    }
}

/// One thing the desk did on its own. A close, answer or start Emil can take back gets a button that does what u does in the pane.
struct HandledRow: View {
    var store: DeskStore
    var entry: Handled
    var trackName: String
    var now: Date

    @State private var hovering = false
    @Environment(WindowModel.self) private var model: WindowModel?

    var body: some View {
        VStack(alignment: .leading, spacing: Space.xxs) {
            HStack(alignment: .firstTextBaseline, spacing: Space.xs) {
                Text(trackName)
                    .font(.body.weight(.medium))
                    .lineLimit(1)
                    .truncationMode(.middle)
                if let kind = entry.kind, !kind.isEmpty {
                    Text(kind).font(.subheadline).foregroundStyle(Theme.ink2).fixedSize()
                }
                Spacer(minLength: Space.s)
                // The way back is there when the pointer is on the row; at rest the list reads as a log.
                if entry.undone == true {
                    Text("Taken back").font(.prismMeta).foregroundStyle(Theme.ink2).fixedSize()
                } else if entry.canUndo && hovering {
                    Button(entry.undoLabel) { Task { await store.undoHandled(entry.id) } }
                        .buttonStyle(.link)
                        .font(.subheadline.weight(.medium))
                        .fixedSize()
                } else {
                    Text(Theme.ago(entry.at, now: now)).font(.prismMeta).foregroundStyle(Theme.ink2).fixedSize()
                }
            }
            if let did = entry.did, !did.isEmpty {
                Text(did)
                    .font(.subheadline)
                    .foregroundStyle(Theme.ink2)
                    .lineLimit(2)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(.vertical, Space.s)
        .padding(.horizontal, Space.m)
        .contentShape(Rectangle())
        .onHover { hovering = $0 && (model?.pointerLive ?? true) }
        .contextMenu {
            if entry.canUndo { Button(entry.undoLabel) { Task { await store.undoHandled(entry.id) } } }
        }
        .opacity(entry.undone == true ? 0.6 : 1)
    }
}

/// An answer recorded while its agent waited on a prompt, or could not be typed into: one quiet
/// line, until the agent takes it.
struct QueuedRow: View {
    var question: Question
    var track: Track?
    var now: Date

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: Space.s) {
            Image(systemName: "clock").font(.prismMeta).foregroundStyle(Theme.ink2).frame(width: Space.l)
            VStack(alignment: .leading, spacing: Space.xxs) {
                Text("\(question.id) \(track?.name ?? "Prism")").font(.body.weight(.medium)).lineLimit(1)
                Text("Sent when its agent can take it").font(.prismMeta).foregroundStyle(Theme.ink2).lineLimit(1)
            }
            Spacer(minLength: Space.s)
        }
        .padding(.vertical, Space.xs)
        .padding(.horizontal, Space.m)
    }
}

/// A decision Emil took to Rex: its track is paused until he hands it back, here or by ending claude there.
struct DiscussingRow: View {
    var store: DeskStore
    var question: Question
    var track: Track?

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: Space.s) {
            Dot(color: Theme.question, hollow: true)
                .frame(width: Space.l)
                .alignmentGuide(.firstTextBaseline) { $0[VerticalAlignment.center] + Theme.dotSize / 2 }
            VStack(alignment: .leading, spacing: Space.xxs) {
                Text("\(question.id) \(track?.name ?? "Prism")").font(.body.weight(.medium)).lineLimit(1)
                Text("In Rex\(question.discussingAt.map { " since " + $0.formatted(Theme.time) } ?? ""). The track is paused.")
                    .font(.prismMeta).foregroundStyle(Theme.ink2).lineLimit(2)
            }
            Spacer(minLength: Space.s)
            Button("Hand Back") { Task { await store.handBack(discussed: question) } }
                .controlSize(.small)
                .help("The track goes on from what you agreed. If you typed nothing, the decision is open again.")
        }
        .padding(.vertical, Space.xs)
        .padding(.horizontal, Space.m)
    }
}

/// One decision: the id, where it came from, the evidence, and an answer in one click.
struct QuestionCard: View {
    @Environment(\.lanes) private var lanes
    var store: DeskStore
    var question: Question
    var track: Track?
    var session: Session?
    var selected: Bool
    @Environment(\.accessibilityReduceMotion) private var reduce
    @Environment(WindowModel.self) private var model: WindowModel?
    var now: Date
    /// Inside its track's card: no surface or ring of its own, and no track name to repeat.
    var inline = false
    var pick: () -> Void

    var body: some View {
        let _ = BodyProbe.hit("question-card")
        Button(action: pick) { card }
            .buttonStyle(RowButtonStyle(fill: inline ? .clear : Theme.cardFill, radius: Theme.cardRadius, card: true, informs: inline, decides: !inline))
            .targetID("card:\(question.id)")
    }

    @ViewBuilder
    private var card: some View {
        let permission = session?.waitsOnPermission == true
        let counting = store.answers.pending(for: question.id) != nil || store.answers.batch(containing: question.id) != nil
        VStack(alignment: .leading, spacing: Space.s) {
            HStack(spacing: Space.s) {
                // The same diamond as a session's row that needs Emil, at the card's size.
                StatusDiamond(color: permission ? Theme.alert : Theme.question, size: Theme.spinnerSize)
                Text(question.id).font(.prismID).foregroundStyle(Theme.ink2).fixedSize()
                if !inline {
                    if let lane = track.map { Theme.lane(lanes[$0.id]) } { LaneChip(color: lane) }
                    Text(track?.name ?? session?.displayName ?? "Prism").font(.body.weight(.medium)).lineLimit(1).layoutPriority(1)
                }
                Spacer(minLength: Space.xs)
                Text([question.from.map { $0 == "agent" ? "agent" : "from \($0)" }, Theme.ago(question.createdAt, now: now)].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · "))
                    .font(.prismMeta)
                    .foregroundStyle(Theme.ink3)
                    .lineLimit(1)
                    .fixedSize()
            }
            // The card is a summary: a long ask reads in full in the composer.
            Text(Theme.questionMarkdown(Theme.questionText(question.question).headline))
                .font(.prismQuestion)
                .lineLimit(6)
                .fixedSize(horizontal: false, vertical: true)
            if let evidence = question.evidence, !evidence.isEmpty {
                VStack(alignment: .leading, spacing: Space.xs) {
                    ForEach(Array(evidence.enumerated()), id: \.offset) { _, line in
                        HStack(alignment: .firstTextBaseline, spacing: Space.s) {
                            // The app's own done dot, not a glyph (DESIGN.md: status marks are the app's shapes).
                            Dot(color: Theme.done).alignmentGuide(.firstTextBaseline) { $0[VerticalAlignment.center] + Theme.dotSize / 2 }
                            Text(Theme.markdown(line.text))
                            if let source = line.source { Text(source).italic().foregroundStyle(Theme.ink2) }
                        }
                        .font(.prismMeta)
                    }
                }
            }
            AttachmentStrip(question: question, thumbnailHeight: Theme.cardThumbnail)
            if question.options.contains(where: { $0.attachment != nil }) {
                OptionAttachments(question: question)
            }
            if PourCardActions.fits(question, in: store) {
                PourCardActions(store: store, question: question)
            } else if let pending = store.answers.pending(for: question.id) {
                CountdownRow(store: store, pending: pending, named: false).transition(Motion.fadeTransition)
            } else if let batch = store.answers.batch(containing: question.id) {
                BatchCountdownRow(store: store, batch: batch).transition(Motion.fadeTransition)
            } else if let choice = store.stagedChoice(for: question.id) {
                StagedRow(label: question.label(for: choice)) { store.unstage(question.id) }
            } else if selected {
                // The composer has this one; answering twice from two places is what this line prevents.
                Label("Answering in the composer", systemImage: "circle.fill")
                    .labelStyle(AnsweringLabel())
                    .font(.prismMeta)
                    .foregroundStyle(Theme.ink2)
                    .transition(Motion.fadeTransition)
            } else {
                Group {
                    if let text = question.recommendationText {
                        Text(Theme.markdown("Recommended: \(text)"))
                            .font(.body)
                            .foregroundStyle(Theme.ink2)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    OptionButtons(question: question) { i in store.answer(question.id, choice: .option(i)) }
                }
                .transition(Motion.fadeTransition)
            }
        }
        .animation(Motion.moves(Motion.answer, reduce: reduce), value: counting)
        .animation(Motion.moves(Motion.settle, reduce: reduce), value: selected)
        .padding(inline ? EdgeInsets(top: Space.none, leading: Theme.boardCardPadding, bottom: Theme.boardCardPadding, trailing: Theme.boardCardPadding) : EdgeInsets(top: Theme.boardCardPadding, leading: Theme.boardCardPadding, bottom: Theme.boardCardPadding, trailing: Theme.boardCardPadding))
        .overlay {
            RoundedRectangle(cornerRadius: Theme.cardRadius, style: .continuous)
                .strokeBorder(.tint, lineWidth: 1.5)
                .opacity(selected && !inline ? 1 : 0)
                .animation(Motion.fades(Motion.settle, reduce: reduce), value: selected)
                // Only the opacity animates: the ring's size follows the card, which jumps under Reduce Motion.
                .geometryGroup()
        }
    }
}

/// A small accent dot, then the text: where the answer is being written.
struct AnsweringLabel: LabelStyle {
    func makeBody(configuration: Configuration) -> some View {
        HStack(spacing: Space.xs) {
            Circle().fill(.tint).frame(width: Theme.dotSize, height: Theme.dotSize)
            configuration.title
        }
    }
}

/// What each option points at: its picture with the option's number, or an Open button for a page or file.
struct OptionAttachments: View {
    var question: Question

    var body: some View {
        HStack(alignment: .top, spacing: Space.s) {
            ForEach(Array(question.options.enumerated()), id: \.offset) { i, option in
                if let a = option.attachment {
                    VStack(spacing: Space.xxs) {
                        if a.attachmentKind == .image {
                            AttachmentThumbnail(attachment: a, height: Theme.cardThumbnail) { Attachments.open(a, among: question) }
                        } else {
                            AttachmentButton(attachment: a) { Attachments.open(a, among: question) }
                        }
                        Text("\(i + 1) \(option.label)").font(.prismMeta).foregroundStyle(Theme.ink2)
                            .lineLimit(2...3).multilineTextAlignment(.center)
                    }
                    // Equal columns, the name on up to two lines under its picture rather than cut short.
                    .frame(maxWidth: .infinity)
                }
            }
        }
    }
}

/// The options as PourCardActions draws them, in the board's option style.
struct OptionButtons: View {
    var question: Question
    var pick: (Int) -> Void

    var body: some View {
        GlassEffectContainer(spacing: Space.s) {
            BoardOptionsLayout {
                ForEach(Array(question.options.enumerated()), id: \.offset) { i, option in
                    BoardOptionButton(option: option, recommended: i == question.recommendedIndex) { pick(i) }
                }
            }
        }
    }
}

/// A session on the board: what it does now and how much it changed.
struct LaneRow: View {
    @Environment(\.lanes) private var lanes
    var session: Session
    var detail: String
    /// Opens the session; a row with nothing to open is plain.
    var open: (() -> Void)?
    /// Clears the row from the board.
    var dismiss: (() -> Void)? = nil

    var body: some View {
        if let open {
            Button(action: open) { row }.buttonStyle(RowButtonStyle())
        } else {
            row
        }
    }

    private var row: some View {
        HStack(spacing: Space.s) {
            ChipIcon(chip: Sidebar.chip(for: session, questions: []), lane: session.track.map { Theme.lane(lanes[$0]) })
                .frame(width: Space.l)
            VStack(alignment: .leading, spacing: Space.xxs) {
                Text(session.displayName).font(.body.weight(.medium)).lineLimit(1).truncationMode(.middle)
                Text(detail).font(.subheadline).foregroundStyle(Theme.ink2).lineLimit(1).truncationMode(.tail)
            }
            Spacer(minLength: Space.s)
            if let changes = session.changes { DiffStat(changes: changes) }
            if let dismiss { Button("Dismiss", action: dismiss).buttonStyle(.plain).foregroundStyle(.tint).font(.prismMeta) }
        }
        .padding(.vertical, Space.xs)
        .padding(.horizontal, Space.m)
        .contentShape(Rectangle())
        .opacity(session.state == .idle ? 0.6 : 1)
        .help("\(session.displayName)\n\(detail)")
    }
}

/// A finished session's report: its outcome, its last answer and the git facts, until Emil dismisses or opens it.
struct DoneReport: View {
    var store: DeskStore
    var session: Session
    var open: () -> Void

    var body: some View {
        let _ = BodyProbe.hit("report-card")
        Button(action: open) { card }
            .buttonStyle(RowButtonStyle(fill: Theme.cardFill, radius: Theme.cardRadius, card: true, informs: true))
    }

    private var card: some View {
        VStack(alignment: .leading, spacing: Space.s) {
            HStack(spacing: Space.s) {
                Dot(color: Theme.done)
                Text(session.displayName).font(.body.weight(.medium)).lineLimit(1)
                Text("finished").font(.body).foregroundStyle(Theme.ink2)
                Spacer(minLength: Space.s)
                Button("Dismiss") { Task { await store.opened(session.id) } }
                    .buttonStyle(.link)
                    .font(.prismMeta)
            }
            if let answer = session.lastAnswer?.trimmingCharacters(in: .whitespacesAndNewlines), !answer.isEmpty {
                Text(Theme.markdown(answer)).font(.body).lineLimit(6).fixedSize(horizontal: false, vertical: true)
            }
            if let changes = session.changes {
                HStack(spacing: Space.s) {
                    DiffStat(changes: changes)
                    if let files = changes.files { Text("\(files) file\(files == 1 ? "" : "s")").font(.prismMeta).foregroundStyle(Theme.ink2) }
                    if let branch = changes.branch { Text(branch).font(.prismMono).foregroundStyle(Theme.ink2).lineLimit(1) }
                    Spacer(minLength: Space.s)
                    Pill(text: changes.merged == true ? "Merged" : "Not merged", color: Theme.done)
                }
            }
        }
        .padding(Theme.boardCardPadding)
    }
}
