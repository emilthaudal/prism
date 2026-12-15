import Foundation
import Observation

public enum Connection: Equatable, Sendable {
    case connecting
    case live
    case offline(String)
    /// prism server could not be started; waits for a retry.
    case startFailed(String)
}

/// A track waiting to enter a full focus, and the tracks in it (older first) one of which must leave.
public struct FocusSwap: Equatable, Sendable {
    public var trackID: String
    public var trackName: String
    public var focus: [Track]
}

/// A close waiting for Emil's one confirmation, with what the close drops.
public struct CloseRequest: Equatable, Sendable {
    public var trackID: String
    public var trackName: String
    /// What the card still holds: "2 open asks", "waits on pr 985 approved".
    public var drops: [String]

    public var message: String {
        drops.isEmpty ? "It has no open asks or checks."
            : "This drops " + drops.joined(separator: " and ") + ". Reopen it from the handled log if you change your mind."
    }
}

/// Something to tell Emil for a moment: an error, or the command to run when Rex isn't there to take a session over.
public struct Notice: Equatable, Sendable {
    public var text: String
    public var command: String?
    public var isError: Bool
    /// An SF Symbol for a quiet notice that is neither an error nor a command to run.
    public var symbol: String?
    /// The question a quiet notice is about: it goes once that question is answered or closed.
    public var questionID: String?

    public init(text: String, command: String? = nil, isError: Bool = false, symbol: String? = nil, questionID: String? = nil) {
        self.text = text
        self.command = command
        self.isError = isError
        self.symbol = symbol
        self.questionID = questionID
    }

    /// A confirmation that needs nothing from Emil, so it leaves on its own; an error or a command waits for him.
    public var isQuiet: Bool { !isError && command == nil }
}

/// The app's state: the snapshot kept current from the event stream, the answers counting down, and the actions.
@MainActor
@Observable
public final class DeskStore {
    public private(set) var snapshot = Snapshot.empty {
        didSet {
            let w = Self.work(of: snapshot)
            if w != work { work = w }
            if snapshot.conversation != conversation { conversation = snapshot.conversation }
            if let id = notice?.questionID, snapshot.question(id)?.isOpen != true { notice = nil }
        }
    }
    /// The snapshot without the conversation, the sequence number and the desk's status: what the board draws from.
    /// It changes only when one of those parts does, so a report arriving in the chat doesn't redraw the board (EMI-504).
    public private(set) var work = Snapshot.empty {
        didSet {
            boardCache = nil
            let open = Sidebar(work).lanes
            if open != lanes { lanes = open }
            let names = work.tracks.map(\.name)
            if names != trackNames { trackNames = names }
            if work.tracks != tracks { tracks = work.tracks }
            if work.questions != questions { questions = work.questions }
            let b = board
            if b.needsYou != needsYou { needsYou = b.needsYou }
            if b.readyToLand != readyToLand { readyToLand = b.readyToLand }
            if b.summary != boardSummary { boardSummary = b.summary }
            let asking = Set(work.sessions.filter(\.waitsOnPermission).map(\.id))
            if asking != permissionSessions { permissionSessions = asking }
            if !work.sessions.isEmpty, dismissedLanded.pruned(to: work.sessions.map(\.id)) != dismissedLanded { dismissedLanded = dismissedLanded.pruned(to: work.sessions.map(\.id)) }
        }
    }
    /// Each open track's lane colour, by board order: what sidebar, board and conversation draw.
    public private(set) var lanes = Lanes()
    /// The tracks' names, set only when one changes: the window sizes its sidebar from them without reading the snapshot.
    public private(set) var trackNames: [String] = []
    // Parts of the snapshot, each set only when it changes. A session's activity line changes several times a second
    // while agents work; a view that reads only these (the conversation, the composer) stays still while it does.
    public private(set) var conversation: [ConversationEntry] = []
    public private(set) var tracks: [Track] = []
    public private(set) var questions: [Question] = []
    /// The board's Needs you, in its order.
    public private(set) var needsYou: [Question] = []
    public private(set) var readyToLand: [Session] = []
    /// The board in a line, for the window's subtitle.
    public private(set) var boardSummary = ""
    /// The sessions waiting on a permission prompt.
    public private(set) var permissionSessions: Set<String> = []
    public func track(_ id: String?) -> Track? { id.flatMap { id in tracks.first { $0.id == id } } }
    public func question(_ id: String) -> Question? { questions.first { $0.id == id } }
    /// The landed sessions Emil cleared from the board.
    public private(set) var dismissedLanded = LandedDismissals() {
        didSet {
            guard dismissedLanded != oldValue else { return }
            boardCache = nil
            dismissalStore?.write(dismissedLanded)
        }
    }
    @ObservationIgnored public var dismissalStore: LandedDismissalStore?

