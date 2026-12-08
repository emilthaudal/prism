import DeskCore
import SwiftUI

/// A decision's options on the board stack as full-width glass bars (Emil's pick, 8 Dec 2026).
struct BoardOptionsLayout<Content: View>: View {
    @ViewBuilder var content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: Space.s) { content }
    }
}

/// One option on a board card: a full-width glass bar, "Recommended" at its trailing edge, answering on a click.
struct BoardOptionButton: View {
    var option: Option
    var recommended: Bool
    var action: () -> Void

    /// The glass a bar sits in.
    static let shape = RoundedRectangle(cornerRadius: Space.m, style: .continuous)

    var body: some View {
        Button(action: action) { label.contentShape(Self.shape) }
            .buttonStyle(.plain)
            .help(option.description ?? "")
            .glassEffect(.regular.interactive(), in: Self.shape)
    }

    /// The option's text; the board's pour also lays these out unseen to hold the card's height.
    var label: some View {
        HStack(alignment: .firstTextBaseline, spacing: Space.s) {
            Text(option.label).font(.body.weight(recommended ? .semibold : .regular)).lineLimit(3)
            Spacer(minLength: Space.s)
            if recommended { Text("Recommended").font(.prismMeta).foregroundStyle(.secondary) }
        }
        .padding(.horizontal, Space.m)
        .padding(.vertical, Space.s)
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}
