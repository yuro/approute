import SwiftUI

struct ContentView: View {
    @EnvironmentObject private var state: AppState

    var body: some View {
        NavigationSplitView {
            sidebar
        } detail: {
            VStack(spacing: 0) {
                if let error = state.actionError {
                    NoticeBanner(style: .error, message: error, onDismiss: state.dismissActionError)
                        .padding(.horizontal, 18)
                        .padding(.top, 12)
                }
                if let message = state.actionMessage {
                    NoticeBanner(style: .success, message: message, onDismiss: state.dismissActionMessage)
                        .padding(.horizontal, 18)
                        .padding(.top, 12)
                }
                detailContent
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                Divider()
                bottomBar
            }
        }
        .sheet(isPresented: $state.showingLogs) {
            LogSheet()
                .environmentObject(state)
        }
        .task {
            await state.bootstrap()
        }
    }

    private var sidebar: some View {
        VStack(spacing: 0) {
            List(selection: $state.selectedTab) {
                ForEach(SidebarTab.allCases) { tab in
                    Label(tab.title, systemImage: tab.systemImage)
                        .tag(tab)
                }
            }
            .listStyle(.sidebar)

            Divider()
            HStack(spacing: 8) {
                Circle()
                    .fill(sidebarStatusColor)
                    .frame(width: 8, height: 8)
                VStack(alignment: .leading, spacing: 1) {
                    Text(sidebarStatusTitle)
                        .font(.caption.weight(.medium))
                    Text(state.status.map { "v\($0.version)" } ?? "AppRoute")
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                }
                Spacer()
            }
            .padding(.horizontal, 14)
            .padding(.vertical, 11)
        }
        .navigationSplitViewColumnWidth(min: 172, ideal: 194, max: 224)
    }

    @ViewBuilder
    private var detailContent: some View {
        if !state.isServiceAvailable {
            if state.serviceError == nil {
                VStack(spacing: 12) {
                    ProgressView()
                    Text("正在连接后台服务…")
                        .font(.callout)
                        .foregroundStyle(.secondary)
                }
            } else {
                InstallView(message: state.serviceError)
            }
        } else {
            switch state.selectedTab {
            case .overview:
                OverviewView()
            case .rules:
                RulesView()
            case .connections:
                ConnectionsView()
            case .settings:
                SettingsView()
            case .diagnostics:
                DiagnosticsView()
            }
        }
    }

    private var bottomBar: some View {
        HStack(spacing: 8) {
            if let status = state.status {
                Text(status.configPath)
                    .lineLimit(1)
                    .truncationMode(.middle)
                    .textSelection(.enabled)
                Spacer()
                if let updated = state.lastUpdated {
                    Text("更新于 \(updated.formatted(date: .omitted, time: .standard))")
                }
                Text("·")
                Text("PID \(status.pid)")
            } else {
                Text("尚未连接后台服务")
                Spacer()
            }
        }
        .font(.caption2)
        .foregroundStyle(.secondary)
        .padding(.horizontal, 16)
        .frame(height: 30)
        .background(Color.primary.opacity(0.025))
    }

    private var sidebarStatusColor: Color {
        if state.isRunning { return .green }
        if state.isServiceAvailable { return .secondary }
        return .orange
    }

    private var sidebarStatusTitle: String {
        if state.isRunning { return "分流运行中" }
        if state.isServiceAvailable { return "直连模式" }
        return "服务未连接"
    }
}