    static func work(of s: Snapshot) -> Snapshot {
        Snapshot(desk: DeskInfo(session: s.desk.session), tracks: s.tracks, sessions: s.sessions, questions: s.questions, handled: s.handled)
    }
    public private(set) var loaded = false
    public private(set) var connection = Connection.connecting
    public private(set) var answers = AnswerQueue()
    /// Answers chosen but not sent: an asker with several open questions gets them as one message once each is answered.
    public private(set) var staged: [String: AnswerChoice] = [:]
    /// Questions "Show me the options" was pressed for: the button shows it is pending and ignores another click.
    public private(set) var optionsRequested: Set<String> = []
    public var notice: Notice? {
        didSet { if notice != oldValue { expireNotice() } }
    }
    /// How long a quiet notice stays; nil keeps it until dismissed (fixture captures of a notice).
    @ObservationIgnored public var noticeLifetime: Duration? = .seconds(5)
    @ObservationIgnored private(set) var noticeExpiry: Task<Void, Never>?
    /// Set when a track cannot go to focus because focus is full: Emil picks which focus track leaves.
    public var focusSwap: FocusSwap?
    public var closeRequest: CloseRequest?

    /// A question that arrived after the first load and is still open.
    @ObservationIgnored public var onNewQuestion: ((Question) -> Void)?
    /// A question that is no longer open, so its notification can go.
    @ObservationIgnored public var onQuestionClosed: ((String) -> Void)?
    /// Held decisions that a digest time released, merges first, then scope, then the rest (EMI-550).
    @ObservationIgnored public var onDigest: (([Question]) -> Void)?

    /// Runs before every connection: starts prism server when it isn't running.
    @ObservationIgnored public var prepare: (@Sendable () async throws -> Void)?
    /// Set by the app: starts the sync again after a failed start.
    @ObservationIgnored public var onRetry: (() -> Void)?

    @ObservationIgnored public let client: any DeskClient
    @ObservationIgnored public let clock: @Sendable () -> Date
    @ObservationIgnored private let sleep: @Sendable (Duration) async throws -> Void
    @ObservationIgnored private var known: Set<String> = []
    @ObservationIgnored private var heldIDs: Set<String> = []
    @ObservationIgnored private var released: [Question] = []
    @ObservationIgnored private var digestFlush: Task<Void, Never>?
    @ObservationIgnored private var boardCache: Board?

    /// The snapshot's board, worked out once per change of the snapshot. Each question card asked for its dialog and
    /// staged answers, and each ask built a Board of its own: 30 open questions sorted some 30 times per redraw.
    public var board: Board {
        let s = work
        let dismissed = dismissedLanded
        if let cached = boardCache { return cached }
        let fresh = Board(s, dismissed: dismissed.ids)
        boardCache = fresh
        return fresh
    }

    static let retryDelays: [Duration] = [.seconds(1), .seconds(2), .seconds(4), .seconds(8), .seconds(15)]

    public init(client: any DeskClient, clock: @escaping @Sendable () -> Date = { Date() }, sleep: @escaping @Sendable (Duration) async throws -> Void = { try await Task.sleep(for: $0) }) {
        self.client = client
        self.clock = clock
        self.sleep = sleep
    }

