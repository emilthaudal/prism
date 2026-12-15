import DeskCore
import SwiftUI

/// The conversation's scroll view, reading the model's scroll and jump requests in its own body: read in ChatView's, each
/// jump evaluated every row on screen again.
private struct ChatScroll<Content: View>: View {
    var ids: [String]
    var model: WindowModel
    @ViewBuilder var content: Content

    var body: some View {
        ArrivalScroll(ids: ids, scrollRequest: model.scrollRequest, windowVisible: model.windowVisible, jumpRequest: model.jumpRequest, pinnedChanged: { pinned in
            model.scrolledUp = !pinned
            if pinned { model.askedCursor = nil }
        }) {
            content
        }
    }
}

/// The desk's chat: Emil's messages, the desk's answers with their tool steps folded, and reports as cards.
struct ChatView: View {
    var store: DeskStore
    var model: WindowModel

    var body: some View {
        // The conversation and the questions, not the snapshot: a session's activity line leaves the chat alone.
        let conversation = store.conversation
        ChatScroll(ids: conversation.map(\.id), model: model) {
            LazyVStack(alignment: .leading, spacing: Space.none) {
                let kinds = conversation.map { Self.kind(of: $0) }
                ForEach(Array(conversation.enumerated()), id: \.element.id) { i, entry in
                    let prev = i > 0 ? (kind: kinds[i - 1], at: conversation[i - 1].at) : nil
                    Group {
                        switch entry.role {
                        case "emil":
                            EmilBubble(text: entry.text).modifier(AskedVisibility(id: entry.id, model: model))
                        case "report":
                            ChatReport(store: store, entry: entry)
                        default:
                            if entry.outcome == "reasked" {
                                ReaskedMessage(text: entry.text, at: entry.at)
                            } else {
                                let named = DecisionRefs.questions(in: entry.text, from: store.questions)
                                VStack(alignment: .leading, spacing: Space.s) {
                                    // Open questions are links in the text that load the composer; only answered ones get a line.
                                    AgentMessage(who: "Prism", text: entry.text, steps: entry.steps, at: entry.at, showsName: !Rhythm.joins(kinds[i], at: entry.at, after: prev), openIDs: Set(named.filter(\.isOpen).map(\.id))) { model.pick($0) }
                                    ForEach(named.filter { !$0.isOpen }) { q in
                                        DecisionRecord(question: q)
                                    }
                                }
                                .modifier(AnswerMarks(id: entry.id, model: model))
                            }
                        }
                    }
                    .padding(.top, Rhythm.gap(kinds[i], at: entry.at, after: prev))
                    .arrives(entry.id)
                }
            }
            .padding(.horizontal, Space.m)
            .padding(.vertical, Space.xl)
            .frame(maxWidth: Theme.chatMaxWidth)
            .frame(maxWidth: .infinity)
        }
        .scrollsBelowTitle()
        .overlay {
            if conversation.isEmpty {
                VStack(spacing: Space.xs) {
                    Text("Nothing here yet").font(.prismTitle)
                    Text("Tell Prism what to work on, and it starts a track.").foregroundStyle(Theme.ink2)
                }
                .multilineTextAlignment(.center)
                .padding(Space.xl)
                .transition(Motion.fadeTransition)
            }
        }
        .overlay { AskedRail(entries: conversation, model: model) }
        .overlay(alignment: .bottomTrailing) {
            ToBottomButton(model: model).padding(.trailing, Space.xxl + Space.s).padding(.bottom, Space.m)
        }
    }

    private static func kind(of entry: ConversationEntry) -> Rhythm.Kind {
        switch entry.role {
        case "emil": .emil
        case "report": .other
        default: entry.outcome == "reasked" ? .other : .prism
        }
    }
}

struct EmilBubble: View {
    var text: String

    var body: some View {
        HStack {
            Spacer(minLength: Space.xxl * 3)
            FoldedText(text: text, foreground: Theme.onInk)
                .padding(.horizontal, Space.l)
                .padding(.vertical, Space.s)
                .background(Theme.ink, in: RoundedRectangle(cornerRadius: Theme.bubbleRadius, style: .continuous))
        }
    }
}

