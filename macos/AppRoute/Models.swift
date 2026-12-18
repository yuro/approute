import Foundation

struct AppConfig: Codable, Equatable {
    var defaultInterface: String
    var fallbackInterface: String
    var autoStart: Bool
    var tunAddress: String
    var tunMtu: Int
    var dns: DNSConfig
    var rules: [AppRule]
}

struct DNSConfig: Codable, Equatable {
    var enabled: Bool
    var listen: String
    var upstream: String
    var interface: String
    var suffixes: [String]
}

struct AppRule: Codable, Equatable, Identifiable {
    var app: String
    var bundleId: String?
    var interface: String
    var enabled: Bool

    var id: String {
        (bundleId ?? "") + "|" + app
    }

    var displayName: String {
        let path = app.isEmpty ? (bundleId ?? "未知应用") : app
        let base = (path as NSString).lastPathComponent
        return base.hasSuffix(".app") ? String(base.dropLast(4)) : base
    }
}

struct InterfaceInfo: Codable, Identifiable, Equatable {
    var name: String
    var label: String
    var ipv4: String?
    var gateway: String?
    var up: Bool
    var isDefault: Bool

    var id: String { name }
}

struct AppStatus: Codable, Equatable {
    var running: Bool
    var state: String
    var error: String?
    var tunName: String?
    var pid: Int
    var version: String
    var startedAt: String?
    var uptimeSeconds: Int64
    var defaultInterface: String
    var fallbackInterface: String
    var interfaces: [InterfaceInfo]?
    var connections: Int
    var configPath: String
    var controlAddr: String
    var dnsListen: String?
    var warnings: [String]?

    var interfaceList: [InterfaceInfo] { interfaces ?? [] }
    var warningList: [String] { warnings ?? [] }
}

struct ConnectionInfo: Codable, Identifiable, Equatable {
    var id: String
    var app: String
    var appPath: String?
    var bundleId: String?
    var pid: Int
    var proto: String
    var srcPort: Int
    var destination: String
    var destIp: String
    var destPort: Int
    var interface: String
    var rule: String?
    var reason: String?
    var bytesSent: Int64
    var bytesReceived: Int64
    var startedAt: String
    var lastSeen: String
    var status: String
    var error: String?

    var note: String {
        if let error, !error.isEmpty { return error }
        if let reason, !reason.isEmpty { return reason }
        if let rule, !rule.isEmpty { return rule }
        return ""
    }
}

struct ConnectionsResponse: Codable, Equatable {
    var active: [ConnectionInfo]
    var recent: [ConnectionInfo]
}

struct DoctorCheck: Codable, Identifiable, Equatable {
    var name: String
    var ok: Bool
    var severity: String?
    var detail: String

    var id: String { name + "|" + detail }
}

struct DoctorResult: Codable, Equatable {
    var ok: Bool
    var generatedAt: String
    var checks: [DoctorCheck]
}

struct LogsResponse: Codable {
    var lines: [String]
}

struct APIErrorBody: Codable {
    var error: String
}
