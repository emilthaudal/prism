import AppKit
import DeskCore
import SwiftUI

/// The one spacing scale. Every margin, inset and gap in the window is one of these.
enum Space {
    /// Stacked flush: no gap.
    static let none: CGFloat = 0
    /// Only between stacked lines of text.
    static let xxs: CGFloat = 2
    static let xs: CGFloat = 4
    static let s: CGFloat = 8
    static let m: CGFloat = 12
    static let l: CGFloat = 16
    static let xl: CGFloat = 24
    static let xxl: CGFloat = 32
}

/// How things move: four tokens, none of them bounces. Under Reduce Motion a layout move jumps and a transition is a fade.
enum Motion {
    /// A row or card making room, a fold.
    static let quick = Animation.snappy(duration: 0.2)
    /// Something arriving, and the scroll that follows it.
    static let arrive = Animation.smooth(duration: 0.25)
    /// A session changing section.
    static let settle = Animation.smooth(duration: 0.3)
    /// A decision answered: its options making way for the countdown row, and back on Undo.
    static let answer = Animation.snappy(duration: 0.25)
    /// Glass changing shape: a decision pouring out of the field, into its countdown pill and back. At rest by 300 ms.
    static let pour = Animation.snappy(duration: 0.24)
    /// Opacity alone.
    static let fade = Animation.easeOut(duration: 0.15)
    /// An agent working: its dot's slow breath, full to faint and back (BreathingDot runs it on its own layer).
    static let breathPeriod: TimeInterval = 3.2
    /// "Needs you" showing up, once.
    static let needsYou = Animation.smooth(duration: 0.4)

    /// One turn of the sidebar's working ring.
    static let spinPeriod: TimeInterval = 1

    /// A layout move: the token, or nothing under Reduce Motion.
    static func moves(_ animation: Animation, reduce: Bool) -> Animation? { reduce ? nil : animation }

    /// A change of opacity: the token, or the fade under Reduce Motion.
    static func fades(_ animation: Animation, reduce: Bool) -> Animation { reduce ? fade : animation }

    /// An element fading in or out in its place.
    static var fadeTransition: AnyTransition { .opacity.animation(fade) }

    static func needsYouTransition(reduce: Bool) -> AnyTransition { .opacity.animation(fades(needsYou, reduce: reduce)) }
}

enum Theme {
    /// The least the answer field keeps beside a long "Send" label.
    static let answerFieldMin: CGFloat = 140
    static let ringSize: CGFloat = 14
    static let ringWidth: CGFloat = 2
    static let composerThumbnail: CGFloat = 72
    static let rowThumbnail: CGFloat = 48
    static let visualThumbnail: CGFloat = 96
    static let visualCardWidth: CGFloat = 150
    static let cardThumbnail: CGFloat = 56
    static let locale = Locale(identifier: "en_GB")
    static let time = Date.FormatStyle(date: .omitted, time: .shortened).locale(locale)

    // The Prism style (docs/design/identity-exploration.html, direction B): magenta is a decision coming back to
    // Emil, the five lane colours are tracks. Light and dark values from docs/design/prism-identity.html.
    static let question = dynamic(light: 0xD61F69, dark: 0xFF2E7E)
    static let alert = dynamic(light: 0xD63A1A, dark: 0xFF6B4A)
    static let done = dynamic(light: 0x13985A, dark: 0x3DD68C)
    /// Emil's own messages: ink, the colour the icon's beam is before it splits.
    static let ink = dynamic(light: 0x141418, dark: 0xF1F1F4)
    /// Greys tinted toward the ink (DESIGN.md): what follows, meta, faint.
    static let ink2 = dynamic(light: 0x5D5D66, dark: 0xB4B4BD)
    static let ink3 = dynamic(light: 0x8E8E97, dark: 0x85858E)
    static let ink4 = dynamic(light: 0xB4B4BC, dark: 0x5C5C64)
    static let onInk = dynamic(light: 0xFFFFFF, dark: 0x18181C)
    static let queued = warn
    /// A usage limit from 75 %: amber, short of the magenta that asks for Emil.
    static let warn = dynamic(light: 0xB26A00, dark: 0xF5A524)
    /// What acts or is chosen: a staged or recommended answer, a picked option, the selected card, a link. Ink, as the
    /// Send button is: no hue of its own, so magenta stays the only loud colour on the glass (Emil's pick, Dec 2026).
    static let accent = ink
    static let added = Color(nsColor: .systemGreen)
    static let removed = Color(nsColor: .systemRed)
    static let hairline = Color.primary.opacity(0.09)
    static let cardFill = Color.primary.opacity(0.04)
    /// What a decision's card sits on: lighter than the board, where every other row shares its section's sheet.
    static func lifted(_ scheme: ColorScheme) -> Color { Color.white.opacity(scheme == .dark ? 0.08 : 0.5) }

