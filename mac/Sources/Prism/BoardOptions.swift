import DeskCore
import SwiftUI

/// How a decision's options are drawn on the board, while Emil picks by using them (composer polish, 8 Dec 2026).
/// The options he doesn't pick, this enum, the --board-options flag and the View > Board Options menu go in the slice
/// that records his pick.
enum BoardOptionStyle: String, CaseIterable {
    /// Glass capsules that wrap side by side; the recommended one leads with an ink dot and is semibold. A long label
    /// takes a second line instead of being cut.
    case capsules
    /// One glass bar per option, full width and stacked, "Recommended" at its trailing edge.
    case bars
    /// Plain rows as the composer draws them: a hollow ring per option, the recommended one filled, its row tinted.
    case rows

    nonisolated(unsafe) static var current = BoardOptionStyle(rawValue: UserDefaults.standard.string(forKey: "boardOptions") ?? "") ?? .capsules

    var title: String {
        switch self {
        case .capsules: "Capsules"
        case .bars: "Bars"
        case .rows: "Rows"
        }
    }

    /// The glass an option sits in; rows have none.
    var shape: AnyShape {
        switch self {
        case .capsules: AnyShape(RoundedRectangle(cornerRadius: Theme.capsuleHeight / 2, style: .continuous))
        case .bars: AnyShape(RoundedRectangle(cornerRadius: Space.m, style: .continuous))
        case .rows: AnyShape(RoundedRectangle(cornerRadius: Space.s, style: .continuous))
        }
    }
}

/// The options' arrangement: capsules wrap side by side, bars and rows stack.
struct BoardOptionsLayout<Content: View>: View {
    var style = BoardOptionStyle.current
    @ViewBuilder var content: Content

    var body: some View {
        switch style {
        case .capsules: WrapLayout(spacing: Space.s) { content }
        case .bars: VStack(alignment: .leading, spacing: Space.s) { content }
        case .rows: VStack(alignment: .leading, spacing: Space.xxs) { content }
        }
    }
}

/// One option on a board card, in the chosen style, answering on a click.
struct BoardOptionButton: View {
    var option: Option
    var recommended: Bool
    var style = BoardOptionStyle.current
    var action: () -> Void

    var body: some View {
        switch style {
        case .rows:
            Button(action: action) { label }
                .buttonStyle(RowButtonStyle(fill: recommended ? Theme.accent.opacity(0.10) : .clear))
                .help(option.description ?? "")
        case .capsules, .bars:
            Button(action: action) { label.contentShape(style.shape) }
                .buttonStyle(.plain)
                .help(option.description ?? "")
                .glassEffect(.regular.interactive(), in: style.shape)
        }
    }

    /// The option's text in its style; the board's pour also lays these out unseen to hold the card's height.
    @ViewBuilder var label: some View {
        switch style {
        case .capsules:
            HStack(alignment: .firstTextBaseline, spacing: Space.s) {
                if recommended { mark }
                Text(option.label).lineLimit(2)
            }
            .font(.body.weight(recommended ? .semibold : .regular))
            .padding(.horizontal, PourCardActions.capsuleInset)
            .padding(.vertical, Space.xs + Space.xxs)
            .frame(minHeight: Theme.capsuleHeight)
        case .bars:
            HStack(alignment: .firstTextBaseline, spacing: Space.s) {
                Text(option.label).font(.body.weight(recommended ? .semibold : .regular)).lineLimit(3)
                Spacer(minLength: Space.s)
                if recommended { Text("Recommended").font(.prismMeta).foregroundStyle(.secondary) }
            }
            .padding(.horizontal, Space.m)
            .padding(.vertical, Space.s)
            .frame(maxWidth: .infinity, alignment: .leading)
        case .rows:
            HStack(alignment: .firstTextBaseline, spacing: Space.s) {
                mark
                Text(option.label).lineLimit(3)
                Spacer(minLength: Space.s)
                if recommended { Text("Recommended").font(.prismMeta).foregroundStyle(.secondary) }
            }
            .padding(Space.s)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    /// The app's own dot, on the text's first baseline: filled ink for the recommended option, a hollow ring otherwise.
    private var mark: some View {
        Dot(color: recommended ? Theme.accent : Color.secondary, hollow: !recommended)
            .alignmentGuide(.firstTextBaseline) { $0[VerticalAlignment.center] + Theme.dotSize / 2 }
    }
}
