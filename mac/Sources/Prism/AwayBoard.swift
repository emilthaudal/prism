import AppKit
import DeskCore
import SwiftUI

/// Feeds the window's key and the app's active state to `model.away`, which keeps when Emil last looked.
@MainActor
final class AwayObserver {
    private var tokens: [any NSObjectProtocol] = []

    init(model: WindowModel, window: NSWindow, now: @escaping () -> Date) {
        let center = NotificationCenter.default
        func watch(_ name: Notification.Name, object: AnyObject?, _ change: @escaping @MainActor () -> Void) {
            tokens.append(center.addObserver(forName: name, object: object, queue: .main) { _ in MainActor.assumeIsolated { change() } })
        }
        watch(NSWindow.didBecomeKeyNotification, object: window) { model.away.windowBecameKey(now: now()) }
        // A digest read for a minute leaves with the fade the board gives a card that goes.
        let resign: @MainActor () -> Void = {
            withAnimation(Motion.quick) { model.away.windowResigned(now: now()) }
        }
        watch(NSWindow.didResignKeyNotification, object: window, resign)
        watch(NSApplication.didResignActiveNotification, object: nil, resign)
        watch(NSApplication.willTerminateNotification, object: nil) { model.away.windowResigned(now: now()) }
        // A launch counts as coming in front, so a window that is already key (or a capture) still shows the digest.
        model.away.windowBecameKey(now: now())
    }
}
