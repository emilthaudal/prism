import DeskCore
import SwiftUI

/// A prompt from the desk or the system in a transcript, as one quiet line: who sent it in ink, the words after it in
/// grey, cut at two lines until a click opens it whole. Emil's own prompts stay ink bubbles.
struct SentPrompt: View {
    var from: String
    var text: String
    @State private var open = false

    private var who: String { from == "desk" ? "Desk" : "System" }
    /// The words without the desk's "[desk] " mark, which the label already says.
    private var shown: String {
        let t = text.trimmingCharacters(in: .whitespacesAndNewlines)
        return t.hasPrefix("[desk] ") ? String(t.dropFirst("[desk] ".count)) : t
    }

    var body: some View {
        Button { withAnimation(Motion.quick) { open.toggle() } } label: {
            (Text(who + "  ").foregroundStyle(.primary) + Text(shown).foregroundStyle(Theme.ink2))
                .font(.body)
                .lineLimit(open ? nil : 2)
                .multilineTextAlignment(.leading)
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help(open ? "Show less" : "Show all")
        .conversationText()
    }
}

/// A prompt's text, folded past twelve lines to its first eight with Read more under it, as opencode-rune folds long
/// prompts. Short prompts draw as they are.
struct FoldedText: View {
    var text: String
    var foreground: Color = .primary
    @State private var open = false

    static let foldsPast = 12
    static let foldedLines = 8

    private var folds: Bool { text.split(separator: "\n", omittingEmptySubsequences: false).count > Self.foldsPast }

    var body: some View {
        VStack(alignment: .leading, spacing: Space.xs) {
            Text(Theme.markdown(text))
                .foregroundStyle(foreground)
                .textSelection(.enabled)
                .lineLimit(folds && !open ? Self.foldedLines : nil)
            if folds {
                Button(open ? "Show less" : "Read more") { withAnimation(Motion.quick) { open.toggle() } }
                    .buttonStyle(.plain)
                    .font(.prismMeta)
                    .foregroundStyle(foreground.opacity(0.7))
            }
        }
    }
}

/// A compaction in a transcript: a hairline with Compacted on it, which opens the summary Claude wrote, as Claude's
/// window and opencode-rune show it rather than as a prompt.
struct CompactionDivider: View {
    var summary: String
    var at: Date?
    @State private var open = false

    var body: some View {
        VStack(alignment: .leading, spacing: Space.s) {
            Button { withAnimation(Motion.quick) { open.toggle() } } label: {
                HStack(spacing: Space.s) {
                    Rectangle().fill(Theme.hairline).frame(height: 1)
                    Text(open ? "Compacted · hide summary" : "Compacted").font(.prismMeta).foregroundStyle(Theme.ink2).fixedSize()
                    if let at { Text(at.formatted(Theme.time)).font(.prismMeta).foregroundStyle(Theme.ink3).fixedSize() }
                    Rectangle().fill(Theme.hairline).frame(height: 1)
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help(open ? "Hide the summary" : "Show the summary Claude kept when it compacted")
            if open {
                Text(Theme.markdown(summary))
                    .foregroundStyle(Theme.ink2)
                    .textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
                    .transition(.opacity)
            }
        }
        .conversationText()
    }
}
