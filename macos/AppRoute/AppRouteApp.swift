import AppKit
import SwiftUI

@main
struct AppRouteApp: App {
    @StateObject private var state = AppState()

    var body: some Scene {
        Window("AppRoute", id: "main") {
            ContentView()
                .environmentObject(state)
                .frame(minWidth: 980, minHeight: 650)
        }
        .defaultSize(width: 1080, height: 720)
        .windowResizability(.contentMinSize)
        .commands {
            CommandGroup(replacing: .newItem) {}
            CommandMenu("分流") {
                Button(state.isRunning ? "停止分流" : "启动分流") {
                    Task {
                        if state.isRunning {
                            await state.stop()
                        } else {
                            await state.start()
                        }
                    }
                }
                .keyboardShortcut("r", modifiers: [.command, .shift])
                .disabled(!state.isServiceAvailable || state.busy)

                Button("重新加载配置") {
                    Task { await state.reload() }
                }
                .keyboardShortcut("l", modifiers: [.command, .shift])
                .disabled(!state.isServiceAvailable || state.busy)

                Divider()

                Button("运行网络诊断") {
                    state.selectedTab = .diagnostics
                    Task { await state.runDoctor() }
                }
                .disabled(!state.isServiceAvailable)
            }
        }

        MenuBarExtra {
            MenuBarContent()
                .environmentObject(state)
        } label: {
            Image(systemName: "arrow.triangle.branch")
                .help(state.isRunning ? "AppRoute · 分流运行中" : "AppRoute · 未接管流量")
        }
        .menuBarExtraStyle(.menu)
    }
}

struct MenuBarContent: View {
    @EnvironmentObject private var state: AppState
    @Environment(\.openWindow) private var openWindow

    var body: some View {
        Group {
            if state.isRunning {
                Label("分流运行中", systemImage: "checkmark.circle.fill")
                Text("默认 \(state.status?.defaultInterface ?? "—") · 活跃连接 \(state.activeConnections.count)")
            } else if state.isServiceAvailable {
                Label("直连模式（未接管流量）", systemImage: "circle")
            } else {
                Label("后台服务未连接", systemImage: "exclamationmark.triangle")
            }
        }
        .font(.caption)
        .foregroundStyle(.secondary)

        Divider()

        if !state.isServiceAvailable {
            Button("安装并启动后台服务…") {
                Task { await state.installService() }
            }
            .disabled(state.installing)
        } else if state.isRunning {
            Button("停止分流并恢复默认网络") {
                Task { await state.stop() }
            }
            .disabled(state.busy)
        } else {
            Button("启动按 App 分流") {
                Task { await state.start() }
            }
            .disabled(state.busy)
        }

        Button("重新加载配置") {
            Task { await state.reload() }
        }
        .disabled(!state.isServiceAvailable || state.busy)

        Divider()

        Button("打开控制面板") {
            showMainWindow()
        }
        .keyboardShortcut("o", modifiers: [.command])

        Button("退出菜单栏 App（后台继续运行）") {
            NSApp.terminate(nil)
        }
        .keyboardShortcut("q", modifiers: [.command])
    }

    private func showMainWindow() {
        NSApp.activate(ignoringOtherApps: true)
        if let window = NSApp.windows.first(where: { $0.canBecomeMain && $0.title.contains("AppRoute") }) {
            window.makeKeyAndOrderFront(nil)
            return
        }
        openWindow(id: "main")
    }
}
