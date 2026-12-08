import Foundation

/// The landed sessions Emil cleared from the board's Landed fold. A client-side list, held between launches.
public struct LandedDismissals: Equatable, Sendable {
    public private(set) var ids: Set<String>

    public init(ids: Set<String> = []) { self.ids = ids }

    public mutating func dismiss(_ more: some Sequence<String>) { ids.formUnion(more) }

    /// Only the ids of sessions still in the snapshot, so the list doesn't outgrow them.
    public func pruned(to live: some Sequence<String>) -> LandedDismissals {
        LandedDismissals(ids: ids.intersection(live))
    }
}

/// Where the dismissals are held between launches: app-local, in the user defaults, like the kept messages.
public struct LandedDismissalStore {
    private static let key = "dismissedLanded"
    nonisolated(unsafe) private let defaults: UserDefaults

    public init(defaults: UserDefaults = .standard) { self.defaults = defaults }

    public func read() -> LandedDismissals { LandedDismissals(ids: Set(defaults.stringArray(forKey: Self.key) ?? [])) }
    public func write(_ dismissals: LandedDismissals) { defaults.set(dismissals.ids.sorted(), forKey: Self.key) }
}