/// A message from the desk or an assistant turn in a transcript, with its tool calls folded to a count.
struct AgentMessage: View {
    var who: String
    var text: String
    var steps: Int?
    /// What the tool calls did ("Edited 2 files · 3 reads"), drawn in place of the bare count when the server names it.
    var work: String? = nil
    var at: Date?
    /// A follow-up within two minutes of Prism's last message drops its name line.
    var showsName = true
    /// D ids in `text` that are still open: drawn as magenta links that call `pick`.
    var openIDs: Set<String> = []
    var pick: (String) -> Void = { _ in }

    var body: some View {
        VStack(alignment: .leading, spacing: Space.xs) {
            if showsName {
                HStack(spacing: Space.s) {
                    Text(who).font(.body.weight(.medium))
                    if let at { Text(at.formatted(Theme.time)).font(.prismMeta).foregroundStyle(Theme.ink2) }
                }
            }
            MessageText(text: text) { Self.linked($0, open: openIDs) }
                .environment(\.openURL, OpenURLAction { url in
                    guard url.scheme == "prism-decision", let id = url.host() ?? url.host else { return .systemAction }
                    pick(id.uppercased())
                    return .handled
                })
            if let work, !work.isEmpty {
                Text(work)
                    .font(.prismMeta)
                    .foregroundStyle(Theme.ink2)
                    .help("\(steps ?? 0) tool call\(steps == 1 ? "" : "s"), folded")
            } else if let steps, steps > 0 {
                Text("\(steps) step\(steps == 1 ? "" : "s")")
                    .font(.prismMeta)
                    .foregroundStyle(Theme.ink2)
                    .help("Tool calls, folded")
            }
        }
        .conversationText()
        .frame(maxWidth: .infinity, alignment: .leading)
        // A selection stops at the edge of a paragraph, list or table, so the whole message copies from here (EMI-506).
        .copyOnHover(text, help: "Copy the whole message")
    }
}

extension AgentMessage {
    /// The message's Markdown with each open D id turned into a magenta link.
    static func linked(_ text: String, open: Set<String>) -> AttributedString {
        var out = Theme.markdown(text)
        for id in open {
            var from = out.startIndex
            while let r = out[from...].range(of: id) {
                let before = r.lowerBound > out.startIndex ? out.characters[out.characters.index(before: r.lowerBound)] : nil
                let after = r.upperBound < out.endIndex ? out.characters[r.upperBound] : nil
                let wordy: (Character?) -> Bool = { $0.map { $0.isLetter || $0.isNumber } ?? false }
                if !wordy(before), !wordy(after), let url = URL(string: "prism-decision://\(id)") {
                    out[r].link = url
                    out[r].foregroundColor = Theme.question
                    out[r].font = .prismID
                }
                from = r.upperBound
            }
        }
        return out
    }
}

/// An answered decision, one line: its id, what was asked, the answer; or one being discussed.
struct DecisionRecord: View {
    var question: Question

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: Space.s) {
            Text(question.id).font(.prismID)
            Text(Theme.markdown(question.question)).lineLimit(1)
            Text(question.chipSummary.replacingOccurrences(of: "answered: ", with: "")).fontWeight(.medium).lineLimit(1)
            if !question.isDiscussing { Image(systemName: "checkmark") }
        }
        .font(.prismMeta)
        .foregroundStyle(Theme.ink2)
        .conversationText()
    }
}

/// A desk reply prism server hid because it numbered questions in chat; the desk raised them again as decisions.
struct ReaskedMessage: View {
    var text: String
    var at: Date?

    var body: some View {
        DisclosureGroup {
            Text(Theme.markdown(text))
                .foregroundStyle(Theme.ink2)
                .textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)
        } label: {
            HStack(spacing: Space.s) {
                Text("Prism re-asked these as decisions").font(.body).foregroundStyle(Theme.ink2)
                if let at { Text(at.formatted(Theme.time)).font(.prismMeta).foregroundStyle(Theme.ink2) }
            }
        }
        .conversationText()
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// A decision the desk named by its D id: the question, its option keys, open or answered. Clicking an open
/// one brings it to the composer, where enter and 1–9 answer it.
struct DecisionChip: View {
    var question: Question
    var picked: Bool
    var pick: () -> Void