    /// Text inside a card or bubble sits at least its corner radius from the edge.
    static let cardRadius = Space.m
    static let cardPadding = Space.l
    /// Board cards sit Space.l in from the column, so their text lands Space.l + Space.m in.
    static let boardCardPadding = Space.m
    /// A track whose last move is older than this shows its time in warn.
    static let staleAfter: TimeInterval = 6 * 3600
    /// "Thu 22:40": when a milestone was reached.
    static let reached = Date.FormatStyle().locale(locale).weekday(.abbreviated).hour(.twoDigits(amPM: .omitted)).minute()
    static let usageLabelWidth: CGFloat = 32
    /// How soon a follow-up from Prism joins the message before it.
    static let followUpWindow: TimeInterval = 120
    static let bubbleRadius = Space.l
    static let composerRadius = Space.l
    /// A track's decision dialog scrolls past this, so the conversation keeps most of the window.
    static let dialogMaxHeight: CGFloat = 480
    /// A question's body shown whole scrolls past this.
    static let questionBodyMaxHeight: CGFloat = 240
    static let chipHeight: CGFloat = 16
    /// A glass capsule's height: a board option, its countdown pill, Undo.
    static let capsuleHeight: CGFloat = 28
    /// The hit area of an icon-only button.
    static let iconTarget: CGFloat = 20

    /// The conversation's readable column.
    static let chatMaxWidth: CGFloat = 720
    /// Prose wraps here, about 90 characters a line, inside the wider column.
    static let proseMaxWidth: CGFloat = 560
    /// A board dragged wider than this becomes the Flow overview.
    static let overviewAfter: CGFloat = 720
    static let flowHeadWidth: CGFloat = 200
    static let flowGutterWidth: CGFloat = 96
    /// The least a Flow column gets, so a token's name and age fit; the grid scrolls sideways below it.
    static let flowColumnMinWidth: CGFloat = 132
    static let boardMinWidth: CGFloat = 300
    static let boardIdealWidth: CGFloat = 340
    static let sidebarMinWidth: CGFloat = 220
    static let sidebarMaxWidth: CGFloat = 420
    static let dotSize: CGFloat = 7
    /// The working mark in the sidebar, a little larger than a dot as in the mockup.
    static let spinnerSize: CGFloat = 10
    static let childIndent = Space.xl
    /// The lane mark on a track row, and the tree lines down to its sessions.
    static let laneChip = CGSize(width: 3, height: 16)
    /// The lane mark beside a track row's two lines.
    static let laneRail: CGFloat = 2
    /// How far a row's tree lines reach past its top and bottom: across the gap between sidebar rows.
    static let treeBleed = Space.m
    /// How far above a session's row its piece of the lane bar starts, to meet the track's lane chip.
    static let treeReach = Space.xxl
    /// The frosted glass over the wall in the side columns (the mockup's --w-glass): the wall's colour shows through.
    /// Enough to melt the gradient's pinwheel centre into a wash, as the mockup's glass does.
    static let wallBlur: CGFloat = 64
    static let glass = dynamic(light: 0xFAFAFC, dark: 0x28282E).opacity(0.55)
    /// The sheet under the conversation (the mockup's --rv-paper): text, timestamps and cards sit on near-white or
    /// near-ink, not on the raw wall. The wall stays at full strength behind the sidebar and board.
    /// A veil, not a sheet: thin enough that the wall's gradient still shows through (it was 0.84/0.86 and read as flat
    /// white), thick enough that the wall's pastel (light) or deep (dark) stops stay quiet behind the text.
    static let paper = Color(nsColor: NSColor(name: nil) { appearance in
        appearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
            ? NSColor(hex: 0x16161A).withAlphaComponent(0.42)
            : NSColor.white.withAlphaComponent(0.38)
    })

