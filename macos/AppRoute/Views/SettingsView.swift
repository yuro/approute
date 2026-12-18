import AppKit
import SwiftUI

struct SettingsView: View {
    @EnvironmentObject private var state: AppState

    @UIState private var dnsListenDraft = ""
    @UIState private var dnsUpstreamDraft = ""
    @UIState private var tunAddressDraft = ""
    @UIState private var tunMTUDraft = 1500
    @UIState private var networkDirty = false
    @UIState private var newSuffix = ""
    @UIState private var suffixError: String?

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 18) {
                PageHeader(
                    title: "设置",
                    subtitle: "出口选择与规则热更新；TUN、DNS 网络参数在点击“应用”后切换。"
                ) {
                    HStack(spacing: 8) {
                        if state.savingConfig {
                            ProgressView()
                                .controlSize(.small)
                        }
                        Button {
                            Task { await state.reload() }
                        } label: {
                            Label("重新加载", systemImage: "arrow.clockwise")
                        }
                        .disabled(state.busy)
                    }
                }

                if let cfg = state.config {
                    routingCard(cfg)
                    dnsCard(cfg)
                    tunCard
                    configFilesCard(cfg)
                } else {
                    ProgressView("正在读取配置…")
                        .frame(maxWidth: .infinity, minHeight: 260)
                }
            }
            .padding(24)
        }
        .onAppear {
            loadNetworkDrafts(from: state.config)
        }
        .onChange(of: state.config) { _, newValue in
            if !networkDirty {
                loadNetworkDrafts(from: newValue)
            }
        }
    }

    private func routingCard(_ cfg: AppConfig) -> some View {
        Card {
            VStack(alignment: .leading, spacing: 16) {
                SectionLabel(title: "出口策略", subtitle: "默认出口承接所有未命中规则的 App")

                SettingRow(
                    title: "默认出口",
                    subtitle: "当前 \(state.interfaceDetail(cfg.defaultInterface))"
                ) {
                    interfacePicker(selection: binding(\.defaultInterface, fallback: cfg.defaultInterface))
                }

                Divider()

                SettingRow(
                    title: "回退出口",
                    subtitle: "默认或规则网卡断开时自动切换；当前 \(state.interfaceDetail(cfg.fallbackInterface))"
                ) {
                    interfacePicker(selection: binding(\.fallbackInterface, fallback: cfg.fallbackInterface))
                }

                Divider()

                SettingRow(
                    title: "随后台服务自动启动",
                    subtitle: "开机或 daemon 重启后自动创建 TUN 并启动分流"
                ) {
                    Toggle("", isOn: binding(\.autoStart, fallback: cfg.autoStart))
                        .labelsHidden()
                        .toggleStyle(.switch)
                }
            }
        }
    }

    private func dnsCard(_ cfg: AppConfig) -> some View {
        Card {
            VStack(alignment: .leading, spacing: 16) {
                HStack(alignment: .center, spacing: 12) {
                    SectionLabel(
                        title: "DNS 分流",
                        subtitle: "只把指定后缀交给独立 DNS，避免拿到有线网关的 198.18 fake-IP"
                    )
                    Spacer()
                    Toggle("", isOn: binding(\.dns.enabled, fallback: cfg.dns.enabled))
                        .labelsHidden()
                        .toggleStyle(.switch)
                }

                VStack(alignment: .leading, spacing: 16) {
                    SettingRow(
                        title: "查询出口网卡",
                        subtitle: "上游 DNS 查询会通过 IP_BOUND_IF 绑定到这张网卡"
                    ) {
                        interfacePicker(selection: binding(\.dns.interface, fallback: cfg.dns.interface))
                    }

                    Divider()

                    SettingRow(
                        title: "本地监听地址",
                        subtitle: "写入 /etc/resolver 的 127.0.0.1 端口；修改后需应用"
                    ) {
                        TextField("127.0.0.1:15353", text: draftBinding($dnsListenDraft))
                            .textFieldStyle(.roundedBorder)
                            .font(.system(.callout, design: .monospaced))
                            .frame(width: 190)
                    }

                    Divider()

                    SettingRow(
                        title: "Wi-Fi 上游 DNS",
                        subtitle: "建议填写公网 DNS 的 IP，例如 211.136.192.6 或 223.5.5.5"
                    ) {
                        TextField("223.5.5.5", text: draftBinding($dnsUpstreamDraft))
                            .textFieldStyle(.roundedBorder)
                            .font(.system(.callout, design: .monospaced))
                            .frame(width: 190)
                    }

                    Divider()

                    VStack(alignment: .leading, spacing: 10) {
                        SectionLabel(
                            title: "按后缀分流",
                            subtitle: "只有这些域名走上面的独立 DNS；系统 DNS 设置保持不变"
                        )

                        if cfg.dns.suffixes.isEmpty {
                            Text("尚未配置 DNS 后缀。")
                                .font(.callout)
                                .foregroundStyle(.secondary)
                        } else {
                            LazyVGrid(
                                columns: [GridItem(.adaptive(minimum: 155), spacing: 8)],
                                alignment: .leading,
                                spacing: 8
                            ) {
                                ForEach(cfg.dns.suffixes, id: \.self) { suffix in
                                    HStack(spacing: 6) {
                                        Text(suffix)
                                            .font(.system(.caption, design: .monospaced))
                                            .lineLimit(1)
                                        Spacer(minLength: 2)
                                        Button {
                                            removeSuffix(suffix)
                                        } label: {
                                            Image(systemName: "xmark")
                                                .font(.system(size: 9, weight: .bold))
                                        }
                                        .buttonStyle(.plain)
                                        .foregroundStyle(.secondary)
                                        .help("删除 \(suffix)")
                                    }
                                    .padding(.horizontal, 9)
                                    .padding(.vertical, 6)
                                    .background(Color.primary.opacity(0.045), in: RoundedRectangle(cornerRadius: 7))
                                    .overlay(
                                        RoundedRectangle(cornerRadius: 7)
                                            .strokeBorder(Color.primary.opacity(0.08), lineWidth: 0.75)
                                    )
                                }
                            }
                        }

                        HStack(spacing: 8) {
                            TextField("添加后缀，例如 feishu.cn", text: $newSuffix)
                                .textFieldStyle(.roundedBorder)
                                .font(.system(.callout, design: .monospaced))
                                .onSubmit(addSuffix)
                                .frame(maxWidth: 280)
                            Button("添加") {
                                addSuffix()
                            }
                            .disabled(newSuffix.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                        }

                        if let suffixError {
                            InlineErrorText(text: suffixError)
                        }
                    }
                }
                .opacity(cfg.dns.enabled ? 1 : 0.55)
                .disabled(!cfg.dns.enabled)
            }
        }
    }

    private var tunCard: some View {
        Card {
            VStack(alignment: .leading, spacing: 16) {
                HStack(alignment: .center) {
                    SectionLabel(
                        title: "TUN 高级参数",
                        subtitle: "仅在确有冲突时修改；应用时若分流正在运行会自动重启引擎"
                    )
                    Spacer()
                    if networkDirty {
                        StatusPill(text: "有未应用修改", color: .orange)
                    }
                }

                SettingRow(
                    title: "TUN 地址",
                    subtitle: "本机点对点 IPv4 地址，默认 10.255.0.1"
                ) {
                    TextField("10.255.0.1", text: draftBinding($tunAddressDraft))
                        .textFieldStyle(.roundedBorder)
                        .font(.system(.callout, design: .monospaced))
                        .frame(width: 190)
                }

                Divider()

                SettingRow(
                    title: "MTU",
                    subtitle: "允许范围 1280–9000；当前推荐 1500"
                ) {
                    Stepper(value: draftBinding($tunMTUDraft), in: 1280...9000, step: 10) {
                        Text("\(tunMTUDraft)")
                            .font(.system(.callout, design: .monospaced))
                            .monospacedDigit()
                            .frame(width: 56, alignment: .trailing)
                    }
                    .frame(width: 130, alignment: .trailing)
                }

                HStack {
                    Spacer()
                    Button("应用网络参数") {
                        applyNetworkDrafts()
                    }
                    .buttonStyle(.borderedProminent)
                    .disabled(!networkDirty || state.savingConfig)
                }
            }
        }
    }

    private func configFilesCard(_ cfg: AppConfig) -> some View {
        Card {
            VStack(alignment: .leading, spacing: 12) {
                SectionLabel(title: "本机文件", subtitle: "配置与令牌由 root daemon 管理")
                HStack(spacing: 8) {
                    Image(systemName: "doc.text")
                        .foregroundStyle(.secondary)
                    Text(state.status?.configPath ?? "—")
                        .font(.system(.caption, design: .monospaced))
                        .lineLimit(1)
                        .truncationMode(.middle)
                        .textSelection(.enabled)
                    Spacer()
                    Button("在 Finder 中显示") {
                        if let path = state.status?.configPath {
                            NSWorkspace.shared.activateFileViewerSelecting([URL(fileURLWithPath: path)])
                        }
                    }
                }
                Text("当前 DNS 后缀 \(cfg.dns.suffixes.count) 个；App 规则 \(cfg.rules.count) 条。修改会写入 config.json，失败会自动恢复上一版。")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
        }
    }

    private func interfacePicker(selection: Binding<String>) -> some View {
        Picker("网卡", selection: selection) {
            ForEach(state.interfaceChoices, id: \.self) { name in
                Text(state.interfaceDisplay(name)).tag(name)
            }
        }
        .labelsHidden()
        .pickerStyle(.menu)
        .frame(width: 190, alignment: .trailing)
    }

    private func binding<T>(
        _ keyPath: WritableKeyPath<AppConfig, T>,
        fallback: T
    ) -> Binding<T> {
        Binding(
            get: { state.config?[keyPath: keyPath] ?? fallback },
            set: { value in
                state.updateConfig { cfg in
                    cfg[keyPath: keyPath] = value
                }
            }
        )
    }

    private func draftBinding(_ source: Binding<String>) -> Binding<String> {
        Binding(
            get: { source.wrappedValue },
            set: { value in
                networkDirty = true
                source.wrappedValue = value
            }
        )
    }

    private func draftBinding(_ source: Binding<Int>) -> Binding<Int> {
        Binding(
            get: { source.wrappedValue },
            set: { value in
                networkDirty = true
                source.wrappedValue = value
            }
        )
    }

    private func loadNetworkDrafts(from cfg: AppConfig?) {
        guard let cfg else { return }
        dnsListenDraft = cfg.dns.listen
        dnsUpstreamDraft = cfg.dns.upstream
        tunAddressDraft = cfg.tunAddress
        tunMTUDraft = cfg.tunMtu
    }

    private func applyNetworkDrafts() {
        guard let current = state.config else { return }
        var updated = current
        updated.dns.listen = dnsListenDraft.trimmingCharacters(in: .whitespacesAndNewlines)
        updated.dns.upstream = dnsUpstreamDraft.trimmingCharacters(in: .whitespacesAndNewlines)
        updated.tunAddress = tunAddressDraft.trimmingCharacters(in: .whitespacesAndNewlines)
        updated.tunMtu = tunMTUDraft
        networkDirty = false
        state.replaceConfig(updated)
    }

    private func addSuffix() {
        let normalized = newSuffix
            .trimmingCharacters(in: .whitespacesAndNewlines)
            .lowercased()
            .trimmingCharacters(in: CharacterSet(charactersIn: "."))
        guard !normalized.isEmpty else { return }
        guard !normalized.contains(".."),
              !normalized.contains("/"),
              !normalized.contains(" "),
              !normalized.contains("\t") else {
            suffixError = "域名后缀格式无效"
            return
        }
        if state.config?.dns.suffixes.contains(normalized) == true {
            suffixError = "该后缀已经存在"
            return
        }
        suffixError = nil
        state.updateConfig { cfg in
            cfg.dns.suffixes.append(normalized)
        }
        newSuffix = ""
    }

    private func removeSuffix(_ suffix: String) {
        state.updateConfig { cfg in
            cfg.dns.suffixes.removeAll { $0 == suffix }
        }
    }
}

private struct SettingRow<Control: View>: View {
    let title: String
    let subtitle: String
    @ViewBuilder var control: () -> Control

    var body: some View {
        HStack(alignment: .center, spacing: 20) {
            VStack(alignment: .leading, spacing: 3) {
                Text(title)
                    .font(.callout.weight(.medium))
                Text(subtitle)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 16)
            control()
                .frame(width: 190, alignment: .trailing)
        }
    }
}