    var body: some View {
        Button(action: pick) {
            HStack(alignment: .firstTextBaseline, spacing: Space.s) {
                Text(question.id)
                    .font(.prismID)
                    .foregroundStyle(question.isOpen ? AnyShapeStyle(Theme.question) : AnyShapeStyle(Theme.ink2))
                VStack(alignment: .leading, spacing: Space.xxs) {
                    Text(Theme.questionMarkdown(Theme.questionText(question.question).headline)).font(.body.weight(.medium)).lineLimit(2)
                    Text(question.chipSummary).font(.prismMeta).foregroundStyle(Theme.ink2).lineLimit(1)
                }
                Spacer(minLength: Space.s)
                if question.isOpen {
                    Pill(text: picked ? "In the composer" : "Answer", color: Theme.question)
                } else if question.isDiscussing {
                    Pill(text: "Discussing", color: Theme.question)
                } else {
                    Image(systemName: "checkmark").foregroundStyle(Theme.ink2)
                }
            }
            .padding(.horizontal, Space.m)
            .padding(.vertical, Space.s)
            .overlay {
                if picked { RoundedRectangle(cornerRadius: Theme.cardRadius, style: .continuous).strokeBorder(.tint) }
            }
        }
        .buttonStyle(RowButtonStyle(fill: Theme.cardFill, radius: Theme.cardRadius, card: true))
        .disabled(!question.isOpen)
        .help(question.isOpen ? "Answer \(question.id) in the composer" : question.isDiscussing ? "You are discussing \(question.id) in Rex" : "\(question.id) is answered")
    }
}

/// A session's report to the desk, as text in the chat.
struct ReportCard: View {
    var entry: ConversationEntry
    var session: Session?
    var readyToLand: Bool
    @State private var expanded = false
    @Environment(\.accessibilityReduceMotion) private var reduce

    /// The session's name, else the track stored on the report with "closed track", else "Closed session".
    private var name: String {
        if let n = session?.displayName { return n }
        if let t = entry.track, !t.isEmpty { return "\(t) (closed track)" }
        return "Closed session"
    }

    private var isEmpty: Bool { entry.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }

    /// List markers become their own lines, so a clamp never cuts between a dash and its text.
    private var lines: [String] {
        entry.text.split(separator: "\n", omittingEmptySubsequences: true).map { raw in
            let line = raw.trimmingCharacters(in: .whitespaces)
            for marker in ["- ", "* ", "\u{2022} "] where line.hasPrefix(marker) { return "\u{2022} " + line.dropFirst(marker.count) }
            return line
        }
    }

    private var blocks: [MarkdownBlock] { MarkdownCache.blocks(entry.text) }

    private var isLong: Bool { lines.count > 3 || entry.text.count > 280 || !MarkdownBlocks.isPlain(blocks) }

    var body: some View {
        if isEmpty {
            HStack(spacing: Space.s) {
                Dot(color: Theme.ink3)
                Text(name).font(.body.weight(.medium))
                Text("stopped without a report").font(.body).foregroundStyle(Theme.ink2)
                Spacer(minLength: Space.s)
                if let at = entry.at { Text(at.formatted(Theme.time)).font(.prismMeta).foregroundStyle(Theme.ink2) }
            }
            .conversationText()
        } else {
            card
        }
    }