    /// Opens the sidebar wide enough for the longest track name (EMI-405), within the column's bounds: the name plus
    /// the lane mark, the chip and the chevron.
    static func sidebarIdealWidth(names: [String]) -> CGFloat {
        let font = NSFont.preferredFont(forTextStyle: .body)
        let longest = names.map { ($0 as NSString).size(withAttributes: [.font: font]).width }.max() ?? 0
        return min(sidebarMaxWidth, max(300, (longest + 150).rounded()))
    }

    static func lane(_ lane: Lane) -> Color {
        switch lane {
        case .pink: Color(hex: 0xFF5C93)
        case .amber: Color(hex: 0xF5A524)
        case .teal: Color(hex: 0x2EC4C9)
        case .blue: Color(hex: 0x4C8DFF)
        case .violet: Color(hex: 0x9B6BFF)
        }
    }


    private static func dynamic(light: UInt32, dark: UInt32) -> Color {
        Color(nsColor: NSColor(name: nil) { appearance in
            NSColor(hex: appearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua ? dark : light)
        })
    }

    /// "now", "2m", "3h", "2d": how long ago, as the sidebar and the board show it.
    static func ago(_ date: Date?, now: Date) -> String {
        guard let date else { return "" }
        let s = max(0, now.timeIntervalSince(date))
        switch s {
        case ..<60: return "now"
        case ..<3600: return "\(Int(s / 60))m"
        case ..<86400: return "\(Int(s / 3600))h"
        default: return "\(Int(s / 86400))d"
        }
    }

    /// A decision's title: inline Markdown with code spans at label size in mono, their hyphens non-breaking so a
    /// branch or flag never wraps mid-word.
    static func questionMarkdown(_ s: String) -> AttributedString {
        if let hit = parsed["q" + s] { return hit }
        let bound = s.replacing(/`[^`]+`/) { $0.output.replacingOccurrences(of: "-", with: "\u{2011}") }
        var out = markdown(bound)
        for run in out.runs where run.inlinePresentationIntent?.contains(.code) == true {
            out[run.range].font = .prismCode
        }
        remember("q" + s, out)
        return out
    }

    /// A question laid out as title and body, by its text: worked out once, as the Markdown is.
    static func questionText(_ s: String) -> QuestionText {
        if let hit = laidOut[s] { return hit }
        let out = QuestionText(s)
        if laidOut.count > 500 { laidOut.removeAll(keepingCapacity: true) }
        laidOut[s] = out
        return out
    }

    nonisolated(unsafe) private static var laidOut: [String: QuestionText] = [:]

    /// Parsed Markdown by its source. A view's body can run on every frame of a transition (a glass morph does), and
    /// parsing a question and its options each time dropped frames. Views read it on the main actor only.
    nonisolated(unsafe) private static var parsed: [String: AttributedString] = [:]

    private static func remember(_ key: String, _ value: AttributedString) {
        if parsed.count > 2000 { parsed.removeAll(keepingCapacity: true) }
        parsed[key] = value
    }

    /// Inline Markdown (code spans, bold, links); plain text when it doesn't parse. A path to a file that exists
    /// (`~/x/findings.md`, `/Users/…`) becomes a file link, which the window opens in Quick Look.
    static func markdown(_ s: String) -> AttributedString {
        if let hit = parsed["m" + s] { return hit }
        var out = (try? AttributedString(markdown: s, options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace))) ?? AttributedString(s)
        linkPaths(in: &out)
        remember("m" + s, out)
        return out
    }

    private static func linkPaths(in text: inout AttributedString) {
        let plain = String(text.characters)
        // A path starts at `~/` or `/` after a space, bracket or quote, and runs to whitespace or a closing bracket.
        for match in plain.matches(of: /(?:^|[\s(\[`"'])((?:~\/|\/)[^\s()\[\]`"']+)/).reversed() {
            var path = String(match.output.1)
            while let last = path.last, ".,;:!?".contains(last) { path.removeLast() }
            let url = URL(fileURLWithPath: (path as NSString).expandingTildeInPath)
            guard path.count > 1, FileManager.default.fileExists(atPath: url.path) else { continue }
            let start = plain.distance(from: plain.startIndex, to: match.output.1.startIndex)
            let lower = text.characters.index(text.startIndex, offsetBy: start)
            let upper = text.characters.index(lower, offsetBy: path.count)
            guard text[lower..<upper].link == nil else { continue }
            text[lower..<upper].link = url
            text[lower..<upper].underlineStyle = .single
        }
    }

    /// Opens a file link in Quick Look, where the space bar and the panel's own button open it in its app.
    @MainActor static var openFiles: OpenURLAction {
        OpenURLAction { url in
            guard url.isFileURL else { return .systemAction }
            QuickLook.shared.show(files: [url])
            return .handled
        }
    }
}

