import SwiftUI

private enum ConnectionsScope: String, CaseIterable, Identifiable {
    case active = "活跃"
    case recent = "最近"

    var id: String { rawValue }
}

struct ConnectionsView: View {
    @EnvironmentObject private var state: AppState
    @UIState private var scope: ConnectionsScope = .active
    @UIState private var search = ""

    var body: some View {
        VStack(spacing: 0) {
            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    PageHeader(
                        title: "连接",
                        subtitle: "实时查看每个连接命中的 App、规则和实际出口网卡。"
                    ) {
                        Button {
                            Task { await state.refreshConnections() }
                        } label: {
                            Label("刷新", systemImage: "arrow.clockwise")
                        }
                    }

                    controls

                    Card(padding: 0) {
                        if filtered.isEmpty {
                            EmptyStateView(
                                icon: scope == .active ? "bolt.horizontal.circle" : "clock.arrow.circlepath",
                                title: emptyTitle,
                                message: emptyMessage
                            )
                            .frame(minHeight: 310)
                        } else {
                            table
                        }
                    }
                }
                .padding(24)
            }
        }
    }

    private var controls: some View {
        HStack(spacing: 12) {
            Picker("范围", selection: $scope) {
                ForEach(ConnectionsScope.allCases) { item in
                    Text("\(item.rawValue) (\(item == .active ? state.activeConnections.count : state.recentConnections.count))")
                        .tag(item)
                }
            }
            .labelsHidden()
            .pickerStyle(.segmented)
            .frame(width: 230)

            Spacer()

            HStack(spacing: 6) {
                Image(systemName: "magnifyingglass")
                    .foregroundStyle(.secondary)
                TextField("搜索 App、目标或网卡", text: $search)
                    .textFieldStyle(.plain)
                if !search.isEmpty {
                    Button {
                        search = ""
                    } label: {
                        Image(systemName: "xmark.circle.fill")
                            .foregroundStyle(.secondary)
                    }
                    .buttonStyle(.plain)
                }
            }
            .padding(.horizontal, 9)
            .padding(.vertical, 3)
            .background(Color.primary.opacity(0.04), in: RoundedRectangle(cornerRadius: 7))
            .overlay(
                RoundedRectangle(cornerRadius: 7)
                    .strokeBorder(Color.primary.opacity(0.10), lineWidth: 0.75)
            )
            .frame(width: 250)
        }
    }

    private var table: some View {
        VStack(spacing: 0) {
            HStack(spacing: 12) {
                Text("APP")
                    .frame(width: 175, alignment: .leading)
                Text("目标")
                    .frame(maxWidth: .infinity, alignment: .leading)
                Text("出口")
                    .frame(width: 128, alignment: .leading)
                Text("流量")
                    .frame(width: 112, alignment: .trailing)
                Text("状态")
                    .frame(width: 84, alignment: .leading)
            }
            .font(.caption2.weight(.semibold))
            .foregroundStyle(.secondary)
            .padding(.horizontal, 15)
            .frame(height: 34)
            .background(Color.primary.opacity(0.03))

            Divider()

            LazyVStack(spacing: 0) {
                ForEach(Array(filtered.enumerated()), id: \.element.id) { index, connection in
                    ConnectionRow(connection: connection)
                    if index < filtered.count - 1 {
                        Divider()
                            .padding(.leading, 15)
                    }
                }
            }
        }
    }

    private var filtered: [ConnectionInfo] {
        let source = scope == .active ? state.activeConnections : state.recentConnections
        let query = search.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard !query.isEmpty else { return source }
        return source.filter { connection in
            [
                connection.app,
                connection.appPath ?? "",
                connection.bundleId ?? "",
                connection.destination,
                connection.destIp,
                connection.interface,
                connection.rule ?? "",
                connection.reason ?? "",
                connection.error ?? "",
                connection.status,
                connection.statusLabel
            ].contains { $0.lowercased().contains(query) }
        }
    }

    private var emptyTitle: String {
        if !search.isEmpty { return "没有匹配的连接" }
        return scope == .active ? "暂无活跃连接" : "暂无最近连接"
    }

    private var emptyMessage: String {
        if !search.isEmpty { return "换一个关键词试试。" }
        if scope == .active {
            return state.isRunning
                ? "当 App 建立 TCP 或 UDP 连接时，这里会显示命中的出口。"
                : "分流尚未启动，当前没有连接被 AppRoute 接管。"
        }
        return "连接关闭或失败后会保留在这里，便于排查出口路由。"
    }
}

