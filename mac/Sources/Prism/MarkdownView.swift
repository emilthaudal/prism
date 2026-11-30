import AppKit
import DeskCore
import SwiftUI

/// A message's text: plain paragraphs as one Text, as before; anything with blocks (code, tables, lists, headings,
/// quotes, rules) laid out block by block. Inline Markdown goes through `inline`, so D-id links keep working.
struct MessageText: View {
    var text: String
    var inline: (String) -> AttributedString = Theme.markdown

    var body: some View {
        let blocks = MarkdownCache.blocks(text)
        if MarkdownBlocks.isPlain(blocks) {
            paragraph(text)
        } else {
            VStack(alignment: .leading, spacing: Space.s) {
                ForEach(Array(blocks.enumerated()), id: \.offset) { _, block in
                    view(for: block)
                }
            }
        }
    }

    private func paragraph(_ s: String) -> some View {
        Text(inline(s)).textSelection(.enabled).prose().fixedSize(horizontal: false, vertical: true)
    }

    @ViewBuilder private func view(for block: MarkdownBlock) -> some View {
        switch block {
        case .paragraph(let s): paragraph(s)
        case .code(_, let code): CodeBlock(code: code)
        case .table(let header, let aligns, let rows): TableBlock(header: header, alignments: aligns, rows: rows, inline: inline)
        case .list(let items): ListBlock(items: items, inline: inline)
        case .heading(let level, let s):
            Text(inline(s))
                .font(Self.headingFont(level))
                .textSelection(.enabled)
                .prose()
                .fixedSize(horizontal: false, vertical: true)
                .padding(.top, Space.xs)
        case .quote(let s):
            HStack(alignment: .top, spacing: Space.m) {
                RoundedRectangle(cornerRadius: Theme.laneRail / 2, style: .continuous).fill(.tertiary).frame(width: Theme.laneRail)
                Text(inline(s)).foregroundStyle(.secondary).textSelection(.enabled).prose().fixedSize(horizontal: false, vertical: true)
            }
        case .rule:
            Rectangle().fill(Theme.hairline).frame(height: 1).padding(.vertical, Space.xs)
        }
    }

    /// One step up the ramp per level, none past the title: 1 and 2 sit at the title step (1 rounded), 3 is body semibold.
    static func headingFont(_ level: Int) -> Font {
        switch level {
        case 1: .prismTitle
        case 2: .title3.weight(.semibold)
        default: .body.weight(.semibold)
        }
    }
}

private extension View {
    /// A quiet surface that reaches Space.l past the text column, as cards do, so its content lines up with the prose
    /// and sits Space.l (more than the corner radius) inside the edge.
    func blockSurface() -> some View {
        padding(Space.l)
            .background(Theme.cardFill, in: RoundedRectangle(cornerRadius: Theme.cardRadius, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: Theme.cardRadius, style: .continuous).strokeBorder(Theme.hairline))
            .padding(.horizontal, -Space.l)
    }
}

/// A small Copy button that says "Copied" for a moment after a click.
struct CopyButton: View {
    var text: String
    var help = "Copy"
    @State private var copied = false

    var body: some View {
        Button(copied ? "Copied" : "Copy") {
            NSPasteboard.general.clearContents()
            NSPasteboard.general.setString(text, forType: .string)
            copied = true
            Task {
                try? await Task.sleep(for: .seconds(1.5))
                copied = false
            }
        }
        .buttonStyle(.plain)
        .font(.prismMeta)
        .foregroundStyle(.secondary)
        .padding(.horizontal, Space.s)
        .padding(.vertical, Space.xs)
        .background(.regularMaterial, in: RoundedRectangle(cornerRadius: Space.s, style: .continuous))
        .help(help)
    }
}

extension View {
    /// Shows `CopyButton` in the top-trailing corner while the pointer is over the view.
    func copyOnHover(_ text: String, help: String = "Copy", top: CGFloat = 0, trailing: CGFloat = 0) -> some View {
        modifier(CopyOnHover(text: text, help: help, top: top, trailing: trailing))
    }
}

