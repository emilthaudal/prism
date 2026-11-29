import Foundation

/// Counts how often a view's body runs, for checking what a change redraws (EMI-504). Off unless the app starts with
/// PRISM_BODY_PROBE=1; then each body run writes `body NAME` to stderr. Use it as `let _ = BodyProbe.hit("board")`.
enum BodyProbe {
    static let on = ProcessInfo.processInfo.environment["PRISM_BODY_PROBE"] == "1"

    static func hit(_ name: @autoclosure () -> String) {
        guard on else { return }
        FileHandle.standardError.write(Data("body \(name())\n".utf8))
    }
}