/// How the conversation's entries are spaced: a new turn (Emil speaking) opens Space.xxl, entries in a turn sit Space.m
/// apart, and a Prism message soon after Prism's last one joins it.
enum Rhythm {
    enum Kind { case emil, prism, other }

    static func joins(_ kind: Kind, at: Date?, after prev: (kind: Kind, at: Date?)?) -> Bool {
        guard kind == .prism, let prev, prev.kind == .prism, let at, let before = prev.at else { return false }
        let elapsed = at.timeIntervalSince(before)
        return elapsed >= 0 && elapsed <= Theme.followUpWindow
    }

    static func gap(_ kind: Kind, at: Date?, after prev: (kind: Kind, at: Date?)?) -> CGFloat {
        guard prev != nil else { return 0 }
        if kind == .emil { return Space.xxl }
        return joins(kind, at: at, after: prev) ? Space.s : Space.m
    }
}

/// The type ramp (DESIGN.md): SF Pro, not rounded; 400 and 500, 600 for titles only. Anything new picks one of these.
extension Font {
    /// 22 pt: the Flow overview's headline sentence only.
    static let prismDisplay = Font.system(size: 22, weight: .regular)
    /// 17 pt semibold: window and board titles, a track's title.
    static let prismTitle = Font.system(size: 17, weight: .semibold)
    /// 28 pt medium, tabular digits: a stat's number at the Flow header's trailing edge.
    static let prismStat = Font.system(size: 28, weight: .medium).monospacedDigit()
    /// 15 pt: the board's pulse sentence.
    static let prismLead = Font.system(size: 15, weight: .regular)
    /// 14 pt medium: a track's name.
    static let prismName = Font.system(size: 14, weight: .medium)
    /// 13 pt medium: a decision wherever it is drawn.
    static let prismQuestion = Font.system(size: 13, weight: .medium)
    /// 12 pt, tabular digits: times, ages, counts, stats.
    static let prismMeta = Font.system(size: 12).monospacedDigit()
    /// A decision id.
    static let prismID = Font.system(size: 11.5, weight: .medium, design: .monospaced)
    static let prismMono = Font.system(size: 11.5, design: .monospaced)
    /// A code span inside a decision's title.
    static let prismCode = Font.body.monospaced()
}

extension View {
    /// The window's title bar is transparent, so a scrolling message would print through the title; the scroll view
    /// shows only what is below the title.
    func scrollsBelowTitle() -> some View {
        // Thinned out over one line, so no line of text is cut in half under the title (EMI-483).
        mask(VStack(spacing: Space.none) {
            LinearGradient(colors: [.clear, .black], startPoint: .top, endPoint: .bottom).frame(height: Space.xxl)
            Rectangle()
        })
    }

    /// Plain text in the conversation column: shapes sit Space.m in, text Space.m + Space.l, so text is Space.l inside the shapes' edge.
    func conversationText() -> some View { padding(.horizontal, Space.l) }

    /// Board text, headings and row marks: Space.m inside the cards' edge.
    func boardText() -> some View { padding(.horizontal, Space.m) }

    /// Message and report text: a readable measure and 18 pt lines.
    func prose() -> some View {
        lineSpacing(Space.xxs).frame(maxWidth: Theme.proseMaxWidth, alignment: .leading)
    }
}

extension NSColor {
    convenience init(hex: UInt32) {
        self.init(srgbRed: CGFloat(hex >> 16 & 0xFF) / 255, green: CGFloat(hex >> 8 & 0xFF) / 255, blue: CGFloat(hex & 0xFF) / 255, alpha: 1)
    }
}

extension Color {
    init(hex: UInt32) { self.init(nsColor: NSColor(hex: hex)) }
}

/// A track's lane mark at the start of its row.
struct LaneChip: View {
    var color: Color
    var height = Theme.laneChip.height

    var body: some View {
        RoundedRectangle(cornerRadius: Theme.laneChip.width / 2, style: .continuous)
            .fill(color)
            .frame(width: Theme.laneChip.width, height: height)
    }
}