    public var now: Date { clock() }

    /// Keeps the dismissals in \`store\` from now on, starting with what it holds.
    public func keepDismissals(in store: LandedDismissalStore) {
        dismissalStore = store
        dismissedLanded = store.read()
    }

    /// Clears landed sessions from the board's Landed fold; they stay in the snapshot.
    public func dismissLanded(_ ids: some Sequence<String>) {
        var next = dismissedLanded
        next.dismiss(ids)
        dismissedLanded = next
    }

    private func expireNotice() {
        noticeExpiry?.cancel()
        noticeExpiry = nil
        guard let shown = notice, shown.isQuiet, let lifetime = noticeLifetime else { return }
        noticeExpiry = Task { [weak self, sleep] in
            do { try await sleep(lifetime) } catch { return }
            guard let self, !Task.isCancelled, self.notice == shown else { return }
            self.notice = nil
        }
    }

    public func retry() { onRetry?() }

    // MARK: Sync

    public enum SyncEnd: Equatable, Sendable {
        /// A change was missed; fetch the snapshot again at once.
        case gap
        /// The stream closed; reconnect.
        case closed
    }

    /// Follows the server until cancelled: snapshot, then changes; a gap refetches at once, a lost connection after a
    /// growing pause. Before each connection `prepare` starts serve again if it is gone (killed, or exited for any
    /// reason), so a lost serve recovers on its own instead of leaving the app offline.
    public func run() async {
        if prepare != nil { connection = .connecting }
        var failures = 0
        while !Task.isCancelled {
            do {
                if let prepare {
                    do { try await prepare() } catch is CancellationError { throw CancellationError() } catch where !loaded {
                        // At launch a failed start waits for Retry; once loaded, it is retried like a lost connection.
                        connection = .startFailed(error.localizedDescription)
                        return
                    }
                }
                let end = try await syncOnce()
                failures = 0
                if end == .gap { continue }
            } catch is CancellationError {
                return
            } catch {
                connection = .offline(error.localizedDescription)
                failures += 1
            }
            if Task.isCancelled { return }
            let delay = Self.retryDelays[min(max(failures - 1, 0), Self.retryDelays.count - 1)]
            do { try await sleep(delay) } catch { return }
        }
    }

    /// One connection: fetch the snapshot, then apply changes until a gap or the end of the stream.
    public func syncOnce() async throws -> SyncEnd {
        adopt(try await client.snapshot())
        connection = .live
        for try await event in client.events(since: snapshot.seq) {
            if apply(event) == .gap { return .gap }
        }
        return .closed
    }

    func adopt(_ new: Snapshot) {
        let wasLoaded = loaded
        let open = Set(snapshot.openQuestions.map(\.id))
        snapshot = new
        loaded = true
        for q in new.openQuestions where wasLoaded && !known.contains(q.id) {
            onNewQuestion?(q)
        }
        let stillOpen = Set(new.openQuestions.map(\.id))
        for id in open.subtracting(stillOpen) { onQuestionClosed?(id) }
        known = Set(new.questions.map(\.id))
        for q in new.openQuestions { noteHeld(q) }
        answers.drop { !stillOpen.contains($0) }
        staged = staged.filter { stillOpen.contains($0.key) }
    }

