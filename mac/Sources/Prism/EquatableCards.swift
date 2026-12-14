import DeskCore
import SwiftUI

// Cards and rows that take a closure compare by their data. SwiftUI cannot compare a closure, so without this every
// card re-ran its body whenever its section did: a session's activity line re-ran every card on the board. Each
// closure captures only ids that the compared fields hold. Wrapped with .equatable() where they are built.

extension QuestionCard: @MainActor Equatable {
    static func == (a: Self, b: Self) -> Bool {
        a.store === b.store && a.question == b.question && a.track == b.track
            // The card shows only these of its session, which changes with every activity line.
            && a.session?.waitsOnPermission == b.session?.waitsOnPermission && a.session?.displayName == b.session?.displayName
            && a.selected == b.selected && sameMinute(a.now, b.now) && a.inline == b.inline
    }
}

extension LoopCard: @MainActor Equatable {
    static func == (a: Self, b: Self) -> Bool { a.store === b.store && a.brief == b.brief }
}

extension MilestoneCard: @MainActor Equatable {
    static func == (a: Self, b: Self) -> Bool { a.brief == b.brief && a.open == b.open && sameMinute(a.now, b.now) }
}

extension DoneReport: @MainActor Equatable {
    static func == (a: Self, b: Self) -> Bool { a.store === b.store && a.session == b.session }
}

extension TrackRow: @MainActor Equatable {
    static func == (a: Self, b: Self) -> Bool { a.row == b.row && a.expanded == b.expanded && sameMinute(a.now, b.now) }
}

extension SessionRow: @MainActor Equatable {
    static func == (a: Self, b: Self) -> Bool { a.item == b.item && sameMinute(a.now, b.now) && a.lane == b.lane && a.track == b.track }
}

extension LaneRow: @MainActor Equatable {
    static func == (a: Self, b: Self) -> Bool { a.session == b.session && a.detail == b.detail && (a.open == nil) == (b.open == nil) && (a.dismiss == nil) == (b.dismiss == nil) }
}

/// `store.now` is the clock, a new instant on every read; the cards show times to the minute ("5m ago").
private func sameMinute(_ a: Date, _ b: Date) -> Bool {
    Int(a.timeIntervalSinceReferenceDate / 60) == Int(b.timeIntervalSinceReferenceDate / 60)
}