/// Where a child row sits in its track's tree: the depth of its elbow and which trunks run on past it.
struct TreePlace {
    /// 1 for a session under its track, 2 for a subagent under its session.
    var depth: Int
    /// This row is the last child at its depth, so its elbow ends the line.
    var last: Bool
    /// At depth 2: the track's trunk runs on past this row to a later session.
    var trunkContinues = false
    /// At depth 1: the session has subagents, so a short line drops from its mark to theirs.
    var hasChildren = false
}

/// A track's lane beside its sessions and their subagents: the lane chip runs on as one bar, and the indent says which
/// row is whose (EMI-484; a tree of elbows into each mark was tried and read as heavy and untidy). Each row draws its
/// piece past its own top and bottom, across the gap between list rows, so the pieces join into one bar.
struct TreeLines: ViewModifier {
    var color: Color?
    var place: TreePlace

    func body(content: Content) -> some View {
        content.overlay(alignment: .leading) {
            if let color {
                GeometryReader { geo in
                    let h = geo.size.height
                    // The bar ends with the track's last row: its last session, or that session's last subagent.
                    let ends = place.depth == 1 ? (place.last && !place.hasChildren) : (place.last && !place.trunkContinues)
                    Path { p in
                        p.move(to: CGPoint(x: Space.l / 2, y: -Theme.treeReach))
                        p.addLine(to: CGPoint(x: Space.l / 2, y: ends ? h - Theme.laneChip.width / 2 : h + Theme.treeBleed))
                    }
                    .stroke(color, style: StrokeStyle(lineWidth: Theme.laneChip.width, lineCap: .round))
                }
                .allowsHitTesting(false)
            }
        }
    }
}

/// The wall behind the glass (direction B): the lane colours, soft, so the sidebar's glass shows the tracks' colours
/// through it. Light and dark from docs/design/prism-identity.html.
/// One wall for the whole window: each column draws its piece of it, centred at the same point of the window, so the
/// centre and the board read as one surface. Blurred as the mockup's glass blurs it, which softens the gradient's pinwheel.
struct PrismWall: View {
    @Environment(\.colorScheme) private var scheme
    @Environment(\.windowSize) private var window

    static func stops(_ scheme: ColorScheme) -> [Color] {
        let hex: [UInt32] = scheme == .dark
            ? [0x4A2436, 0x1D3352, 0x173B2C, 0x4A3B16, 0x4A2436]
            : [0xF4B8C8, 0xB9D7F7, 0xC6F0D8, 0xF8E3A8, 0xF4B8C8]
        return hex.map { Color(hex: $0) }
    }

    var body: some View {
        let stops = Self.stops(scheme)
        GeometryReader { geo in
            let frame = geo.frame(in: .global)
            let w = max(frame.width, 1), h = max(frame.height, 1)
            let size = window == .zero ? frame.size : window
            let center = UnitPoint(x: (size.width * 0.6 - frame.minX) / w, y: (size.height * 0.4 - frame.minY) / h)
            AngularGradient(colors: stops, center: center, angle: .degrees(200 - 90))
                .blur(radius: Theme.wallBlur, opaque: true)
        }
    }
}

extension EnvironmentValues {
    /// The window's content size, for the wall's shared centre.
    @Entry var windowSize: CGSize = .zero
    /// Each open track's lane, by board order.
    @Entry var lanes = Lanes()
}

struct Dot: View {
    var color: Color
    var hollow = false

    var body: some View {
        Group {
            if hollow {
                Circle().strokeBorder(color, lineWidth: 1.2)
            } else {
                Circle().fill(color)
            }
        }
        .frame(width: Theme.dotSize, height: Theme.dotSize)
    }
}

/// The sidebar's working mark, as in the mockup (EMI-440): a ring with a quarter gap, stroked as wide as the tree lines
/// in the track's lane colour, turning once a second. The system's spinner ignores the tint and reads grey and spoked.
/// Under Reduce Motion the ring holds still; its gap still says "working" beside the dots.
///
/// The turning is a Core Animation animation, run by the render server: a TimelineView redrew every spinner from the app
/// at the display's rate, which kept an idle window at 40 % CPU with a few sessions working.
struct Spinner: View {
    var color: Color? = nil