    private var card: some View {
        VStack(alignment: .leading, spacing: Space.s) {
            HStack(spacing: Space.s) {
                // The sidebar's marks: a dot for finished, the diamond for a session that is stuck on Emil.
                if ["blocked", "error"].contains(entry.outcome) { StatusDiamond(color: color) } else { Dot(color: color) }
                Text(name).font(.body.weight(.medium))
                Text(outcome).font(.body).foregroundStyle(Theme.ink2)
                Spacer(minLength: Space.s)
                if let at = entry.at { Text(at.formatted(Theme.time)).font(.prismMeta).foregroundStyle(Theme.ink2) }
            }
            if expanded, !MarkdownBlocks.isPlain(blocks) {
                MessageText(text: entry.text)
            } else {
                Text(Theme.markdown(lines.joined(separator: "\n")))
                    .lineLimit(expanded ? nil : 3)
                    .textSelection(.enabled)
                    .prose()
                    .fixedSize(horizontal: false, vertical: true)
            }
            if isLong {
                Button(expanded ? "Show less" : "Show more") { withAnimation(Motion.moves(Motion.quick, reduce: reduce)) { expanded.toggle() } }
                    .buttonStyle(.plain)
                    .font(.body)
                    .foregroundStyle(.tint)
            }
            if let changes = session?.changes {
                HStack(spacing: Space.s) {
                    DiffStat(changes: changes)
                    if let files = changes.files { Text("\(files) file\(files == 1 ? "" : "s")").font(.prismMeta).foregroundStyle(Theme.ink2) }
                    if let branch = changes.branch { Text(branch).font(.prismMono).foregroundStyle(Theme.ink2).lineLimit(1) }
                    Spacer(minLength: Space.s)
                    if readyToLand { Pill(text: "Ready to land", color: Theme.done) }
                }
            }
        }
        // Text on the paper like Prism's own, told apart by its dot and name: glass and cards are for what takes an answer (EMI-483).
        .conversationText()
    }

    private var color: Color {
        switch entry.outcome {
        case "done": Theme.done
        case "blocked", "error": Theme.alert
        default: .secondary
        }
    }

    private var outcome: String {
        switch entry.outcome {
        case "done": return "finished"
        case "error": return "failed"
        case "blocked":
            if let w = session?.waitingFor, !w.isEmpty { return "waiting on a \(w)" }
            return "blocked"
        case let other?: return other
        case nil: return ""
        }
    }
}

/// A background session's transcript, read-only, with Open in Rex (or Hand Back when it is Emil's).
struct TranscriptView: View {
    var store: DeskStore
    var model: WindowModel
    var session: Session
    @State private var transcript: Transcript?
    @State private var failure: String?

    /// The entries with words in them: a prompt that was only a picture or a tool result has no text, and drew as an
    /// empty black bubble. An assistant turn of tool calls alone still shows its step count.
    private var shownEntries: [TranscriptEntry] {
        (transcript?.entries ?? []).filter { e in
            !e.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || (e.role != "user" && (e.steps ?? 0) > 0)
                || (e.role == "compaction" && !(e.summary ?? "").isEmpty)
        }
    }

    private static func kind(of entry: TranscriptEntry) -> Rhythm.Kind {
        switch entry.role {
        case "user": entry.from == "desk" || entry.from == "system" ? .other : .emil
        case "report", "compaction": .other
        default: .prism
        }
    }

