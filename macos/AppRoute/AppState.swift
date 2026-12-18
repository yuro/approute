import AppKit
import Combine
import Foundation

enum SidebarTab: String, CaseIterable, Identifiable {
    case overview
    case rules
    case connections
    case settings
    case diagnostics

    var id: String { rawValue }

    var title: String {
        switch self {
        case .overview: return "概览"
        case .rules: return "App 规则"
        case .connections: return "连接"
        case .settings: return "设置"
        case .diagnostics: return "诊断"
        }
    }

    var systemImage: String {
        switch self {
        case .overview: return "gauge.medium"
        case .rules: return "app.badge.checkmark"
        case .connections: return "arrow.left.arrow.right"
        case .settings: return "gearshape"
        case .diagnostics: return "waveform.path.ecg"
        }
    }
}

@MainActor
final class AppState: ObservableObject {
    @Published var status: AppStatus?
    @Published var config: AppConfig?
    @Published var activeConnections: [ConnectionInfo] = []
    @Published var recentConnections: [ConnectionInfo] = []
    @Published var doctor: DoctorResult?
    @Published var logs: [String] = []

    @Published var selectedTab: SidebarTab = .overview
    @Published var serviceError: String?
    @Published var actionError: String?
    @Published var actionMessage: String?
    @Published var busy = false
    @Published var installing = false
    @Published var savingConfig = false
    @Published var loadingDoctor = false
    @Published var loadingLogs = false
    @Published var showingLogs = false
    @Published var lastUpdated: Date?

    private let client = APIClient()
    private var pollTask: Task<Void, Never>?
    private var pendingSave: Task<Void, Never>?
    private var messageDismissTask: Task<Void, Never>?
    private var configRevision = 0
    private var bootstrapped = false
    private var polling = false
    private var doctorRequestInFlight = false

    init() {
        Task { [weak self] in
            await self?.bootstrap()
        }
    }

    deinit {
        pollTask?.cancel()
        pendingSave?.cancel()
        messageDismissTask?.cancel()
    }

    var isRunning: Bool {
        status?.running == true
    }

    var isServiceAvailable: Bool {
        status != nil
    }

    var interfaceChoices: [String] {
        var names: [String] = []
        func add(_ name: String) {
            guard !name.isEmpty, !names.contains(name) else { return }
            names.append(name)
        }
        if let status {
            for item in status.interfaceList {
                add(item.name)
            }
        }
        if let config {
            add(config.defaultInterface)
            add(config.fallbackInterface)
            add(config.dns.interface)
            for rule in config.rules {
                add(rule.interface)
            }
        }
        if names.isEmpty {
            names = ["en0", "en9"]
        }
        return names
    }

    var usableInterfaceChoices: [String] {
        let names = status?.interfaceList.map(\.name) ?? []
        if !names.isEmpty {
            return names
        }
        return config.map { [$0.defaultInterface] } ?? []
    }

    func bootstrap() async {
        guard !bootstrapped else { return }
        bootstrapped = true
        await refreshAll(loadConfig: true)
        startPolling()
    }

    func refreshAll(loadConfig: Bool = true) async {
        do {
            let status = try await client.fetchStatus()
            let connections = try await client.fetchConnections()
            self.status = status
            self.activeConnections = connections.active
            self.recentConnections = connections.recent
            if loadConfig || self.config == nil {
                self.config = try await client.fetchConfig()
            }
            self.serviceError = nil
            self.lastUpdated = Date()
        } catch {
            handleServiceFailure(error)
        }
    }

