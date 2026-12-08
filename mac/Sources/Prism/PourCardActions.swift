import DeskCore
import SwiftUI

/// The pour on a board card: each option is a glass capsule, and the one you pick becomes the countdown pill while the
/// others run into it. The card keeps the height of its options while the pill shows, and the card the composer has
/// loaded keeps its options too, so nothing under a card moves when it is picked or answered. Answering here or in the
/// composer is the same answer: the countdown shows in both and there is no second one to give.
struct PourCardActions: View {
    var store: DeskStore
    var question: Question
    @Namespace private var ns
    @Environment(\.accessibilityReduceMotion) private var reduce

    static func fits(_ q: Question, in store: DeskStore) -> Bool {
        !q.options.isEmpty && store.stagedChoice(for: q.id) == nil && store.answers.batch(containing: q.id) == nil && !store.stagesAnswer(to: q)
    }

    /// A capsule's text keeps at least its corner radius, half the capsule's height, from the glass edge.
    static let capsuleInset = Space.l

    /// The capsules' names for a demo script's hover and press.
    static func optionTarget(_ question: String, _ index: Int) -> String { "card-option:\(question):\(index)" }
    static func undoTarget(_ question: String) -> String { "card-undo:\(question)" }

    var body: some View {
        let pending = store.answers.pending(for: question.id)
        let picked: Int? = { if let pending, case .option(let n) = pending.choice { return n } else { return nil } }()
        ZStack(alignment: .topLeading) {
            // The options' own layout, unseen, holds the height.
            BoardOptionsLayout {
                ForEach(Array(question.options.enumerated()), id: \.offset) { i, option in
                    BoardOptionButton(option: option, recommended: i == question.recommendedIndex) {}.label
                }
            }
            .hidden()
            .accessibilityHidden(true)
            GlassEffectContainer(spacing: Space.s) {
                if let pending {
                    HStack(spacing: Space.s) {
                        CountdownLine(deadline: pending.deadline, now: store.now) { "Sending in \($0) s" }
                            .font(.body)
                            .padding(.horizontal, Self.capsuleInset)
                            .frame(height: Theme.capsuleHeight)
                            .glassEffect(.regular, in: Capsule())
                            .glassEffectID("option\(picked ?? 0)", in: ns)
                        Spacer(minLength: Space.s)
                        Button { store.undo(question.id) } label: {
                            HStack(spacing: Space.s) { Text("Undo"); KeyHint(text: "z") }
                                .font(.body)
                                .padding(.horizontal, Self.capsuleInset)
                                .frame(height: Theme.capsuleHeight)
                                .contentShape(Capsule())
                        }
                        .buttonStyle(.plain)
                        .modifier(ScriptedTint(id: Self.undoTarget(question.id), shape: Capsule()))
                        .glassEffect(.regular.interactive(), in: Capsule())
                        .glassEffectID("undo", in: ns)
                    }
                } else {
                    BoardOptionsLayout {
                        ForEach(Array(question.options.enumerated()), id: \.offset) { i, option in
                            BoardOptionButton(option: option, recommended: i == question.recommendedIndex) { store.answer(question.id, choice: .option(i)) }
                                .modifier(ScriptedTint(id: Self.optionTarget(question.id, i), shape: BoardOptionStyle.current.shape))
                                .glassEffectID("option\(i)", in: ns)
                        }
                    }
                }
            }
        }
        .animation(Motion.moves(Motion.pour, reduce: reduce), value: pending?.deadline)
    }
}