    var body: some View {
        VStack(spacing: Space.none) {
            let entries = shownEntries
            ArrivalScroll(ids: entries.indices.map(String.init), scrollRequest: nil, windowVisible: model.windowVisible) {
                LazyVStack(alignment: .leading, spacing: Space.none) {
                    if let failure {
                        Text(failure).foregroundStyle(Theme.ink2).conversationText()
                    } else if transcript != nil, entries.isEmpty {
                        Text("No transcript yet.").foregroundStyle(Theme.ink2).conversationText()
                    }
                    let kinds = entries.map { Self.kind(of: $0) }
                    ForEach(Array(entries.enumerated()), id: \.offset) { i, entry in
                        let prev = i > 0 ? (kind: kinds[i - 1], at: entries[i - 1].at) : nil
                        Group {
                            switch entry.role {
                            case "user" where entry.from == "desk" || entry.from == "system":
                                SentPrompt(from: entry.from ?? "", text: entry.text)
                            case "user": EmilBubble(text: entry.text)
                            case "compaction": CompactionDivider(summary: entry.summary ?? "", at: entry.at)
                            case "report": ReportCard(entry: ConversationEntry(id: "", at: entry.at, role: "report", text: entry.text, session: session.id, outcome: session.state.rawValue), session: session, readyToLand: false)
                            default: AgentMessage(who: session.displayName, text: entry.text, steps: entry.steps, work: entry.work, at: entry.at, showsName: !Rhythm.joins(kinds[i], at: entry.at, after: prev))
                            }
                        }
                        .padding(.top, Rhythm.gap(kinds[i], at: entry.at, after: prev))
                        .arrives(String(i))
                    }
                    if let activity = session.activity, !activity.isEmpty, session.state == .working || session.state == .blocked {
                        Label(activity, systemImage: session.state == .working ? "ellipsis" : "hand.raised")
                            .font(.body)
                            .foregroundStyle(Theme.ink2)
                            .conversationText()
                            .padding(.top, Space.m)
                    }
                }
                .padding(.horizontal, Space.m)
                .padding(.vertical, Space.xl)
                .frame(maxWidth: Theme.chatMaxWidth)
                .frame(maxWidth: .infinity)
            }
            .scrollsBelowTitle()
            OwnerBar(store: store, model: model, session: session)
        }
        .task(id: "\(session.id) \(session.updatedAt?.timeIntervalSince1970 ?? 0)") {
            do {
                transcript = try await store.transcript(session.id)
                failure = nil
            } catch {
                failure = "Couldn't load the transcript. \(error.localizedDescription)"
            }
        }
    }
}

/// Under a transcript: whose session it is, and the one action that changes that.
struct OwnerBar: View {
    var store: DeskStore
    var model: WindowModel
    var session: Session
    @FocusState private var focus: ComposerField?

    /// The bar is the piece of glass the message field is in the desk's chat, at the same place and radius, and a
    /// decision the session asks is a second piece above it (EMI-483).
    var body: some View {
        let shape = RoundedRectangle(cornerRadius: Theme.composerRadius, style: .continuous)
        GlassEffectContainer(spacing: Space.xs) {
            VStack(spacing: Space.s) {
                if let q = model.activeQuestion(in: store), q.session == session.id {
                    QuestionComposer(store: store, model: model, question: q, position: nil, focus: $focus)
                        .glassEffect(.regular, in: shape)
                        .onChange(of: model.focus) { _, request in
                            if let request, request.field != .desk { focus = request.field }
                        }
                }
                HStack(spacing: Space.m) {
                    Image(systemName: session.isEmils ? "person" : "apple.terminal").foregroundStyle(Theme.ink2)
                    Text(session.isEmils ? "Yours. Prism leaves it alone." : "Prism's session. Read-only here.")
                        .foregroundStyle(Theme.ink2)
                    Spacer()
                    if session.isEmils {
                        Button { Task { await store.handBack(session.id) } } label: {
                            HStack(spacing: Space.s) { Text("Hand Back"); KeyHint(text: "g") }
                        }
                        .buttonStyle(.bordered)
                    } else {
                        Button { Task { await store.openInRex(session.id) } } label: {
                            HStack(spacing: Space.xs) { Text("Open in Rex"); Text("t").font(.body.monospaced()).opacity(0.6) }
                                .font(.body.weight(.medium))
                        }
                        .buttonStyle(InkButtonStyle())
                    }
                }
                .font(.body)
                .padding(.horizontal, Space.l)
                .padding(.vertical, Space.m)
                .glassEffect(.regular, in: shape)
            }
        }
        .padding(.horizontal, Space.m)
        .padding(.bottom, Space.l)
        .frame(maxWidth: Theme.chatMaxWidth)
        .frame(maxWidth: .infinity)
    }
}

/// A report in the chat with its session, looked up in its own body: only the report cards re-run when sessions change.
private struct ChatReport: View {
    var store: DeskStore
    var entry: ConversationEntry

    var body: some View {
        let session = store.work.session(entry.session)
        ReportCard(entry: entry, session: session, readyToLand: session.map { store.readyToLand.contains($0) } ?? false)
    }
}
