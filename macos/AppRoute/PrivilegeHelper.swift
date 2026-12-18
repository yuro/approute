import Foundation

enum PrivilegeError: LocalizedError {
    case missingResource(String)
    case cancelled
    case commandFailed(String)

    var errorDescription: String? {
        switch self {
        case .missingResource(let message):
            return message
        case .cancelled:
            return "已取消管理员授权"
        case .commandFailed(let message):
            return message
        }
    }
}

enum PrivilegeHelper {
    static func installService() async throws {
        let cli = try locateCLI()
        let daemon = try locateDaemon()
        let bundle = Bundle.main.bundleURL.path
        let command = "\(shellQuote(cli.path)) install --app \(shellQuote(bundle)) --daemon \(shellQuote(daemon.path))"
        try await runAdministratorCommand(command)
    }

    static func uninstallService() async throws {
        let cli = try locateCLI()
        try await runAdministratorCommand("\(shellQuote(cli.path)) uninstall")
    }

    private static func locateCLI() throws -> URL {
        let candidates = resourceCandidates(named: "approute") + [
            URL(fileURLWithPath: "/usr/local/bin/approute")
        ]
        for candidate in candidates where FileManager.default.isExecutableFile(atPath: candidate.path) {
            return candidate
        }
        throw PrivilegeError.missingResource("AppRoute 安装资源缺失：未找到 approute 命令行工具。请重新构建并安装应用。")
    }

    private static func locateDaemon() throws -> URL {
        let candidates = resourceCandidates(named: "approuted") + [
            URL(fileURLWithPath: "/Library/Application Support/AppRoute/approuted")
        ]
        for candidate in candidates where FileManager.default.isExecutableFile(atPath: candidate.path) {
            return candidate
        }
        throw PrivilegeError.missingResource("AppRoute 安装资源缺失：未找到 approuted 后台程序。请重新构建并安装应用。")
    }

    private static func resourceCandidates(named name: String) -> [URL] {
        var candidates: [URL] = []
        if let resources = Bundle.main.resourceURL {
            candidates.append(resources.appendingPathComponent(name))
        }
        let executableDir = Bundle.main.executableURL?.deletingLastPathComponent()
        if let executableDir {
            candidates.append(executableDir.appendingPathComponent(name))
        }
        return candidates
    }

    private static func runAdministratorCommand(_ command: String) async throws {
        let script = "do shell script \"\(appleScriptEscaped(command))\" with administrator privileges"
        try await Task.detached(priority: .userInitiated) {
            let process = Process()
            process.executableURL = URL(fileURLWithPath: "/usr/bin/osascript")
            process.arguments = ["-e", script]

            let stdoutPipe = Pipe()
            let stderrPipe = Pipe()
            process.standardOutput = stdoutPipe
            process.standardError = stderrPipe

            do {
                try process.run()
            } catch {
                throw PrivilegeError.commandFailed("无法启动管理员授权：\(error.localizedDescription)")
            }

            let stdoutData = stdoutPipe.fileHandleForReading.readDataToEndOfFile()
            let stderrData = stderrPipe.fileHandleForReading.readDataToEndOfFile()
            process.waitUntilExit()

            let stdout = String(decoding: stdoutData, as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)
            let stderr = String(decoding: stderrData, as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)
            guard process.terminationStatus == 0 else {
                let detail = [stderr, stdout].filter { !$0.isEmpty }.joined(separator: "\n")
                let lowered = detail.lowercased()
                if lowered.contains("-128") || lowered.contains("cancel") || detail.contains("取消") {
                    throw PrivilegeError.cancelled
                }
                throw PrivilegeError.commandFailed(detail.isEmpty ? "管理员命令执行失败（退出码 \(process.terminationStatus)）" : detail)
            }
        }.value
    }

    private static func shellQuote(_ value: String) -> String {
        "'" + value.replacingOccurrences(of: "'", with: "'\\''") + "'"
    }

    private static func appleScriptEscaped(_ value: String) -> String {
        value
            .replacingOccurrences(of: "\\", with: "\\\\")
            .replacingOccurrences(of: "\"", with: "\\\"")
    }
}
