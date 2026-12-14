import DeskCore
import SwiftUI

/// The board's Loops section: one card per overnight loop that runs or waits out a pause.
struct LoopsSection: View {
    var store: DeskStore
    var model: WindowModel
    var loops: [LoopBrief]
    var now: Date

    var body: some View {
        if !loops.isEmpty {
            HStack(spacing: Space.s) {
                SectionHeading("Loops", count: loops.count)
                Spacer(minLength: Space.s)
                OvernightButton(model: model).padding(.top, Space.m).padding(.trailing, Space.m)
            }
            BoardGroup {
                ForEach(loops) { brief in
                    LoopCard(store: store, brief: brief) { model.selection = .session(brief.session.id) }.equatable()
                        .arrives(brief.id)
                }
            }
        }
    }
}

/// One loop: its goal, its progress and a way to stop it.
struct LoopCard: View {
    @Environment(\.lanes) private var lanes
    var store: DeskStore
    var brief: LoopBrief
    var open: () -> Void
    @State private var stopping = false

    var body: some View {
        Button(action: open) { card }
            .buttonStyle(RowButtonStyle(fill: Theme.cardFill, radius: Theme.cardRadius, informs: true))
    }

    private var card: some View {
        VStack(alignment: .leading, spacing: Space.s) {
            HStack(spacing: Space.s) {
                LaneChip(color: Theme.lane(lanes[brief.session.track ?? brief.session.id]))
                Text(brief.name).font(.prismName).lineLimit(1).truncationMode(.tail).layoutPriority(1)
                Spacer(minLength: Space.xs)
                Text(brief.loop.iteration).font(.prismMeta).foregroundStyle(Theme.ink2).fixedSize()
            }
            // What the loop does now is on its sidebar row.
            if brief.goal != nil {
                Grid(alignment: .topLeading, horizontalSpacing: Space.s, verticalSpacing: Space.xxs) {
                    line("Goal", brief.goal)
                }
            }
            ProgressView(value: brief.loop.fraction).controlSize(.small)
            HStack(spacing: Space.s) {
                if let footer = brief.loop.footer() {
                    Text(footer).font(.prismMeta).foregroundStyle(Theme.ink2).lineLimit(2).truncationMode(.tail)
                }
                Spacer(minLength: Space.xs)
                if let track = brief.session.track {
                    Button(stopping ? "Stopping after this turn" : "Stop after this turn") {
                        stopping = true
                        Task { await store.stopLoop(track) }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(.small)
                    .fixedSize()
                    .disabled(stopping)
                }
            }
        }
        .padding(Theme.boardCardPadding)
    }

    @ViewBuilder
    private func line(_ label: String, _ text: String?) -> some View {
        if let text {
            GridRow(alignment: .firstTextBaseline) {
                Text(label).font(.body).foregroundStyle(Theme.ink2)
                Text(text).font(.body).lineLimit(2).truncationMode(.tail).frame(maxWidth: .infinity, alignment: .leading)
            }
        }
    }
}