    private func startPolling() {
        pollTask?.cancel()
        pollTask = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(nanoseconds: 1_500_000_000)
                if Task.isCancelled { break }
                await self?.pollOnce()
            }
        }
    }

    private func pollOnce() async {
        if polling || busy || installing || savingConfig { return }
        polling = true
        defer { polling = false }
        do {
            let status = try await client.fetchStatus()
            let connections = try await client.fetchConnections()
            self.status = status
            self.activeConnections = connections.active
            self.recentConnections = connections.recent
            if self.config == nil {
                self.config = try? await client.fetchConfig()
            }
            self.serviceError = nil
            self.lastUpdated = Date()
        } catch {
            handleServiceFailure(error)
        }
    }

    private func handleServiceFailure(_ error: Error) {
        let message = friendlyMessage(error)
        if let apiError = error as? APIError {
            switch apiError {
            case .server, .invalidResponse:
                actionError = message
                return
            default:
                break
            }
        }
        serviceError = message
        status = nil
        activeConnections = []
        recentConnections = []
    }

    func start() async {
        guard !busy else { return }
        busy = true
        actionError = nil
        defer { busy = false }
        do {
            status = try await client.start()
            serviceError = nil
            await refreshConnections()
            showMessage("分流已启动", ok: true)
        } catch {
            handleActionError(error)
        }
    }

    func stop() async {
        guard !busy else { return }
        busy = true
        actionError = nil
        defer { busy = false }
        do {
            status = try await client.stop()
            serviceError = nil
            await refreshConnections()
            showMessage("已停止分流，网络恢复系统默认路由", ok: true)
        } catch {
            handleActionError(error)
        }
    }

    func reload() async {
        guard !busy else { return }
        busy = true
        actionError = nil
        defer { busy = false }
        do {
            status = try await client.reload()
            if let cfg = try? await client.fetchConfig() {
                config = cfg
            }
            serviceError = nil
            showMessage("配置已重新加载", ok: true)
        } catch {
            handleActionError(error)
        }
    }

    func refreshConnections() async {
        if let connections = try? await client.fetchConnections() {
            activeConnections = connections.active
            recentConnections = connections.recent
        }
    }

    func updateConfig(_ mutate: (inout AppConfig) -> Void) {
        guard var cfg = config else { return }
        mutate(&cfg)
        config = cfg
        configRevision += 1
        let revision = configRevision
        pendingSave?.cancel()
        pendingSave = Task { [weak self] in
            try? await Task.sleep(nanoseconds: 350_000_000)
            guard !Task.isCancelled else { return }
            await self?.saveConfig(cfg, revision: revision, notify: false)
        }
    }

    func updateConfigNow(_ mutate: (inout AppConfig) -> Void) {
        guard var cfg = config else { return }
        mutate(&cfg)
        config = cfg
        configRevision += 1
        let revision = configRevision
        pendingSave?.cancel()
        Task { [weak self] in
            await self?.saveConfig(cfg, revision: revision, notify: true)
        }
    }

    func replaceConfig(_ cfg: AppConfig) {
        config = cfg
        configRevision += 1
        let revision = configRevision
        pendingSave?.cancel()
        Task { [weak self] in
            await self?.saveConfig(cfg, revision: revision, notify: true)
        }
    }

    private func saveConfig(_ cfg: AppConfig, revision: Int, notify: Bool) async {
        savingConfig = true
        defer { savingConfig = false }
        do {
            let saved = try await client.updateConfig(cfg)
            if revision == configRevision {
                config = saved
            }
            serviceError = nil
            actionError = nil
            if let latest = try? await client.fetchStatus() {
                status = latest
            }
            if notify {
                showMessage("配置已应用", ok: true)
            }
        } catch {
            if revision == configRevision {
                if let authoritative = try? await client.fetchConfig() {
                    config = authoritative
                }
                actionError = friendlyMessage(error)
            }
        }
    }

    func setDefaultInterface(_ name: String) {
        updateConfig { $0.defaultInterface = name }
    }

    func setFallbackInterface(_ name: String) {
        updateConfig { $0.fallbackInterface = name }
    }

    func toggleRule(_ id: String) {
        updateConfig { cfg in
            guard let idx = cfg.rules.firstIndex(where: { $0.id == id }) else { return }
            cfg.rules[idx].enabled.toggle()
        }
    }

    func setRuleInterface(_ id: String, interface name: String) {
        updateConfig { cfg in
            guard let idx = cfg.rules.firstIndex(where: { $0.id == id }) else { return }
            cfg.rules[idx].interface = name
        }
    }

    func removeRule(_ id: String) {
        updateConfig { cfg in
            cfg.rules.removeAll { $0.id == id }
        }
    }

    func addApp(_ url: URL) {
        guard url.pathExtension.lowercased() == "app" else {
            actionError = "请选择 macOS 应用程序（.app）"
            return
        }
        let path = url.standardizedFileURL.path
        let bundleID = Bundle(url: url)?.bundleIdentifier
        guard var cfg = config else { return }
        if cfg.rules.contains(where: {
            $0.app == path || (bundleID != nil && $0.bundleId == bundleID)
        }) {
            actionMessage = "该 App 已有规则"
            return
        }
        let preferred = usableInterfaceChoices.first(where: { $0 != cfg.defaultInterface }) ?? cfg.defaultInterface
        cfg.rules.append(AppRule(app: path, bundleId: bundleID, interface: preferred, enabled: true))
        replaceConfig(cfg)
    }

    func runDoctor() async {
        await refreshDoctor(silent: false)
    }

    func refreshDoctor(silent: Bool) async {
        guard !doctorRequestInFlight else { return }
        doctorRequestInFlight = true
        if !silent {
            loadingDoctor = true
            actionError = nil
        }
        defer {
            doctorRequestInFlight = false
            if !silent {
                loadingDoctor = false
            }
        }
        do {
            doctor = try await client.fetchDoctor()
            serviceError = nil
        } catch {
            if !silent {
                handleActionError(error)
            }
        }
    }

    func loadLogs() async {
        guard !loadingLogs else { return }
        loadingLogs = true
        defer { loadingLogs = false }
        do {
            logs = try await client.fetchLogs(lines: 400)
        } catch {
            actionError = friendlyMessage(error)
        }
    }

    func installService() async {
        guard !installing else { return }
        installing = true
        actionError = nil
        defer { installing = false }
        do {
            try await PrivilegeHelper.installService()
            for _ in 0..<25 {
                try? await Task.sleep(nanoseconds: 300_000_000)
                if let status = try? await client.fetchStatus() {
                    self.status = status
                    self.config = try? await client.fetchConfig()
                    self.serviceError = nil
                    self.showMessage("后台服务已安装并启动", ok: true)
                    return
                }
            }
            serviceError = "后台服务已安装，但控制接口暂未就绪。请查看 /Library/Logs/AppRoute/launchd.err.log"
        } catch {
            if isCancellation(error) {
                actionError = "已取消管理员授权"
            } else {
                serviceError = friendlyMessage(error)
            }
        }
    }

    func uninstallService() async {
        guard !installing else { return }
        installing = true
        actionError = nil
        defer { installing = false }
        do {
            try await PrivilegeHelper.uninstallService()
            status = nil
            config = nil
            activeConnections = []
            recentConnections = []
            serviceError = "后台服务已卸载，系统网络保持默认直连。"
        } catch {
            if isCancellation(error) {
                actionError = "已取消管理员授权"
            } else {
                actionError = friendlyMessage(error)
            }
        }
    }

    func dismissActionError() {
        actionError = nil
    }

    func dismissActionMessage() {
        actionMessage = nil
    }

    func interfaceDisplay(_ name: String) -> String {
        if let info = status?.interfaceList.first(where: { $0.name == name }) {
            let label = info.label
            let suffix = info.up ? "" : " · 不可用"
            if !label.isEmpty && label != name {
                return "\(name) · \(label)\(suffix)"
            }
            return "\(name)\(suffix)"
        }
        if status != nil {
            return "\(name) · 不可用"
        }
        return name
    }

    func interfaceShort(_ name: String) -> String {
        if let info = status?.interfaceList.first(where: { $0.name == name }) {
            if !info.label.isEmpty && info.label != name {
                return "\(name) · \(info.label)"
            }
        }
        return name
    }

    func interfaceDetail(_ name: String) -> String {
        guard let info = status?.interfaceList.first(where: { $0.name == name }) else {
            return status == nil ? "正在读取…" : "不可用（需要已启用、IPv4 和默认网关）"
        }
        var parts: [String] = []
        if let ip = info.ipv4, !ip.isEmpty { parts.append(ip) }
        if let gw = info.gateway, !gw.isEmpty { parts.append("网关 \(gw)") }
        parts.append(info.up ? "已连接" : "未连接")
        if info.isDefault { parts.append("系统默认") }
        return parts.joined(separator: " · ")
    }

    private func showMessage(_ text: String, ok: Bool) {
        messageDismissTask?.cancel()
        if ok {
            actionMessage = text
        } else {
            actionError = text
        }
        messageDismissTask = Task { [weak self] in
            try? await Task.sleep(nanoseconds: 2_800_000_000)
            guard !Task.isCancelled else { return }
            if ok {
                self?.actionMessage = nil
            }
        }
    }

    private func handleActionError(_ error: Error) {
        if let apiError = error as? APIError {
            switch apiError {
            case .notInstalled, .permissionDenied, .serviceUnavailable:
                handleServiceFailure(error)
                return
            case .server, .invalidResponse:
                actionError = friendlyMessage(error)
                return
            }
        }
        actionError = friendlyMessage(error)
    }

    private func friendlyMessage(_ error: Error) -> String {
        if let apiError = error as? APIError {
            return apiError.errorDescription ?? "未知错误"
        }
        return error.localizedDescription
    }

    private func isCancellation(_ error: Error) -> Bool {
        let message = friendlyMessage(error).lowercased()
        return message.contains("cancel") || message.contains("取消") || message.contains("-128")
    }
}
