import AppKit
import SwiftUI
import UniformTypeIdentifiers

struct RulesView: View {
    @EnvironmentObject private var state: AppState
    @UIState private var isDropTargeted = false

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 18) {
                PageHeader(
                    title: "App 规则",
                    subtitle: "把指定 App 固定到 Wi-Fi 或其他出口；未命中的流量走默认出口。"
                ) {
                    Button {
                        chooseApp()
                    } label: {
                        Label("添加 App…", systemImage: "plus")
                    }
                    .buttonStyle(.borderedProminent)
                }

                dropZone

                Card(padding: 0) {
                    VStack(spacing: 0) {
                        if let rules = state.config?.rules, !rules.isEmpty {
                            ForEach(Array(rules.enumerated()), id: \.element.id) { index, rule in
                                RuleRow(rule: rule)
                                if index < rules.count - 1 {
                                    Divider()
                                        .padding(.leading, 58)
                                }
                            }
                        } else {
                            EmptyStateView(
                                icon: "plus.app",
                                title: "还没有 App 规则",
                                message: "把 Lark.app 等应用拖到上方，或点击“添加 App…”选择应用。"
                            )
                            .frame(minHeight: 250)
                        }
                    }
                }

                Card {
                    HStack(alignment: .top, spacing: 10) {
                        Image(systemName: "info.circle")
                            .foregroundStyle(.secondary)
                        Text("规则按列表顺序匹配。App 路径和 Bundle ID 同时保存；Bundle ID 可以让 Lark 的 Helper 等子进程继承同一出口。修改后自动保存，运行中会立即热更新。")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
            .padding(24)
        }
    }

    private var dropZone: some View {
        HStack(spacing: 13) {
            Image(systemName: "app.dashed")
                .font(.system(size: 22, weight: .medium))
                .foregroundStyle(isDropTargeted ? Color.accentColor : .secondary)
                .frame(width: 42, height: 42)
                .background(
                    (isDropTargeted ? Color.accentColor : Color.primary).opacity(0.07),
                    in: RoundedRectangle(cornerRadius: 10)
                )

            VStack(alignment: .leading, spacing: 2) {
                Text(isDropTargeted ? "松开即可添加规则" : "把 macOS App 拖到这里")
                    .font(.callout.weight(.medium))
                Text("仅支持 .app 应用包；不会移动或修改应用本身。")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }

            Spacer()

            Button("选择 App…") {
                chooseApp()
            }
            .frame(minWidth: 96)
        }
        .padding(14)
        .background(
            RoundedRectangle(cornerRadius: 12, style: .continuous)
                .fill(isDropTargeted ? Color.accentColor.opacity(0.06) : Color(nsColor: .controlBackgroundColor))
        )
        .overlay(
            RoundedRectangle(cornerRadius: 12, style: .continuous)
                .strokeBorder(
                    isDropTargeted ? Color.accentColor : Color.primary.opacity(0.18),
                    style: StrokeStyle(lineWidth: isDropTargeted ? 1.5 : 1, dash: [6, 4])
                )
        )
        .onDrop(of: [UTType.fileURL], isTargeted: $isDropTargeted) { providers in
            guard let provider = providers.first else { return false }
            provider.loadDataRepresentation(forTypeIdentifier: UTType.fileURL.identifier) { data, _ in
                guard let data, let url = URL(dataRepresentation: data, relativeTo: nil) else { return }
                Task { @MainActor in
                    state.addApp(url)
                }
            }
            return true
        }
    }

    private func chooseApp() {
        let panel = NSOpenPanel()
        panel.title = "选择要分流的 App"
        panel.message = "选择一个 macOS 应用程序（.app）"
        panel.prompt = "添加"
        panel.allowedContentTypes = [.applicationBundle]
        panel.canChooseFiles = true
        panel.canChooseDirectories = false
        panel.allowsMultipleSelection = false
        panel.treatsFilePackagesAsDirectories = false
        if panel.runModal() == .OK, let url = panel.url {
            state.addApp(url)
        }
    }
}

private struct RuleRow: View {
    @EnvironmentObject private var state: AppState
    let rule: AppRule

    var body: some View {
        HStack(spacing: 11) {
            AppIconView(path: rule.app, size: 32)

            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 6) {
                    Text(rule.displayName)
                        .font(.callout.weight(.medium))
                        .lineLimit(1)
                    if !rule.app.isEmpty && !FileManager.default.fileExists(atPath: rule.app) {
                        StatusPill(text: "路径未找到", color: .orange)
                    }
                }
                Text(ruleDetail)
                    .font(.caption2)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                    .truncationMode(.middle)
                    .textSelection(.enabled)
            }

            Spacer(minLength: 12)

            Picker(
                "出口网卡",
                selection: Binding(
                    get: { rule.interface },
                    set: { newValue in
                        if newValue != rule.interface {
                            state.setRuleInterface(rule.id, interface: newValue)
                        }
                    }
                )
            ) {
                ForEach(state.interfaceChoices, id: \.self) { name in
                    Text(state.interfaceDisplay(name)).tag(name)
                }
            }
            .labelsHidden()
            .pickerStyle(.menu)
            .frame(width: 190, alignment: .trailing)

            Toggle(
                "启用",
                isOn: Binding(
                    get: { rule.enabled },
                    set: { newValue in
                        if newValue != rule.enabled {
                            state.toggleRule(rule.id)
                        }
                    }
                )
            )
            .labelsHidden()
            .toggleStyle(.switch)
            .controlSize(.small)
            .frame(width: 42)

            Button(role: .destructive) {
                state.removeRule(rule.id)
            } label: {
                Image(systemName: "trash")
                    .frame(width: 24, height: 24)
            }
            .buttonStyle(.borderless)
            .foregroundStyle(.secondary)
            .frame(width: 28, height: 28)
            .help("删除规则")
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 12)
        .opacity(rule.enabled ? 1 : 0.62)
    }

    private var ruleDetail: String {
        var parts: [String] = []
        if !rule.app.isEmpty {
            parts.append(rule.app)
        }
        if let bundleId = rule.bundleId, !bundleId.isEmpty {
            parts.append(bundleId)
        }
        return parts.isEmpty ? "仅匹配 Bundle ID" : parts.joined(separator: " · ")
    }
}
