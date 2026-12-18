import AppKit
import SwiftUI

struct LogSheet: View {
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    @UIState private var autoRefresh = true

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 10) {
                Text("运行日志")
                    .font(.headline)
                Spacer()
                Toggle("自动刷新", isOn: $autoRefresh)
                    .toggleStyle(.switch)
                    .controlSize(.small)
                Button("复制全部") {
                    NSPasteboard.general.clearContents()
                    NSPasteboard.general.setString(state.logs.joined(separator: "\n"), forType: .string)
                }
                .disabled(state.logs.isEmpty)
                Button("刷新") {
                    Task { await state.loadLogs() }
                }
                .disabled(state.loadingLogs)
                Button("关闭") {
                    dismiss()
                }
                .keyboardShortcut(.cancelAction)
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 12)

            Divider()

            if state.logs.isEmpty {
                EmptyStateView(
                    icon: "doc.text.magnifyingglass",
                    title: "暂无日志",
                    message: state.loadingLogs ? "正在读取…" : "后台服务暂时没有可显示的日志。"
                )
            } else {
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 2) {
                        ForEach(Array(state.logs.enumerated()), id: \.offset) { _, line in
                            Text(line)
                                .font(.system(size: 11.5, design: .monospaced))
                                .foregroundStyle(logColor(for: line))
                                .textSelection(.enabled)
                                .frame(maxWidth: .infinity, alignment: .leading)
                        }
                    }
                    .padding(14)
                }
                .background(Color(nsColor: .textBackgroundColor))
            }
        }
        .frame(minWidth: 760, minHeight: 500)
        .task(id: autoRefresh) {
            await state.loadLogs()
            guard autoRefresh else { return }
            while !Task.isCancelled {
                try? await Task.sleep(nanoseconds: 2_500_000_000)
                if Task.isCancelled { break }
                await state.loadLogs()
            }
        }
    }

    private func logColor(for line: String) -> Color {
        if line.contains("[ERROR]") { return .red }
        if line.contains("[WARN]") { return .orange }
        return .primary
    }
}
