import Foundation

/// A pull request as a person says it: "repo #N", without the owner and a trailing "-service".
public enum PRName {
    public static func short(_ pr: String) -> String {
        let text = pr.trimmingCharacters(in: .whitespaces)
        var repo = ""
        var number = ""
        if let url = URL(string: text), url.host() != nil {
            let parts = url.pathComponents.filter { $0 != "/" }
            guard parts.count >= 4, parts[2] == "pull" else { return text }
            repo = parts[1]
            number = parts[3]
        } else if let hash = text.lastIndex(of: "#") {
            repo = String(text[..<hash].split(separator: "/").last ?? "")
            number = String(text[text.index(after: hash)...])
        } else {
            return text
        }
        if repo.hasSuffix("-service"), repo.count > "-service".count { repo.removeLast("-service".count) }
        return repo.isEmpty ? "#\(number)" : "\(repo) #\(number)"
    }
}