    @Environment(\.accessibilityReduceMotion) private var reduce

    var body: some View {
        SpinnerRing(color: color ?? .secondary, turns: !reduce)
            .frame(width: Theme.spinnerSize, height: Theme.spinnerSize)
            .accessibilityElement()
            .accessibilityLabel("Working")
    }
}

/// The spinner's ring as a layer, so it turns without the app drawing a frame.
private struct SpinnerRing: NSViewRepresentable {
    var color: Color
    var turns: Bool

    func makeNSView(context: Context) -> RingView { RingView() }

    func updateNSView(_ view: RingView, context: Context) {
        view.ring.strokeColor = color.resolve(in: context.environment).cgColor
        view.turns = turns
    }

    final class RingView: NSView {
        let ring = CAShapeLayer()
        var turns = true { didSet { if turns != oldValue { updateSpin() } } }

        init() {
            super.init(frame: .zero)
            wantsLayer = true
            ring.fillColor = nil
            ring.lineWidth = Theme.laneRail
            ring.lineCap = .round
            ring.strokeEnd = 0.75
            layer?.addSublayer(ring)
        }

        @available(*, unavailable)
        required init?(coder: NSCoder) { fatalError("init(coder:) is not used") }

        /// Flipped as SwiftUI is, so the arc starts at three o'clock and runs clockwise, as Circle().trim did.
        override var isFlipped: Bool { true }

        override func layout() {
            super.layout()
            CATransaction.begin()
            CATransaction.setDisableActions(true)
            ring.bounds = bounds
            ring.position = CGPoint(x: bounds.midX, y: bounds.midY)
            ring.path = CGPath(ellipseIn: bounds.insetBy(dx: Theme.laneRail / 2, dy: Theme.laneRail / 2), transform: nil)
            CATransaction.commit()
        }

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            updateSpin()
        }

        /// Clockwise, once a period, every ring in step: each starts at the same phase of the media clock.
        private func updateSpin() {
            ring.removeAnimation(forKey: "spin")
            guard turns, window != nil else { return }
            let spin = CABasicAnimation(keyPath: "transform.rotation.z")
            spin.fromValue = 0
            spin.toValue = 2 * Double.pi
            spin.duration = Motion.spinPeriod
            spin.repeatCount = .infinity
            spin.isRemovedOnCompletion = false
            let now = CACurrentMediaTime()
            spin.beginTime = ring.convertTime(now - now.truncatingRemainder(dividingBy: Motion.spinPeriod), from: nil)
            ring.add(spin, forKey: "spin")
        }
    }
}

/// The board's working mark: a dot that breathes between full and 35 % once every 3.2 s. Like the spinner it is a Core
/// Animation animation on its own layer: as a SwiftUI `repeatForever` it made the app redraw the whole window's display
/// list on every frame for as long as an agent worked, about two thirds of the main thread at 144 Hz, so every other
/// change on the board missed frames. Under Reduce Motion it holds still.
struct BreathingDot: View {
    var color: Color
    @Environment(\.accessibilityReduceMotion) private var reduce

    var body: some View {
        BreathingLayer(color: color, breathes: !reduce).frame(width: Theme.dotSize, height: Theme.dotSize)
    }
}

private struct BreathingLayer: NSViewRepresentable {
    var color: Color
    var breathes: Bool

    func makeNSView(context: Context) -> DotView { DotView() }

    func updateNSView(_ view: DotView, context: Context) {
        view.dot.backgroundColor = color.resolve(in: context.environment).cgColor
        view.breathes = breathes
    }

    final class DotView: NSView {
        let dot = CALayer()
        var breathes = true { didSet { if breathes != oldValue { updateBreath() } } }

        init() {
            super.init(frame: .zero)
            wantsLayer = true
            layer?.addSublayer(dot)
        }

        @available(*, unavailable)
        required init?(coder: NSCoder) { fatalError("init(coder:) is not used") }

        override func layout() {
            super.layout()
            CATransaction.begin()
            CATransaction.setDisableActions(true)
            dot.frame = bounds
            dot.cornerRadius = min(bounds.width, bounds.height) / 2
            CATransaction.commit()
        }

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            updateBreath()
        }

