import SwiftUI

struct DiagnosticsView: View {
    @EnvironmentObject private var state: AppState

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 18) {
                PageHeader(
                    title: "诊断",
                    subtitle: "检查 TUN、出口网卡、局域网直连、DNS 分流和真实网卡绑定连通性。"
                ) {
                    HStack(spacing: 8) {
                        Button {
                            Task {
                                await state.loadLogs()
                                state.showingLogs = true
                            }
                        } label: {
                            Label("查看日志", systemImage: "doc.text")
                        }
                        Button {
                            Task { await state.runDoctor() }
                        } label: {
                            HStack(spacing: 6) {
                                if state.loadingDoctor {
                                    ProgressView()
                                        .controlSize(.small)
                                } else {
                                    Image(systemName: "stethoscope")
                                }
                                Text("重新诊断")
                            }
                        }
                        .buttonStyle(.borderedProminent)
                        .disabled(state.loadingDoctor)
                    }
                }

                if let doctor = state.doctor {
                    summaryCard(doctor)
                    checksCard(doctor)
                } else if state.loadingDoctor {
                    Card {
                        HStack(spacing: 10) {
                            ProgressView()
                            Text("正在检查网络与路由…")
                                .foregroundStyle(.secondary)
                        }
                        .frame(maxWidth: .infinity, minHeight: 100)
                    }
                } else {
                    Card {
                        VStack(alignment: .leading, spacing: 10) {
                            Text("尚未运行诊断")
                                .font(.headline)
                            Text("点击右上角“重新诊断”检查当前网络状态。")
                                .font(.callout)
                                .foregroundStyle(.secondary)
                        }
                    }
                }

                environmentCard
            }
            .padding(24)
        }
        .task(id: state.status?.running) {
            await state.refreshDoctor(silent: state.doctor != nil)
            while !Task.isCancelled {
                try? await Task.sleep(nanoseconds: 6_000_000_000)
                if Task.isCancelled { break }
                await state.refreshDoctor(silent: true)
            }
        }
    }

    private func summaryCard(_ doctor: DoctorResult) -> some View {
        let failures = doctor.checks.filter { !$0.ok && $0.severity != "warning" }.count
        let warnings = doctor.checks.filter { !$0.ok && $0.severity == "warning" }.count
        let accent: Color = failures > 0 ? .red : (warnings > 0 ? .orange : .green)
        let title: String
        if failures > 0 {
            title = "发现 \(failures) 个错误项"
        } else if warnings > 0 {
            title = "基本正常，有 \(warnings) 个警告"
        } else {
            title = "诊断通过"
        }

        return Card(padding: 20) {
            HStack(spacing: 14) {
                ZStack {
                    Circle()
                        .fill(accent.opacity(0.13))
                        .frame(width: 48, height: 48)
                    Image(systemName: failures > 0 ? "xmark.octagon.fill" : (warnings > 0 ? "exclamationmark.triangle.fill" : "checkmark.shield.fill"))
                        .font(.system(size: 21, weight: .semibold))
                        .foregroundStyle(accent)
                }
                VStack(alignment: .leading, spacing: 4) {
                    Text(title)
                        .font(.title3.weight(.semibold))
                    Text("共 \(doctor.checks.count) 项检查 · 更新于 \(formattedTime(doctor.generatedAt))")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                Spacer()
                StatusPill(text: doctor.ok ? "可运行" : "需处理", color: doctor.ok ? .green : .red)
            }
        }
    }

    private func checksCard(_ doctor: DoctorResult) -> some View {
        Card(padding: 0) {
            VStack(spacing: 0) {
                ForEach(Array(doctor.checks.enumerated()), id: \.offset) { index, check in
                    HStack(alignment: .top, spacing: 11) {
                        Image(systemName: checkIcon(check))
                            .font(.system(size: 14, weight: .semibold))
                            .foregroundStyle(checkColor(check))
                            .frame(width: 20, height: 20)

                        VStack(alignment: .leading, spacing: 3) {
                            HStack(spacing: 8) {
                                Text(check.name)
                                    .font(.callout.weight(.medium))
                                StatusPill(text: checkLabel(check), color: checkColor(check))
                            }
                            Text(check.detail)
                                .font(.caption)
                                .foregroundStyle(.secondary)
                                .fixedSize(horizontal: false, vertical: true)
                                .textSelection(.enabled)
                        }
                        Spacer(minLength: 0)
                    }
                    .padding(.horizontal, 16)
                    .padding(.vertical, 12)
                    if index < doctor.checks.count - 1 {
                        Divider()
                            .padding(.leading, 47)
                    }
                }
            }
        }
    }

    private var environmentCard: some View {
        Card {
            VStack(alignment: .leading, spacing: 12) {
                SectionLabel(title: "运行环境", subtitle: "AppRoute 只管理自己的 TUN、split-default 路由和 resolver 文件")
                HStack(spacing: 10) {
                    MetricTile(
                        label: "版本",
                        value: state.status?.version ?? "—",
                        detail: state.isRunning ? "运行中" : "直连模式",
                        icon: "shippingbox"
                    )
                    MetricTile(
                        label: "控制接口",
                        value: state.status?.controlAddr ?? "—",
                        detail: "仅回环 + Bearer token",
                        icon: "lock"
                    )
                    MetricTile(
                        label: "TUN",
                        value: state.status?.tunName ?? "未创建",
                        detail: state.status?.startedAt.map { "启动于 \(formattedTime($0))" } ?? "启动后创建",
                        icon: "network"
                    )
                }
                Text("配置：\(state.status?.configPath ?? "—")")
                    .font(.system(.caption, design: .monospaced))
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                    .truncationMode(.middle)
                    .textSelection(.enabled)
            }
        }
    }

    private func checkIcon(_ check: DoctorCheck) -> String {
        if check.ok {
            return check.severity == "info" ? "info.circle.fill" : "checkmark.circle.fill"
        }
        return check.severity == "warning" ? "exclamationmark.triangle.fill" : "xmark.octagon.fill"
    }

    private func checkColor(_ check: DoctorCheck) -> Color {
        if check.ok {
            return check.severity == "info" ? .blue : .green
        }
        return check.severity == "warning" ? .orange : .red
    }

    private func checkLabel(_ check: DoctorCheck) -> String {
        if check.ok {
            return check.severity == "info" ? "INFO" : "OK"
        }
        return check.severity == "warning" ? "WARN" : "FAIL"
    }

    private func formattedTime(_ raw: String) -> String {
        guard let date = ISO8601DateFormatter().date(from: raw) else { return raw }
        if Calendar.current.isDateInToday(date) {
            return "今天 \(date.formatted(date: .omitted, time: .standard))"
        }
        return date.formatted(date: .abbreviated, time: .standard)
    }
}
