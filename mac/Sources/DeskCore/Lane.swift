/// A track's lane colour in the Prism style: one of the five colours the icon's beam splits into, carried from the
/// track's row down to its sessions and subagents.
public enum Lane: Int, CaseIterable, Sendable {
    case pink, amber, teal, blue, violet

    /// A colour from the id alone, for a track the board order doesn't cover. FNV-1a: Swift's own hashValue is seeded
    /// per launch, so it can't give a stable colour.
    public static func of(_ trackID: String) -> Lane {
        var hash: UInt32 = 2_166_136_261
        for byte in trackID.utf8 {
            hash ^= UInt32(byte)
            hash = hash &* 16_777_619
        }
        return Lane(rawValue: Int(hash % UInt32(allCases.count)))!
    }
}

/// The lanes of the open tracks, handed out in board order so no two share a colour until there are more than five.
/// Sidebar, board and conversation read the same map.
public struct Lanes: Equatable, Sendable {
    private var assigned: [String: Lane] = [:]

    public init(order: [String] = []) {
        for id in order where assigned[id] == nil {
            assigned[id] = Lane.allCases[assigned.count % Lane.allCases.count]
        }
    }

    public subscript(trackID: String) -> Lane { assigned[trackID] ?? Lane.of(trackID) }
}