        /// Every dot in step: each starts at the same phase of the media clock, as the spinners do.
        private func updateBreath() {
            dot.removeAnimation(forKey: "breath")
            guard breathes, window != nil else { return }
            let breath = CABasicAnimation(keyPath: "opacity")
            breath.fromValue = 1
            breath.toValue = 0.35
            breath.duration = Motion.breathPeriod / 2
            breath.autoreverses = true
            breath.repeatCount = .infinity
            breath.timingFunction = CAMediaTimingFunction(name: .easeInEaseOut)
            breath.isRemovedOnCompletion = false
            let now = CACurrentMediaTime()
            breath.beginTime = dot.convertTime(now - now.truncatingRemainder(dividingBy: Motion.breathPeriod), from: nil)
            dot.add(breath, forKey: "breath")
        }
    }
}

/// A small tinted capsule: Question, Permission, Error, Recommended, Ready to land. Its word sits darker (lighter in
/// dark) than its tint.
struct Pill: View {
    var text: String
    var color: Color

    var body: some View {
        Text(text)
            .font(.subheadline.weight(.medium))
            // The word a step toward ink from its mark, so it reads as text (Superego's status-*-text).
            .foregroundStyle(color.mix(with: Theme.ink, by: 0.3))
            .padding(.horizontal, Space.s)
            .frame(height: Theme.chipHeight)
            .background(color.opacity(0.14), in: RoundedRectangle(cornerRadius: Space.s, style: .continuous))
    }
}

struct DiffStat: View {
    var changes: Changes

    var body: some View {
        HStack(spacing: Space.xs) {
            Text("+\(changes.added)").foregroundStyle(Theme.added)
            Text("\u{2212}\(changes.removed)").foregroundStyle(Theme.removed)
        }
        .font(.prismMeta)
    }
}

extension EnvironmentValues {
    /// Whether the digit keys answer the decision. A focused field types them instead.
    @Entry var keysLive = true
}

extension View {
    /// An icon-only button's label, with a 20 pt hit area.
    func iconTarget() -> some View {
        frame(width: Theme.iconTarget, height: Theme.iconTarget).contentShape(Rectangle())
    }
}

/// The primary action in ink: Theme.ink fill, Theme.onInk label, drawn the same whether or not the window is key, since
/// a system prominent button greys out in a window that is not active and then reads as disabled. Disabled is 40 %.
struct InkButtonStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        Target(configuration: configuration)
    }

    private struct Target: View {
        let configuration: Configuration
        @Environment(\.isEnabled) private var enabled

        var body: some View {
            configuration.label
                .foregroundStyle(Theme.onInk)
                .padding(.horizontal, Space.m)
                .padding(.vertical, Space.xs)
                .background(Capsule().fill(Theme.ink))
                .opacity(enabled ? (configuration.isPressed ? 0.8 : 1) : 0.4)
        }
    }
}

/// One style for every row- or card-shaped target: rest clear (a card keeps its fill), hover 5 %, pressed 9 % at once and
/// eased out over 0.12 s on release, disabled 40 %. No scale.
struct RowButtonStyle: ButtonStyle {
    /// What the target rests on: clear for a row, the card's fill, or an accent for a staged or recommended option.
    var fill: Color = .clear
    var radius = Space.s
    /// A card: its hairline darkens to 0.16 while the pointer is on it.
    var card = false
    /// A board row that informs (a report, a track, a loop): no fill or hairline of its own, since its section's sheet
    /// holds it (BoardGroup); it still shades under the pointer.
    var informs = false
    /// A decision's card: lifted to a lighter fill that nothing else on the board has (EMI-480).
    var decides = false

    func makeBody(configuration: Configuration) -> some View {
        Target(configuration: configuration, style: self)
    }

    private struct Target: View {
        let configuration: Configuration
        let style: RowButtonStyle
        @Environment(\.isEnabled) private var enabled
        @Environment(\.targetID) private var targetID
        @Environment(WindowModel.self) private var model: WindowModel?
        @State private var pointerOver = false
        @Environment(\.colorScheme) private var scheme