    /// A decision that was held and no longer is joins the digest; upserts that arrive together leave as one.
    private func noteHeld(_ q: Question) {
        if q.held == true { heldIDs.insert(q.id); return }
        guard heldIDs.remove(q.id) != nil else { return }
        released.append(q)
        digestFlush?.cancel()
        digestFlush = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(500))
            guard !Task.isCancelled, let self else { return }
            let batch = Question.digestOrder(self.released)
            self.released = []
            self.onDigest?(batch)
        }
    }

    @discardableResult
    func apply(_ event: StreamEvent) -> ApplyOutcome {
        let outcome = snapshot.apply(event)
        guard outcome == .applied else { return outcome }
        switch event.change {
        case .question(let q):
            if q.isOpen, !known.contains(q.id) { onNewQuestion?(q) }
            known.insert(q.id)
            if q.isOpen { noteHeld(q) }
            if !q.isOpen {
                answers.drop { $0 == q.id }
                staged[q.id] = nil
                onQuestionClosed?(q.id)
            }
        case .remove("question", let id):
            answers.drop { $0 == id }
            staged[id] = nil
            onQuestionClosed?(id)
        default: break
        }
        return outcome
    }

    // MARK: Answering

    /// A permission prompt is answered on its own and never batched.
    private func isPermission(_ q: Question) -> Bool {
        // Not `work`: every card and the composer ask this, and an activity line must not redraw them.
        q.session.map(permissionSessions.contains) == true
    }

    /// The open questions of `q`'s dialog that an answer can still be staged for: not counting down, not permission
    /// prompts. A question with no track and no session is the desk's own, and each is answered alone.
    public func batchGroup(of q: Question) -> [Question] {
        dialog(of: q).filter { answers.pending(for: $0.id) == nil && answers.batch(containing: $0.id) == nil }
    }

    /// The open questions shown with `q`, `q` among them, in merge, install, close order: a track's decisions are one
    /// dialog. A permission prompt and the desk's own questions are shown alone.
    public func dialog(of q: Question) -> [Question] {
        guard !isPermission(q), q.track != nil || q.session != nil else { return [q] }
        return needsYou.filter { $0.dialog == q.dialog && !isPermission($0) }
    }

    /// The question of `q`'s dialog that the keys answer: `q` while it is undecided, else the first undecided one.
    public func nextUndecided(from q: Question) -> Question {
        let undecided = { (x: Question) in self.staged[x.id] == nil && self.answers.pending(for: x.id) == nil && self.answers.batch(containing: x.id) == nil }
        if undecided(q) { return q }
        return dialog(of: q).first(where: undecided) ?? q
    }

    /// Every question but a permission prompt can be asked about.
    public func canAsk(_ q: Question) -> Bool { q.isOpen && !isPermission(q) }

    /// Whether answering `q` stages the answer instead of sending it.
    public func stagesAnswer(to q: Question) -> Bool { batchGroup(of: q).count > 1 }

    public func stagedChoice(for questionID: String) -> AnswerChoice? { staged[questionID] }

    /// The staged answers of `dialog`, in the board's order.
    public func stagedItems(for dialog: String) -> [BatchItem] {
        needsYou.compactMap { q in q.dialog == dialog ? staged[q.id].map { c in BatchItem(question: q.id, choice: c, againstRecommendation: q.recommendedChoice.map { $0 != c } ?? false) } : nil }
    }

    public func stagedCount(for dialog: String) -> Int { stagedItems(for: dialog).count }

    /// The dialog ⌘↩ sends for: `preferring`'s, else the first with a staged answer.
    public func stagedDialog(preferring questionID: String?) -> String? {
        if let id = questionID, let q = question(id), stagedCount(for: q.dialog) > 0 { return q.dialog }
        return needsYou.first { staged[$0.id] != nil }?.dialog
    }

    /// Starts the 5-second countdown; `tick` sends it when it runs out. A dialog with other open questions has the answer
    /// staged instead; the countdown for all of its staged answers starts when its last open question is staged.
    public func answer(_ questionID: String, choice: AnswerChoice) {
        guard let q = snapshot.question(questionID), q.isOpen else { return }
        if case .option(let n) = choice, !q.options.indices.contains(n) { return }
        if case .text(let t) = choice, t.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { return }
        let group = batchGroup(of: q)
        guard group.count > 1 else {
            staged[questionID] = nil
            sendWhenDue(answers.start(q, choice: choice, now: clock()).deadline)
            return
        }
        staged[questionID] = choice
        if group.allSatisfy({ staged[$0.id] != nil }) { sendStaged(dialog: q.dialog) }
    }

    /// Takes a staged answer back to undecided.
    public func unstage(_ questionID: String) { staged[questionID] = nil }

    /// Starts the countdown for everything staged for `dialog`, though some of its questions are still open.
    public func sendStaged(dialog: String) {
        let items = stagedItems(for: dialog)
        guard !items.isEmpty else { return }
        for item in items { staged[item.question] = nil }
        sendWhenDue(answers.startBatch(dialog: dialog, items: items, now: clock()).deadline)
    }

    /// The periodic tick sends up to its interval late; this one lands on the deadline, so the card leaves when the countdown says 0.
    private func sendWhenDue(_ deadline: Date) {
        Task { [weak self] in
            while let store = self, store.clock() < deadline {
                try? await Task.sleep(for: .seconds(max(0.001, deadline.timeIntervalSince(store.clock()))))
            }
            await self?.tick()
        }
    }

    public func answerRecommended(_ questionID: String) {
        guard let choice = snapshot.question(questionID)?.recommendedChoice else { return }
        answer(questionID, choice: choice)
    }

    /// Takes back the newest answer (or the one to `questionID`) before it is sent.
    @discardableResult
    public func undo(_ questionID: String? = nil) -> Bool {
        if questionID == nil ? answers.newestIsBatch : answers.batch(containing: questionID!) != nil {
            guard let batch = answers.undoBatch(containing: questionID) else { return false }
            for item in batch.items where snapshot.question(item.question)?.isOpen == true { staged[item.question] = item.choice }
            return true
        }
        return answers.undo(questionID) != nil
    }

    /// Sends the answers whose undo window has passed. Reads before it writes: `takeDue` mutates `answers`, and any write
    /// to it, even one that removes nothing, redraws every view that reads it, five times a second.
    public func tick() async {
        let now = clock()
        guard answers.items.contains(where: { $0.deadline <= now }) || answers.batches.contains(where: { $0.deadline <= now }) else { return }
        for due in answers.takeDue(now: clock()) {
            await sendAnswer(due.question, due.choice)
        }
        for due in answers.takeDueBatches(now: clock()) {
            await sendBatch(due)
        }
    }

    /// Sends a dialog's answers as one message to each asker in it: the track's agent gets the answers to its asks
    /// together, the desk those to the decisions it raised about the track.
    private func sendBatch(_ batch: PendingBatch) async {
        let track = batch.items.first.flatMap { snapshot.question($0.question)?.track }.flatMap { snapshot.track($0)?.name }
        var askers: [String] = []
        var byAsker: [String: [BatchItem]] = [:]
        for item in batch.items {
            let asker = snapshot.question(item.question)?.asker ?? item.question
            if byAsker[asker] == nil { askers.append(asker) }
            byAsker[asker, default: []].append(item)
        }
        var queued = false
        for asker in askers {
            guard let items = byAsker[asker] else { continue }
            let held = items.compactMap { hold($0.question, $0.choice) }
            let action: DeskAction = items.count == 1 ? .answer(question: items[0].question, items[0].choice) : .answers(items)
            if let reply = await send(action) {
                if reply.delivery == "queued" { queued = true }
            } else {
                restore(held)
            }
        }
        if queued { notice = Notice(text: "Queued for \(track ?? batch.dialog): sent when its agent stops", symbol: "clock") }
    }

    /// Asks the agent about its question; the question stays open.
    public func ask(_ questionID: String, _ text: String) async {
        let text = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return }
        await sendAsk(questionID, .ask(question: questionID, text: text))
    }

    /// Asks the agent to render each option to an image and ask again.
    /// A repeat call while the first is out, or after it went through, does nothing.
    public func showOptions(_ questionID: String) async {
        guard !optionsRequested.contains(questionID) else { return }
        optionsRequested.insert(questionID)
        if !(await sendAsk(questionID, .showOptions(question: questionID))) { optionsRequested.remove(questionID) }
    }

    @discardableResult
    private func sendAsk(_ questionID: String, _ action: DeskAction) async -> Bool {
        let q = snapshot.question(questionID)
        let track = q?.track.flatMap { snapshot.track($0)?.name } ?? questionID
        guard let reply = await send(action) else { return false }
        notice = reply.delivery == "queued"
            ? Notice(text: "Queued for \(track): sent when its agent stops", symbol: "clock")
            : Notice(text: "Asked \(track) about \(questionID)", symbol: "questionmark.bubble", questionID: questionID)
        return true
    }

    /// Sends at once, with no countdown: for a notification, which is its own confirmation.
    public func answerNow(_ questionID: String, choice: AnswerChoice) async {
        answers.undo(questionID)
        await sendAnswer(questionID, choice)
    }

    /// Sends an answer; one recorded while the agent was busy says so quietly, as it is no failure.
    private func sendAnswer(_ questionID: String, _ choice: AnswerChoice) async {
        let track = snapshot.question(questionID)?.track.flatMap { snapshot.track($0)?.name }
        let held = hold(questionID, choice)
        guard let reply = await send(.answer(question: questionID, choice)) else {
            restore(held.map { [$0] } ?? [])
            return
        }
        guard reply.delivery == "queued" else { return }
        notice = Notice(text: "Queued for \(track ?? questionID): sent when its agent stops", symbol: "clock")
    }

    /// Marks a question answered in the snapshot as its answer goes out, so its card leaves at once instead of coming
    /// back until the server's own update arrives (EMI-425). Returns the question as it was, for `restore`.
    private func hold(_ id: String, _ choice: AnswerChoice) -> Question? {
        guard let i = snapshot.questions.firstIndex(where: { $0.id == id && $0.isOpen }) else { return nil }
        let before = snapshot.questions[i]
        switch choice {
        case .option(let n): snapshot.questions[i].answer = AnswerRecord(option: n, by: "emil", at: clock())
        case .text(let t): snapshot.questions[i].answer = AnswerRecord(text: t, by: "emil", at: clock())
        }
        return before
    }

    /// Puts questions back as open when their answer did not go out.
    private func restore(_ held: [Question]) {
        for q in held {
            guard let i = snapshot.questions.firstIndex(where: { $0.id == q.id }), !snapshot.questions[i].isOpen else { continue }
            snapshot.questions[i] = q
        }
    }

    // MARK: Other actions

    /// Whether the message went out; on a failure `notice` says why.
    @discardableResult
    public func sendMessage(_ text: String) async -> Bool {
        let text = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return false }
        return await send(.message(text)) != nil
    }

    /// Opens the question's track in Rex on the question, so Emil can object to it.
    public func discuss(_ questionID: String) async {
        answers.undo(questionID)
        staged[questionID] = nil
        await opened(send(.discuss(question: questionID)))
    }

    /// Ends the discussion of a question: its track's session goes back to the desk.
    public func handBack(discussed q: Question) async {
        guard let session = work.sessions.first(where: { $0.track == q.track && $0.isEmils }) else { return }
        await handBack(session.id)
    }

    public func openInRex(_ sessionID: String) async {
        await opened(send(.rex(session: sessionID)))
    }

    private func opened(_ reply: ActionReply?) {
        guard let reply else { return }
        if let command = reply.command {
            notice = Notice(text: "Rex isn't running. Open it in a terminal:", command: command)
        }
    }

    public func stopLoop(_ trackID: String) async { await send(.stopLoop(track: trackID)) }
    public func handBack(_ sessionID: String) async { await send(.handback(session: sessionID)) }
    public func stop(_ sessionID: String) async { await send(.stop(session: sessionID)) }
    /// Sets a track's mode. A third focus track is refused by the server, and `focusSwap` then holds
    /// the question of which focus track moves to factory; `confirmFocusSwap` answers it.
    public func setMode(_ trackID: String, _ mode: String, swap: String? = nil) async {
        do {
            _ = try await client.perform(.mode(track: trackID, mode: mode, swap: swap))
        } catch ClientError.focusFull(_, let names) {
            let focus = names.compactMap { n in snapshot.tracks.first { $0.name == n } }
            focusSwap = FocusSwap(trackID: trackID, trackName: snapshot.track(trackID)?.name ?? trackID, focus: focus)
        } catch {
            notice = Notice(text: error.localizedDescription, isError: true)
        }
    }

    /// Moves `leaving` (a focus track's name) to factory and the waiting track to focus.
    /// Takes the swap the dialog showed: the dialog's dismissal clears `focusSwap` before its
    /// button's action runs.
    public func confirmFocusSwap(_ swap: FocusSwap, leaving name: String) async {
        focusSwap = nil
        await setMode(swap.trackID, "focus", swap: name)
    }

    public func cancelFocusSwap() { focusSwap = nil }

    /// Starts closing a track: `closeRequest` holds what the close drops until Emil confirms once.
    public func requestClose(_ trackID: String) {
        guard let t = snapshot.track(trackID) else { return }
        var drops: [String] = []
        let asks = snapshot.openQuestions.filter { $0.track == trackID && $0.from != "check" }.count
        if asks > 0 { drops.append(asks == 1 ? "1 open ask" : "\(asks) open asks") }
        if let c = t.check { drops.append("a check that waits on \(c.text)") }
        closeRequest = CloseRequest(trackID: trackID, trackName: t.name, drops: drops)
    }

    /// Takes the request the dialog showed: the dialog's dismissal clears `closeRequest` before
    /// its button's action runs, so reading it here closed nothing.
    public func confirmClose(_ r: CloseRequest) async {
        closeRequest = nil
        guard let reply = await send(.closeTrack(track: r.trackID)) else { return }
        notice = Notice(text: reply.status ?? "Closed \(r.trackName)", symbol: "checkmark.circle")
    }

    public func cancelClose() { closeRequest = nil }
    /// Opens the track in Rex; a track the desk runs in the background is attached to there.
    public func open(_ trackID: String) async {
        guard let reply = await send(.open(track: trackID)) else { return }
        if let command = reply.command {
            notice = Notice(text: "Rex isn't running. Open it in a terminal:", command: command)
        }
    }
    public func close(_ questionID: String, note: String = "") async { await send(.close(question: questionID, note: note)) }

    /// Takes back a handled entry: reopens a track the desk closed. The server's status says what it did.
    public func undoHandled(_ id: String) async {
        guard let reply = await send(.undoHandled(id: id)), let status = reply.status else { return }
        notice = Notice(text: status, symbol: "arrow.uturn.backward")
    }

    /// Restarts the desk with a fresh session; what is queued for it waits for the new one.
    public func restartDesk() async {
        guard let reply = await send(.restartDesk) else { return }
        notice = Notice(text: reply.status ?? "the desk is restarting", symbol: "arrow.clockwise")
    }

    /// Marks a finished session seen when Emil opens or dismisses it. Its report leaves the board at once rather than
    /// after the server's round trip; the server's upsert confirms it, and a failed send puts it back.
    public func opened(_ sessionID: String) async {
        guard let i = snapshot.sessions.firstIndex(where: { $0.id == sessionID }), snapshot.sessions[i].isUnseenDone else { return }
        snapshot.sessions[i].seenAt = now
        if await send(.seen(session: sessionID)) == nil, let j = snapshot.sessions.firstIndex(where: { $0.id == sessionID }) {
            snapshot.sessions[j].seenAt = nil
        }
    }

    public func transcript(_ sessionID: String) async throws -> Transcript {
        try await client.transcript(session: sessionID)
    }

    @discardableResult
    private func send(_ action: DeskAction) async -> ActionReply? {
        do {
            return try await client.perform(action)
        } catch {
            notice = Notice(text: error.localizedDescription, isError: true)
            return nil
        }
    }
}
