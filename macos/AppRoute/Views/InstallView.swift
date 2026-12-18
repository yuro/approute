import SwiftUI

struct InstallView: View {
    @EnvironmentObject private var state: AppState
    let message: String?

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 20) {
                HStack(spacing: 16) {
                    ZStack {
                        RoundedRectangle(cornerRadius: 18, style: .continuous)
                            .fill(
                                LinearGradient(
                                    colors: [Color.accentColor, Color.teal],
                                    startPoint: .topLeading,
                                    endPoint: .bottomTrailing
                                )
                            )
                        Image(systemName: "arrow.triangle.branch")
                            .font(.system(size: 32, weight: .semibold))
                            .foregroundStyle(.white)
                    }
                    .frame(width: 70, height: 70)

                    VStack(alignment: .leading, spacing: 5) {
                        Text("连接 AppRoute 后台服务")
                            .font(.system(size: 24, weight: .semibold, design: .rounded))
                        Text("一次安装，之后由菜单栏常驻；只有点击“启动分流”才会接管流量。")
                            .font(.callout)
                            .foregroundStyle(.secondary)
                    }
                }

                if let message, !message.isEmpty {
                    NoticeBanner(style: .warning, message: message)
                }

                Card {
                    VStack(alignment: .leading, spacing: 14) {
                        SectionLabel(title: "安装会做什么")
                        InstallFeatureRow(
                            icon: "lock.shield",
                            title: "注册 root LaunchDaemon",
                            detail: "仅创建本机 utun 设备、维护 AppRoute 自己的路由和 /etc/resolver 文件。"
                        )
                        InstallFeatureRow(
                            icon: "network",
                            title: "不修改系统 DNS 与网络服务顺序",
                            detail: "默认出口仍是系统原路由；停止分流会删除 AppRoute 添加的 0/1、128/1 路由。"
                        )
                        InstallFeatureRow(
                            icon: "app.badge.checkmark",
                            title: "内置命令行与诊断",
                            detail: "同时安装 /usr/local/bin/approute，可用 approute doctor 检查真实出口。"
                        )
                    }
                }

                HStack(spacing: 12) {
                    Button {
                        Task { await state.installService() }
                    } label: {
                        HStack(spacing: 8) {
                            if state.installing {
                                ProgressView()
                                    .controlSize(.small)
                            }
                            Text(state.installing ? "等待管理员授权并安装…" : "安装并启动后台服务")
                        }
                        .frame(minWidth: 190)
                    }
                    .buttonStyle(.borderedProminent)
                    .controlSize(.large)
                    .disabled(state.installing)

                    Button("重新连接") {
                        Task { await state.refreshAll(loadConfig: true) }
                    }
                    .controlSize(.large)
                    .disabled(state.installing)
                }

                Text("安装时会弹出 macOS 标准管理员授权窗口。也可以在终端运行 sudo ./scripts/install.sh。")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
            .padding(28)
            .frame(maxWidth: 760, alignment: .leading)
        }
    }
}

private struct InstallFeatureRow: View {
    let icon: String
    let title: String
    let detail: String

    var body: some View {
        HStack(alignment: .top, spacing: 11) {
            Image(systemName: icon)
                .font(.system(size: 14, weight: .medium))
                .foregroundStyle(Color.accentColor)
                .frame(width: 24, height: 24)
                .background(Color.accentColor.opacity(0.10), in: RoundedRectangle(cornerRadius: 6))
            VStack(alignment: .leading, spacing: 2) {
                Text(title)
                    .font(.callout.weight(.medium))
                Text(detail)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }
}
