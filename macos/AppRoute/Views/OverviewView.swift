import SwiftUI

struct OverviewView: View {
    @EnvironmentObject private var state: AppState

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 18) {
                PageHeader(
                    title: "概览",
                    subtitle: "按 App 选择出口网卡；内网、机器人和局域网路由始终直连。"
                ) {
                    HStack(spacing: 8) {
                        Button {
                            Task { await state.refreshAll(loadConfig: false) }
                        } label: {
                            Label("刷新", systemImage: "arrow.clockwise")
                        }
                        Button {
                            state.selectedTab = .diagnostics
                            Task { await state.runDoctor() }
                        } label: {
                            Label("诊断", systemImage: "waveform.path.ecg")
                        }
                    }
                    .disabled(state.busy)
                }

                heroCard

                ForEach(state.status?.warningList ?? [], id: \.self) { warning in
                    NoticeBanner(style: .warning, message: warning)
                }

                HStack(alignment: .top, spacing: 14) {
                    interfaceCard(
                        title: "默认出口",
                        caption: "未命中规则的 App",
                        name: state.config?.defaultInterface ?? state.status?.defaultInterface ?? "—"
                    )
                    interfaceCard(
                        title: "回退出口",
                        caption: "目标网卡不可用时",
                        name: state.config?.fallbackInterface ?? state.status?.fallbackInterface ?? "—"
                    )
                }

                HStack(alignment: .top, spacing: 14) {
                    rulesCard
                    dnsCard
                }
            }
            .padding(24)
        }
    }

    private var heroCard: some View {
        Card(padding: 20) {
            VStack(alignment: .leading, spacing: 18) {
                HStack(alignment: .center, spacing: 14) {
                    ZStack {
                        Circle()
                            .fill((state.isRunning ? Color.green : Color.secondary).opacity(0.13))
                            .frame(width: 48, height: 48)
                        Image(systemName: state.isRunning ? "arrow.triangle.branch" : "shield")
                            .font(.system(size: 20, weight: .semibold))
                            .foregroundStyle(state.isRunning ? .green : .secondary)
                    }

                    VStack(alignment: .leading, spacing: 4) {
                        HStack(spacing: 8) {
                            Text(state.isRunning ? "按 App 分流运行中" : "直连模式")
                                .font(.title2.weight(.semibold))
                            StatusPill(
                                text: state.isRunning ? "已接管" : "未接管",
                                color: state.isRunning ? .green : .secondary
                            )
                        }
                        Text(state.isRunning
                             ? "流量进入本机 utun，按 App 规则绑定网卡后直连目标；不会经过代理协议或节点。"
                             : "当前所有流量保持系统默认网络。启动后才会创建 TUN 和 0/1、128/1 分流路由。")
                            .font(.callout)
                            .foregroundStyle(.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }

                    Spacer(minLength: 16)

                    Button {
                        Task {
                            if state.isRunning {
                                await state.stop()
                            } else {
                                await state.start()
                            }
                        }
                    } label: {
                        HStack(spacing: 7) {
                            if state.busy {
                                ProgressView()
                                    .controlSize(.small)
                            } else {
                                Image(systemName: state.isRunning ? "stop.fill" : "play.fill")
                            }
                            Text(state.isRunning ? "停止分流" : "启动分流")
                        }
                        .frame(minWidth: 102)
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(state.isRunning ? .orange : .accentColor)
                    .controlSize(.large)
                    .disabled(state.busy)
                }

                HStack(spacing: 10) {
                    MetricTile(
                        label: "默认出口",
                        value: state.config?.defaultInterface ?? state.status?.defaultInterface ?? "—",
                        detail: state.interfaceShort(state.config?.defaultInterface ?? ""),
                        icon: "arrow.up.right"
                    )
                    MetricTile(
                        label: "活跃连接",
                        value: "\(state.activeConnections.count)",
                        detail: "最近 \(state.recentConnections.count) 条",
                        icon: "arrow.left.arrow.right"
                    )
                    MetricTile(
                        label: "运行时间",
                        value: uptimeText,
                        detail: state.isRunning ? "TUN \(state.status?.tunName ?? "—")" : "尚未创建 TUN",
                        icon: "clock"
                    )
                    MetricTile(
                        label: "DNS 分流",
                        value: dnsSummaryValue,
                        detail: dnsSummaryDetail,
                        icon: "globe"
                    )
                }
            }
        }
    }

    private func interfaceCard(title: String, caption: String, name: String) -> some View {
        let info = state.status?.interfaceList.first(where: { $0.name == name })
        let up = info?.up ?? false
        return Card {
            VStack(alignment: .leading, spacing: 12) {
                HStack(alignment: .firstTextBaseline) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(title)
                            .font(.headline)
                        Text(caption)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                    Spacer()
                    if info?.isDefault == true {
                        StatusPill(text: "系统默认路由", color: .blue)
                    }
                }

                HStack(spacing: 11) {
                    Image(systemName: interfaceIcon(name: name, label: info?.label ?? ""))
                        .font(.system(size: 17, weight: .medium))
                        .frame(width: 38, height: 38)
                        .background(Color.accentColor.opacity(0.10), in: RoundedRectangle(cornerRadius: 9))
                        .foregroundStyle(Color.accentColor)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(state.interfaceShort(name))
                            .font(.system(size: 16, weight: .semibold))
                        Text(state.interfaceDetail(name))
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .lineLimit(2)
                    }
                    Spacer(minLength: 8)
                    StatusPill(text: up ? "可用" : "不可用", color: up ? .green : .orange)
                }
            }
        }
    }

    private var rulesCard: some View {
        let rules = state.config?.rules ?? []
        return Card {
            VStack(alignment: .leading, spacing: 12) {
                HStack(alignment: .top) {
                    SectionLabel(title: "App 规则", subtitle: "先匹配的启用规则生效")
                    Spacer()
                    Button("管理规则") {
                        state.selectedTab = .rules
                    }
                    .buttonStyle(.link)
                }

                if rules.isEmpty {
                    Text("尚未配置 App 规则，所有应用都会走默认出口。")
                        .font(.callout)
                        .foregroundStyle(.secondary)
                        .padding(.vertical, 8)
                } else {
                    VStack(spacing: 0) {
                        ForEach(Array(rules.prefix(5))) { rule in
                            HStack(spacing: 9) {
                                AppIconView(path: rule.app, size: 25)
                                VStack(alignment: .leading, spacing: 1) {
                                    Text(rule.displayName)
                                        .font(.callout.weight(.medium))
                                        .lineLimit(1)
                                    Text(rule.app.isEmpty ? (rule.bundleId ?? "Bundle ID") : rule.app)
                                        .font(.caption2)
                                        .foregroundStyle(.secondary)
                                        .lineLimit(1)
                                        .truncationMode(.middle)
                                }
                                Spacer()
                                StatusPill(text: rule.interface, color: rule.enabled ? .blue : .secondary)
                                if !rule.enabled {
                                    Text("已停用")
                                        .font(.caption2)
                                        .foregroundStyle(.secondary)
                                }
                            }
                            .padding(.vertical, 7)
                            if rule.id != rules.prefix(5).last?.id {
                                Divider()
                            }
                        }
                    }
                    if rules.count > 5 {
                        Text("另有 \(rules.count - 5) 条规则")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                }
            }
        }
    }

    private var dnsCard: some View {
        let dns = state.config?.dns
        return Card {
            VStack(alignment: .leading, spacing: 12) {
                HStack(alignment: .top) {
                    SectionLabel(title: "DNS 分流", subtitle: "仅配置的后缀绕开有线 fake-IP")
                    Spacer()
                    Button("设置") {
                        state.selectedTab = .settings
                    }
                    .buttonStyle(.link)
                }

                if dns?.enabled == true, let dns {
                    HStack(spacing: 9) {
                        Image(systemName: "globe")
                            .foregroundStyle(Color.accentColor)
                        Text("\(dns.interface) → \(dns.upstream)")
                            .font(.system(.callout, design: .monospaced))
                            .lineLimit(1)
                            .truncationMode(.middle)
                    }
                    HStack(spacing: 8) {
                        StatusPill(text: "\(dns.suffixes.count) 个后缀", color: .teal)
                        StatusPill(text: dns.listen, color: .secondary)
                    }
                    Text("通过 /etc/resolver 只接管这些域名的解析；系统 DNS 和网络服务顺序不变。")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                } else {
                    Label("DNS 分流已关闭", systemImage: "globe")
                        .font(.callout)
                        .foregroundStyle(.secondary)
                    Text("所有域名继续使用系统默认 DNS。")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            }
        }
    }

    private var uptimeText: String {
        guard state.isRunning, let seconds = state.status?.uptimeSeconds else { return "—" }
        if seconds < 60 { return "\(seconds) 秒" }
        let minutes = seconds / 60
        if minutes < 60 { return "\(minutes) 分钟" }
        let hours = minutes / 60
        return "\(hours) 小时 \((minutes % 60)) 分"
    }

    private var dnsSummaryValue: String {
        guard let dns = state.config?.dns, dns.enabled else { return "关闭" }
        return dns.interface
    }

    private var dnsSummaryDetail: String {
        guard let dns = state.config?.dns, dns.enabled else { return "已关闭" }
        if state.isRunning {
            return state.status?.dnsListen ?? "未监听"
        }
        return "启动后监听"
    }

    private func interfaceIcon(name: String, label: String) -> String {
        let normalized = label.lowercased()
        if normalized.contains("wi-fi") || normalized.contains("wifi") || normalized.contains("airport") {
            return "wifi"
        }
        if normalized.contains("ethernet") || normalized.contains("lan") || normalized.contains("usb") {
            return "cable.connector"
        }
        return name == "en0" ? "wifi" : "cable.connector"
    }
}
