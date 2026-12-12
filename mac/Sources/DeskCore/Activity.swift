import Foundation

/// A session's activity ("TOOL: what", from the session hook) as a person would say it: the kind of work, not the tool's
/// name or its arguments.
public enum Activity {
    public static func readable(_ raw: String) -> String {
        let line = raw.trimmingCharacters(in: .whitespaces)
        let tool = line.firstIndex(of: ":").map { String(line[..<$0]) } ?? line
        switch tool {
        case "mcp__conveyor__request_deploy_approval": return "Asking Conveyor to deploy"
        case "Bash": return "Running a command"
        case "Read": return "Reading files"
        case "Edit", "Write", "MultiEdit", "NotebookEdit": return "Editing code"
        case "Grep", "Glob": return "Searching the code"
        case "WebFetch", "WebSearch": return "Reading the web"
        case "Agent", "Task": return "Running a subagent"
        default:
            let parts = tool.components(separatedBy: "__")
            if parts.count >= 3, parts[0] == "mcp", !parts[1].isEmpty { return "Using \(parts[1])" }
            return "Working"
        }
    }
}
