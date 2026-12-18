# AppRoute

AppRoute 是一个免费、开源的 macOS 菜单栏工具：**按 App 选择本机出口网卡，做直连分流**。它的目标不是做代理客户端，而是补上 Surge 里“某 App 走 Wi-Fi、其他 App 走有线”这一类简单能力。

当前默认配置针对双出口布局：

- 默认出口：`en9`（有线 AX88179B，内网/机器人/现有翻墙网关）
- 回退出口：`en0`（Wi-Fi，纯公网）
- `Lark.app`（Bundle ID `com.electron.lark`）→ `en0`
- 内网和局域网路由保持直连，不改系统默认路由
- 飞书/Lark 相关域名通过 `/etc/resolver` 交给绑定 `en0` 的 DNS，并将跨域 CNAME 链压平，绕开有线网关返回的 `198.18.x.x` fake-IP

> 说明：菜单栏 App 里退出界面不会停止后台分流。要恢复系统默认网络，请点“停止分流”，或运行 `approute stop`。

## 为什么单独写一个

常见开源方案大多以代理节点、订阅和规则集为中心（例如 Mihomo/Clash、sing-box 等），而这里需要的是：

- 流量直接经物理网卡发出，不经过代理协议、节点或 MITM
- 只按 App 绑定出口，默认走系统原有有线网络
- 不接管局域网和机器人网段
- 菜单栏交互简单，有连接列表、规则编辑、诊断和日志
- 免费、本地运行、可直接审阅代码

Apple 的 NetworkExtension 按 App 分流需要开发者账号、签名和系统扩展授权；本项目改为 `root daemon + 本机 utun + gVisor 用户态协议栈`，不依赖 Apple 付费分发能力，也不需要系统级代理配置。

## 架构

```text
SwiftUI 菜单栏 App
    │  仅本机回环 HTTP + Bearer token
    ▼
approuted（root LaunchDaemon）
    │
    ├── utun：0.0.0.0/1 + 128.0.0.0/1 指向本机 TUN
    ├── gVisor：IPv4 TCP/UDP 用户态协议栈
    ├── libproc：按五元组查 PID / App / Bundle ID
    ├── 规则引擎：App 路径或 Bundle ID → 出口网卡
    ├── 绑定网卡拨号：IP_BOUND_IF / IPV6_BOUND_IF + 接口作用域默认路由
    └── DNS：/etc/resolver → 127.0.0.1:15353 → en0 上游 DNS + CNAME 压平
```

工作流程：

1. 为参与分流的物理出口补充接口作用域默认路由，使 daemon 自己用 `IP_BOUND_IF` 发起出站连接时，不会被随后添加的 `0/1`、`128.0.0.0/1` TUN 路由抢走。
2. 创建 `utun`，添加 `0.0.0.0/1` 和 `128.0.0.0/1` 两条路由。它们是两条比 `0.0.0.0/0` 更具体的路由，因此不替换系统默认路由；更具体的 `192.168.0.0/16`、`172.16.0.0/12` 等内网路由仍直连。
3. 添加 TUN 路由后立即通过每个启用出口做一次绑定拨号自检；自检失败会自动回滚 TUN 路由、作用域路由和 resolver，避免把网络留坏。
4. App 发出的 IPv4 流量进入 TUN，由 gVisor 接管 TCP/UDP。
5. 新连接根据源端口和远端五元组查询 PID，再映射到 App 路径 / Bundle ID。
6. 规则命中后用 `IP_BOUND_IF` 绑定目标网卡直连目标；未命中走默认出口，网卡不可用时回退。
7. 对配置的域名后缀写入带 `# AppRoute managed` 标记的 `/etc/resolver/<suffix>`，只让这些域名走独立 DNS 查询；其他域名继续使用系统 DNS。
8. 本机 DNS 转发会对 A/AAAA 等查询压平 CNAME 链，避免 macOS mDNSResponder 对跨域 CNAME 目标回落到有线 DNS，从而拿到 `198.18.x.x` fake-IP。
9. 有线网关返回的 `198.18.0.0/15` fake-IP 强制走默认出口（当前为有线），不会错误地发往 Wi-Fi。

安全边界：

- 控制 API 只监听 `127.0.0.1`，校验 Host/Origin，并要求 `root:admin` 可读的 Bearer token。
- 不修改系统 DNS、网络服务顺序、系统默认路由、ToDesk 或其他 VPN 的路由。
- 卸载和正常停止只删除属于本进程 TUN 的 `0/1`、`128.0/1` 路由、本进程添加的接口作用域默认路由，以及包含 `# AppRoute managed` 标记的 resolver 文件。
- 启动前发现其他 `0/1` 或 `128/1` 分流路由时会拒绝覆盖。
- 崩溃恢复会清理上一次遗留的 AppRoute 路由和 resolver 文件。
- 使用标准 macOS 管理员授权弹窗安装；应用本身不保存你的管理员密码。