        var body: some View {
            let scripted = targetID != nil && model?.hoveredTarget == targetID
            let hovering = pointerOver || scripted
            let pressed = configuration.isPressed || (targetID != nil && model?.pressedTarget == targetID)
            let shade = pressed ? 0.09 : (hovering && enabled ? 0.05 : 0)
            let shape = RoundedRectangle(cornerRadius: style.radius, style: .continuous)
            let outlined = style.card && !style.informs
            configuration.label
                .background(shape.fill(style.informs ? Color.clear : (style.decides ? Theme.lifted(scheme) : style.fill)))
                .background(shape.fill(Color.primary.opacity(shade)))
                .overlay { if outlined { shape.strokeBorder(hovering && enabled ? Color.primary.opacity(0.16) : Theme.hairline) } }
                .contentShape(shape)
                .opacity(enabled ? 1 : 0.4)
                .onHover { pointerOver = $0 && (model?.pointerLive ?? true) }
                .animation(pressed ? nil : .easeOut(duration: 0.12), value: shade)
                .onAppear { BodyProbe.hit("appear \(targetID ?? "row")") }
                .onDisappear { BodyProbe.hit("disappear \(targetID ?? "row")") }
        }
    }
}

extension EnvironmentValues {
    /// Names a target for a demo script's hover and press (`card:D16`, `row:track:121`, `send`).
    @Entry var targetID: String?
}

extension View {
    func targetID(_ id: String) -> some View { environment(\.targetID, id) }
}

/// A sidebar row's hover and pressed shade, the strengths of RowButtonStyle's: under the pointer, or while a demo script
/// holds the row. Only rows that open something carry it, so a row with no shade (a subagent) reads as not clickable.
/// The selected row has the list's own highlight and takes no shade.
struct ScriptedShade: ViewModifier {
    var id: String
    var model: WindowModel
    var item: SidebarItem? = nil
    @State private var pointerOver = false

    func body(content: Content) -> some View {
        let hovering = (pointerOver || model.hoveredTarget == id) && (item == nil || model.selection != item)
        let shade = model.pressedTarget == id ? 0.09 : (hovering ? 0.05 : 0)
        content
            // The list's highlight reaches past the row's content; the shade fills the same box.
            .background(RoundedRectangle(cornerRadius: Space.s, style: .continuous).fill(Color.primary.opacity(shade)).padding(.horizontal, -Space.s + Space.xxs).padding(.vertical, -Space.xs))
            .contentShape(Rectangle())
            .onHover { pointerOver = $0 && model.pointerLive }
            .animation(.easeOut(duration: 0.12), value: shade)
    }
}

/// The hover and pressed shade of a control the system draws and an app can't set (a bordered button, interactive glass),
/// shown only while a demo script holds its target, so a still can show the state. A pointer on the real control draws
/// the control's own.
struct ScriptedTint<S: Shape>: ViewModifier {
    var id: String
    var shape: S
    @Environment(WindowModel.self) private var model: WindowModel?

    func body(content: Content) -> some View {
        let shade = model?.pressedTarget == id ? 0.09 : (model?.hoveredTarget == id ? 0.05 : 0)
        content.overlay { shape.fill(Color.primary.opacity(shade)).allowsHitTesting(false) }
    }
}

/// A keyboard shortcut hint.
struct KeyHint: View {
    var text: String
    @Environment(\.keysLive) private var live

    var body: some View {
        Text(text)
            .font(.subheadline.monospaced())
            .foregroundStyle(live ? AnyShapeStyle(.secondary) : AnyShapeStyle(.tertiary))
            .padding(.horizontal, Space.xs)
            .padding(.vertical, Space.xxs)
            .background(RoundedRectangle(cornerRadius: Space.xs).strokeBorder(Theme.hairline))
            .opacity(live ? 1 : 0.55)
    }
}

extension DeskStore {
    /// The sidebar's ideal width for the tracks' names.
    var sidebarIdealWidth: CGFloat { Theme.sidebarIdealWidth(names: trackNames) }
}

/// A column's content that fills what it is offered and asks for a fixed minimum. AppKit asks each column's hosting
/// view for its minimum size on every update; without this SwiftUI measures every card and line in the column to answer.
struct FillColumn: Layout {
    var minWidth: CGFloat = 0
    var minHeight: CGFloat = 0

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        CGSize(width: max(proposal.width ?? minWidth, minWidth), height: max(proposal.height ?? minHeight, minHeight))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        for view in subviews { view.place(at: bounds.origin, proposal: ProposedViewSize(bounds.size)) }
    }

    // A column has no baseline to align: the default asks every child where its own is, which lays the column out.
    func explicitAlignment(of guide: HorizontalAlignment, in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGFloat? { nil }
    func explicitAlignment(of guide: VerticalAlignment, in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGFloat? { nil }
}