private struct CopyOnHover: ViewModifier {
    var text: String
    var help: String
    var top: CGFloat
    var trailing: CGFloat
    @State private var hovering = false
    @Environment(\.accessibilityReduceMotion) private var reduce

    func body(content: Content) -> some View {
        content
            .overlay(alignment: .topTrailing) {
                CopyButton(text: text, help: help)
                    .padding(.top, top)
                    .padding(.trailing, trailing)
                    .opacity(hovering ? 1 : 0)
                    .allowsHitTesting(hovering)
                    .animation(Motion.fades(Motion.fade, reduce: reduce), value: hovering)
            }
            .onHover { hovering = $0 }
    }
}

struct CodeBlock: View {
    var code: String

    var body: some View {
        ScrollView(.horizontal) {
            Text(code)
                .font(.prismCode)
                .textSelection(.enabled)
                .fixedSize()
                .padding(.trailing, Space.xxl)
        }
        .scrollIndicators(.automatic)
        .blockSurface()
        .copyOnHover(code, help: "Copy the code", top: Space.s, trailing: Space.s - Space.l)
    }
}

struct TableBlock: View {
    var header: [String]
    var alignments: [MarkdownBlock.Align]
    var rows: [[String]]
    var inline: (String) -> AttributedString

    var body: some View {
        let columns = max(header.count, rows.map(\.count).max() ?? 0, 1)
        TableLayout(columns: columns, columnSpacing: Space.l, rowSpacing: Space.s) {
            ForEach(0..<columns, id: \.self) { c in
                cell(c < header.count ? header[c] : "", column: c, bold: true)
            }
            ForEach(Array(rows.enumerated()), id: \.offset) { _, row in
                Rectangle().fill(Theme.hairline)
                ForEach(0..<columns, id: \.self) { c in cell(c < row.count ? row[c] : "", column: c, bold: false) }
            }
        }
        .blockSurface()
    }

    private func cell(_ s: String, column: Int, bold: Bool) -> some View {
        let align = column < alignments.count ? alignments[column] : .leading
        let frameAlign: Alignment = align == .trailing ? .trailing : align == .center ? .center : .leading
        return Text(inline(s))
            .fontWeight(bold ? .semibold : nil)
            .textSelection(.enabled)
            .multilineTextAlignment(align == .trailing ? .trailing : align == .center ? .center : .leading)
            .frame(maxWidth: .infinity, alignment: frameAlign)
            .layoutValue(key: CellMinWidth.self, value: Self.longestWord(s, bold: bold))
    }

    /// The width of the cell's longest word, so a column never narrows to break one mid-word while it has room.
    private static func longestWord(_ s: String, bold: Bool) -> CGFloat {
        let font = NSFont.systemFont(ofSize: NSFont.preferredFont(forTextStyle: .body).pointSize, weight: bold ? .semibold : .regular)
        return s.split(whereSeparator: \.isWhitespace)
            .map { ceil(String($0).size(withAttributes: [.font: font]).width) }
            .max() ?? 0
    }
}

private struct CellMinWidth: LayoutValueKey {
    static let defaultValue: CGFloat = 0
}

/// A Markdown table laid out like a browser's auto table: each column gets its unwrapped width when the table fits,
/// otherwise its longest word plus a share of the free width in proportion to how much more it wants. Every row is
/// then as tall as its tallest cell at those widths, so wrapped text never runs into the next row (EMI-517).
/// Subviews: `columns` header cells, then per row a separator and `columns` cells.
struct TableLayout: Layout {
    var columns: Int
    var columnSpacing: CGFloat
    var rowSpacing: CGFloat