## 构建

环境要求：

- macOS（当前已在 macOS 27 / Apple Silicon 上构建验证）
- Swift 命令行工具（Command Line Tools 即可）
- Go 1.27+；本项目在 `.tools/go` 提供了本地工具链时会自动使用

构建：

```sh
cd /Volumes/extra/code/approute
./scripts/build.sh
```

产物在 `dist/`：

- `dist/AppRoute.app`：菜单栏应用，已内嵌 CLI/daemon，ad-hoc 签名
- `dist/approute`：命令行工具
- `dist/approuted`：后台 daemon

> macOS 27 SDK 把 `@State` 声明为外部宏，但 Command Line Tools 没有附带 `SwiftUIMacros` 插件。代码用 `@UIState` 指向底层的 `State` 属性包装器以支持纯 CLT 构建；有完整 Xcode 时同样可以编译。

## 安装与首次启动

### 方式 A：通过菜单栏 App（推荐）

1. 打开 `dist/AppRoute.app`。
2. 点击“安装并启动后台服务”，在 macOS 管理员授权弹窗中输入密码。
3. 安装完成后，应用会连接后台服务。
4. **安装完成后不会自动接管流量**（`auto_start=false`），需要点击“启动分流”。

安装会写入：

- `/Library/Application Support/AppRoute/approuted`
- `/Library/Application Support/AppRoute/config.json`
- `/Library/Application Support/AppRoute/token`
- `/Library/LaunchDaemons/com.approute.daemon.plist`
- `/usr/local/bin/approute`
- `/Applications/AppRoute.app`
- `/Library/Logs/AppRoute/daemon.log`

### 方式 B：终端安装

```sh
cd /Volumes/extra/code/approute
sudo ./scripts/install.sh
```

脚本会先以当前普通用户身份构建，再请求管理员权限安装。启动分流：

```sh
approute start
approute doctor
```

停止分流并恢复：

```sh
approute stop
```

> 首次以 root 启动 TUN 属于需要在真机授权的步骤。建议安装后先运行 `approute doctor`，确认“后台权限”“TUN 设备”“IPv4 路由”“局域网直连”“飞书 DNS 解析”均为 OK。

## 使用

### 菜单栏 App

- **概览**：查看运行状态、默认/回退网卡、活跃连接、运行时间和 DNS 分流状态
- **App 规则**：拖入 `.app` 或点击选择，出口列表只展示已启用、有 IPv4 和默认网关的可用网卡
- **连接**：查看活跃/最近连接、命中的 App、出口、发送/接收字节和失败原因
- **设置**：默认/回退网卡、AutoStart、DNS 分流、DNS 后缀、TUN 高级参数
- **诊断**：运行完整网络检查，查看运行日志

设置页中，出口选择和规则改动会自动保存并热更新；TUN 和 DNS 网络参数（监听地址、上游、TUN 地址、MTU）修改后点击“应用网络参数”。如果分流正在运行且需要重启引擎，保存失败会自动回滚到上一版配置。

### 命令行

```sh
approute status
approute start
approute stop
approute reload
approute connections
approute doctor
approute logs --lines 200
approute config
approute config set-default en9
approute config set-fallback en0
approute config rule-add /Applications/Lark.app en0
approute config rule-remove /Applications/Lark.app
approute config dns-add feishu.cn
approute config dns-remove feishu.cn
```

`status`、`connections`、`doctor` 支持 `--json`。

## 默认 DNS 后缀

默认包含飞书/Lark 及其依赖的域名后缀：

```text
feishu.cn
feishu.net
feishucdn.com
feishuapp.com
feishuusercontent.com
larksuite.com
larkoffice.com
larkcloud.com
bytednsdoc.com
bytedance.net
snssdk.com
pstatp.com
byteimg.com
zijieapi.com
```

这些后缀只影响 DNS 解析路径，不代表这些 App 的流量都会走 Wi-Fi；流量出口仍按 App 规则决定。如果发现其他字节系 App 的 DNS 受到影响，可以在设置页或 CLI 中删除不需要的后缀。

默认上游 DNS 是当前 Wi-Fi 使用的 `211.136.192.6`。换 Wi-Fi 或网络环境变化后，可在设置页改成其他可达的公网 DNS（例如 `223.5.5.5`）。

## 已验证与未验证

已在当前机器完成：