private struct ConnectionRow: View {
    @EnvironmentObject private var state: AppState
    let connection: ConnectionInfo
    private static let timeParser = ISO8601DateFormatter()

    var body: some View {
        HStack(spacing: 12) {
            HStack(spacing: 8) {
                AppIconView(path: connection.appPath, size: 28)
                VStack(alignment: .leading, spacing: 1) {
                    Text(connection.app.isEmpty ? "未知应用" : connection.app)
                        .font(.callout.weight(.medium))
                        .lineLimit(1)
                    Text("\(connection.proto) · PID \(connection.pid)")
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }
            }
            .frame(width: 175, alignment: .leading)

            VStack(alignment: .leading, spacing: 2) {
                Text(connection.destination)
                    .font(.system(.callout, design: .monospaced))
                    .lineLimit(1)
                    .truncationMode(.middle)
                    .textSelection(.enabled)
                if !connection.note.isEmpty {
                    Text(connection.note)
                        .font(.caption2)
                        .foregroundStyle(connection.error?.isEmpty == false ? .red : .secondary)
                        .lineLimit(1)
                        .truncationMode(.middle)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)

            VStack(alignment: .leading, spacing: 2) {
                Text(connection.interface.isEmpty ? "未分配" : state.interfaceShort(connection.interface))
                    .font(.callout.weight(.medium))
                    .lineLimit(1)
                if let rule = connection.rule, !rule.isEmpty {
                    Text(rule)
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                        .truncationMode(.middle)
                }
            }
            .frame(width: 128, alignment: .leading)

            VStack(alignment: .trailing, spacing: 2) {
                trafficRow(icon: "arrow.up", value: connection.bytesSent)
                trafficRow(icon: "arrow.down", value: connection.bytesReceived)
            }
            .font(.system(size: 11, design: .monospaced))
            .foregroundStyle(.secondary)
            .frame(width: 112, alignment: .trailing)

            VStack(alignment: .leading, spacing: 3) {
                StatusPill(text: connection.statusLabel, color: connection.statusColor)
                Text(shortTime(connection.lastSeen))
                    .font(.system(size: 10, design: .monospaced))
                    .foregroundStyle(.tertiary)
            }
            .frame(width: 84, alignment: .leading)
        }
        .padding(.horizontal, 15)
        .padding(.vertical, 10)
    }

    private func trafficRow(icon: String, value: Int64) -> some View {
        HStack(spacing: 4) {
            Image(systemName: icon)
                .font(.system(size: 8, weight: .semibold))
                .frame(width: 8)
            Spacer(minLength: 0)
            Text(formatBytes(value))
                .monospacedDigit()
        }
    }

    private func formatBytes(_ value: Int64) -> String {
        let units = ["B", "KB", "MB", "GB", "TB"]
        var number = Double(max(0, value))
        var index = 0
        while number >= 1024 && index < units.count - 1 {
            number /= 1024
            index += 1
        }
        if index == 0 { return "\(Int(number)) B" }
        return String(format: "%.1f %@", number, units[index])
    }

    private func shortTime(_ value: String) -> String {
        guard let date = Self.timeParser.date(from: value) else {
            return String(value.suffix(8))
        }
        return date.formatted(date: .omitted, time: .standard)
    }
}