    struct Plan {
        var widths: [CGFloat]
        var heights: [CGFloat]
        var size: CGSize
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        plan(width: proposal.width, subviews: subviews).size
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let p = plan(width: bounds.width, subviews: subviews)
        var y = bounds.minY
        for (r, cells) in rowCells(subviews).enumerated() {
            if r > 0 {
                y += rowSpacing
                let sep = subviews[cells.lowerBound - 1]
                sep.place(at: CGPoint(x: bounds.minX, y: y), proposal: ProposedViewSize(width: p.size.width, height: 1))
                y += 1 + rowSpacing
            }
            var x = bounds.minX
            for (c, i) in cells.enumerated() {
                subviews[i].place(at: CGPoint(x: x, y: y), proposal: ProposedViewSize(width: p.widths[c], height: p.heights[r]))
                x += p.widths[c] + columnSpacing
            }
            y += p.heights[r]
        }
    }

    /// The subview indices of each row's cells, header first.
    private func rowCells(_ subviews: Subviews) -> [Range<Int>] {
        guard columns > 0, subviews.count >= columns else { return [] }
        var out = [0..<columns]
        var i = columns
        while i + 1 + columns <= subviews.count {
            out.append((i + 1)..<(i + 1 + columns))
            i += 1 + columns
        }
        return out
    }

    func plan(width: CGFloat?, subviews: Subviews) -> Plan {
        let rows = rowCells(subviews)
        guard !rows.isEmpty else { return Plan(widths: [], heights: [], size: .zero) }
        var ideal = [CGFloat](repeating: 0, count: columns)
        var least = [CGFloat](repeating: 0, count: columns)
        for cells in rows {
            for (c, i) in cells.enumerated() {
                ideal[c] = max(ideal[c], ceil(subviews[i].sizeThatFits(.unspecified).width))
                least[c] = max(least[c], subviews[i][CellMinWidth.self])
            }
        }
        least = zip(least, ideal).map { min($0, $1) }
        let gaps = columnSpacing * CGFloat(columns - 1)
        let widths = Self.columnWidths(ideal: ideal, least: least, available: width.map { max(0, $0 - gaps) })
        let heights = rows.map { cells in
            cells.enumerated().map { c, i in
                ceil(subviews[i].sizeThatFits(ProposedViewSize(width: widths[c], height: nil)).height)
            }.max() ?? 0
        }
        let height = heights.reduce(0, +) + CGFloat(rows.count - 1) * (2 * rowSpacing + 1)
        return Plan(widths: widths, heights: heights, size: CGSize(width: widths.reduce(0, +) + gaps, height: height))
    }

    /// Ideal widths when they fit; otherwise each column's least width plus a share of what is left in proportion to
    /// how much more it wants; when even the least widths don't fit, those scaled down to fit.
    static func columnWidths(ideal: [CGFloat], least: [CGFloat], available: CGFloat?) -> [CGFloat] {
        guard let available else { return ideal }
        let wantAll = ideal.reduce(0, +)
        if wantAll <= available { return ideal }
        let leastAll = least.reduce(0, +)
        if leastAll >= available {
            guard leastAll > 0 else { return least }
            return least.map { floor($0 * available / leastAll) }
        }
        let spare = available - leastAll
        let more = zip(ideal, least).map { $0 - $1 }
        let moreAll = more.reduce(0, +)
        return zip(least, more).map { l, m in floor(l + (moreAll > 0 ? spare * m / moreAll : 0)) }
    }
}

struct ListBlock: View {
    var items: [MarkdownBlock.Item]
    var inline: (String) -> AttributedString

    var body: some View {
        VStack(alignment: .leading, spacing: Space.xs) {
            ForEach(Array(items.enumerated()), id: \.offset) { _, item in
                HStack(alignment: .firstTextBaseline, spacing: Space.s) {
                    Text(item.ordinal.map { "\($0)." } ?? (item.depth == 0 ? "\u{2022}" : "\u{25E6}"))
                        .foregroundStyle(.secondary)
                        .monospacedDigit()
                        .frame(minWidth: Space.l, alignment: .trailing)
                    Text(inline(item.text)).textSelection(.enabled).lineSpacing(Space.xxs).fixedSize(horizontal: false, vertical: true)
                }
                .padding(.leading, Theme.childIndent * CGFloat(item.depth))
                .frame(maxWidth: Theme.proseMaxWidth, alignment: .leading)
            }
        }
    }
}