- Go 单元测试：规则匹配、fake-IP 强制默认出口、路由解析/冲突检测、配置校验、本地 DNS 转发、真实 libproc 查 PID、gVisor TCP/UDP 端到端转发
- 非 root 临时 daemon：CLI 状态/连接/配置增删/日志/鉴权（401/403/200）/配置错误回滚
- 菜单栏 App：主窗口、规则开关、DNS 后缀增删、设置错误回滚、诊断页、日志窗口、深浅色外观实际启动验证
- 网卡绑定探测：`en9` 与 `en0` 都能独立建立出站连接；`en0` 上游 DNS 查询 `www.feishu.cn` 返回真实 IP
- root 真机分流：创建 `utun8`、添加 `0/1` 与 `128.0/1` 路由、`en9` 接口作用域默认路由、启动自检
- 真实流量：飞书/DNS 解析返回真实 IP；Lark 新连接走 `en0`，百度和其他 App 走 `en9`；停止后路由与 `/etc/resolver` 清理干净
- `approute doctor` 全项通过；自定义 DNS 端口 `127.0.0.1:15353` 可被 mDNSResponder 正常加载
- 跨域 CNAME（`feishu.cn`、`larksuite.com`、`bytedance.net`）压平后，系统解析器不再回落到有线 fake-IP

尚未验证：

- LaunchDaemon 在整机重启后的自动恢复流程
- 其他 TUN/VPN 软件同时运行时的真实冲突回滚链路

## 已知限制

- **IPv4 only**：当前只接管 IPv4。当前网络没有全局 IPv6 时影响不大；如果 Wi-Fi 有 IPv6 且 App 优先走 IPv6，它不会被 AppRoute 分流。
- **不做代理、聚合或加速协议**：这是按 App 的出口路由选择，不做多链路带宽叠加、去程/回程加速、DoH/DoT、MITM 或节点转发。飞书走 Wi-Fi 省去有线网关的 fake-IP/代理绕路，但不会把两条物理链路捆绑成一条。
- **不要与本机其他 TUN 分流同时启用以相同 `0/1`、`128/1` 路由的代理客户端叠加**；AppRoute 会检测并拒绝冲突。也建议在运行 AppRoute 时关闭本机其他全局 TUN 代理，避免双层接管。
- **fake-IP 规则按当前布局编写**：`198.18.0.0/15` 固定发回默认出口，默认设计假设有线是直连/翻墙网关。若改换网关结构，需要调整代码中的策略。
- **旧连接不会迁移**：启动分流前已经建立的 App 连接、或 App 自己缓存的旧 fake-IP，可能继续走有线；重启对应 App 后会重新解析并命中新规则。
- **未做公证**：本地构建使用 ad-hoc 签名，只适合本机使用。分发给其他人需要 Developer ID 签名与 Apple 公证（需要付费开发者账号）。
- **后台常驻**：AppRoute 需要 root LaunchDaemon 来创建 TUN；退出菜单栏界面不会停止 daemon，需用“停止分流”或卸载脚本。

## 故障排查

```sh
approute doctor
approute logs --lines 200
```

常见问题：

- **“创建 TUN 需要管理员权限”**：后台服务没有安装，或当前不是以 root LaunchDaemon 运行。
- **“检测到其他 VPN/TUN 路由”**：先关闭其他使用 `0/1`、`128/1` 分流路由的本机 TUN 工具。
- **飞书没有走 Wi-Fi**：检查 `approute connections` 中 Lark 连接的“出口”列；确认规则启用且 Bundle ID 是 `com.electron.lark`。如果仍有旧的 `198.18.x.x` 连接，退出并重新打开 Lark。
- **飞书 DNS 仍拿到 198.18**：检查设置页 DNS 分流是否开启，运行 `approute doctor` 看“飞书 DNS 解析”和 Wi-Fi 上游 DNS。
- **控制令牌无法读取**：确认当前用户在 macOS `admin` 组，再重新安装后台服务。
- **App 界面未连接后台**：先确认 `approute status` 能返回；如果服务没启动，打开 App 点击“安装并启动后台服务”。

## 卸载与恢复

停止分流：

```sh
approute stop
```

卸载后台服务（保留配置和日志）：

```sh
sudo ./scripts/uninstall.sh
```

同时删除应用 / 配置与日志：

```sh
sudo ./scripts/uninstall.sh --remove-app --purge
```

卸载会停止 daemon、删除 AppRoute 自己的 LaunchDaemon、CLI 和 AppRoute 管理的路由/resolver 文件，系统恢复原有默认网络。

## 目录结构

```text
cmd/approute/        CLI
cmd/approuted/       后台 daemon
internal/api/        回环控制 API 与令牌鉴权
internal/config/     配置保存、规范化、校验
internal/dnsserver/  本地 DNS 转发（绑定指定网卡）
internal/engine/     TUN 协议栈、TCP/UDP 转发、状态、诊断
internal/install/    LaunchDaemon、CLI、App 安装/卸载
internal/netutil/    网卡、路由、resolver、状态文件
internal/proc/       libproc 五元组 → PID / App
internal/rules/      App 规则与回退决策
internal/tun/        macOS utun 封装
macos/AppRoute/      SwiftUI 菜单栏应用
scripts/             构建、图标、安装、卸载脚本
```

## License

MIT。第三方依赖声明见 `THIRD_PARTY_NOTICES.md`。
