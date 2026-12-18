package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"approute/internal/config"
	"approute/internal/install"
	"approute/internal/model"
)

type apiClient struct {
	base  string
	token string
	http  *http.Client
}

func newAPIClient() (*apiClient, error) {
	addr := os.Getenv("APPROUTE_CONTROL_ADDR")
	if addr == "" {
		addr = model.DefaultControlAddr
	}
	base := addr
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		base = "http://" + base
	}
	paths := config.ResolvePaths()
	tokenBytes, err := os.ReadFile(paths.TokenPath)
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			return nil, fmt.Errorf("读取控制令牌被拒绝: %s（当前用户需在 admin 组）", paths.TokenPath)
		}
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("尚未安装后台服务（未找到 %s），请先运行 approute install", paths.TokenPath)
		}
		return nil, err
	}
	token := strings.TrimSpace(string(tokenBytes))
	if token == "" {
		return nil, fmt.Errorf("控制令牌文件为空: %s", paths.TokenPath)
	}
	return &apiClient{
		base:  strings.TrimRight(base, "/"),
		token: token,
		http:  &http.Client{Timeout: 60 * time.Second},
	}, nil
}

func (c *apiClient) do(method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("无法连接 AppRoute 后台服务 %s: %w", c.base, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(data, &e) == nil && e.Error != "" {
			return errors.New(e.Error)
		}
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return err
		}
	}
	return nil
}

func main() {
	if len(os.Args) < 2 {
		usage()
		return
	}
	var err error
	switch os.Args[1] {
	case "help", "-h", "--help":
		usage()
	case "version", "--version":
		fmt.Printf("AppRoute %s\n", model.Version)
	case "status":
		err = cmdStatus(os.Args[2:])
	case "start":
		err = cmdAction("start", "正在启动分流…", os.Args[2:])
	case "stop":
		err = cmdAction("stop", "正在停止分流并恢复系统默认网络…", os.Args[2:])
	case "reload":
		err = cmdAction("reload", "正在重新加载配置…", os.Args[2:])
	case "connections", "conns":
		err = cmdConnections(os.Args[2:])
	case "doctor":
		err = cmdDoctor(os.Args[2:])
	case "logs":
		err = cmdLogs(os.Args[2:])
	case "config":
		err = cmdConfig(os.Args[2:])
	case "install":
		err = cmdInstall(os.Args[2:])
	case "uninstall":
		err = cmdUninstall(os.Args[2:])
	default:
		fmt.Fprintf(os.Stderr, "未知命令: %s\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "错误:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Print(`AppRoute - 按 App 选择 macOS 出口网卡的轻量直连分流工具

用法:
  approute status [--json]                 查看运行状态
  approute start [--json]                  启动分流
  approute stop                            停止分流并恢复默认直连
  approute reload                          重新加载配置
  approute connections [--limit N] [--json] 查看活跃与最近连接
  approute doctor [--json]                 网络与 DNS 诊断
  approute logs [--lines N]                查看 daemon 日志
  approute config                          输出当前配置 JSON
  approute config set-default <网卡>       设置默认出口（例如 en9）
  approute config set-fallback <网卡>      设置回退出口（例如 en0）
  approute config rule-add <App> <网卡>    添加 App 规则（例如 /Applications/Lark.app en0）
  approute config rule-remove <App>        删除 App 规则
  approute config dns-add <域名后缀>       添加 DNS 分流后缀
  approute config dns-remove <域名后缀>    删除 DNS 分流后缀
  approute install [--app 路径]            安装后台服务（需要 sudo）
  approute uninstall [--remove-app] [--purge] 卸载后台服务（需要 sudo）
  approute version                         输出版本

环境变量:
  APPROUTE_CONTROL_ADDR  默认 127.0.0.1:52731
  APPROUTE_CONFIG_DIR    开发时覆盖配置目录
  APPROUTE_TOKEN_PATH    开发时覆盖控制令牌路径
`)
}

func cmdStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "输出 JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	c, err := newAPIClient()
	if err != nil {
		return err
	}
	var st model.Status
	if err := c.do(http.MethodGet, "/api/status", nil, &st); err != nil {
		return err
	}
	if *asJSON {
		return printJSON(st)
	}
	printStatus(st)
	return nil
}

func cmdAction(action, progress string, args []string) error {
	fs := flag.NewFlagSet(action, flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "输出 JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	c, err := newAPIClient()
	if err != nil {
		return err
	}
	var st model.Status
	if err := c.do(http.MethodPost, "/api/"+action, nil, &st); err != nil {
		return err
	}
	if *asJSON {
		return printJSON(st)
	}
	if !*asJSON {
		_ = progress
		printStatus(st)
	}
	return nil
}

func printStatus(st model.Status) {
	label := "未运行"
	switch {
	case st.Running:
		label = "运行中"
	case st.State == "error":
		label = "错误"
	}
	fmt.Printf("AppRoute %s · %s\n", st.Version, label)
	if st.TUNName != "" {
		fmt.Printf("  TUN 设备: %s", st.TUNName)
		if st.StartedAt != "" {
			fmt.Printf("  已运行: %s", formatDuration(time.Duration(st.UptimeSeconds)*time.Second))
		}
		fmt.Println()
	}
	fmt.Printf("  默认出口: %s  回退出口: %s\n", ifaceSummary(st, st.DefaultInterface), ifaceSummary(st, st.FallbackInterface))
	fmt.Printf("  活跃连接: %d   PID: %d\n", st.Connections, st.PID)
	if st.DNSListen != "" {
		fmt.Printf("  DNS 分流监听: %s\n", st.DNSListen)
	}
	if st.Error != "" {
		fmt.Printf("  错误: %s\n", st.Error)
	}
	for _, w := range st.Warnings {
		fmt.Printf("  提示: %s\n", w)
	}
}

func ifaceSummary(st model.Status, name string) string {
	for _, iface := range st.Interfaces {
		if iface.Name == name {
			label := iface.Label
			if label == "" || label == name {
				label = "未知网卡"
			}
			state := "UP"
			if !iface.Up {
				state = "DOWN"
			}
			if iface.IPv4 != "" {
				return fmt.Sprintf("%s (%s, %s, %s)", name, label, iface.IPv4, state)
			}
			return fmt.Sprintf("%s (%s, %s)", name, label, state)
		}
	}
	return name + " (未找到)"
}

func cmdConnections(args []string) error {
	fs := flag.NewFlagSet("connections", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "输出 JSON")
	limit := fs.Int("limit", 50, "最近连接显示条数")
	if err := fs.Parse(args); err != nil {
		return err
	}
	c, err := newAPIClient()
	if err != nil {
		return err
	}
	var resp model.ConnectionsResponse
	if err := c.do(http.MethodGet, "/api/connections", nil, &resp); err != nil {
		return err
	}
	if *asJSON {
		return printJSON(resp)
	}
	fmt.Printf("活跃连接 (%d)\n", len(resp.Active))
	if len(resp.Active) == 0 {
		fmt.Println("  （无）")
	} else {
		printConnectionTable(resp.Active)
	}
	fmt.Println()
	recent := resp.Recent
	if *limit >= 0 && len(recent) > *limit {
		recent = recent[:*limit]
	}
	fmt.Printf("最近连接 (%d)\n", len(recent))
	if len(recent) == 0 {
		fmt.Println("  （无）")
	} else {
		printConnectionTable(recent)
	}
	return nil
}

func printConnectionTable(items []model.Connection) {
	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "  APP\t协议\t目标\t出口\t发送/接收\t状态\t说明")
	for _, c := range items {
		app := c.App
		if app == "" {
			app = "未知应用"
		}
		note := c.Error
		if note == "" {
			note = c.Reason
		}
		if note == "" {
			note = c.Rule
		}
		fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\t%s / %s\t%s\t%s\n",
			app, c.Proto, c.Destination, c.Interface,
			formatBytes(c.BytesSent), formatBytes(c.BytesReceived), c.Status, note)
	}
	_ = tw.Flush()
}

func cmdDoctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "输出 JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	c, err := newAPIClient()
	if err != nil {
		return err
	}
	var res model.DoctorResult
	if err := c.do(http.MethodGet, "/api/doctor", nil, &res); err != nil {
		return err
	}
	if *asJSON {
		if err := printJSON(res); err != nil {
			return err
		}
	} else {
		fmt.Printf("AppRoute 诊断 · %s\n", res.GeneratedAt)
		for _, c := range res.Checks {
			mark := "OK"
			if !c.OK {
				if c.Severity == "warning" {
					mark = "WARN"
				} else {
					mark = "FAIL"
				}
			} else if c.Severity == "info" {
				mark = "INFO"
			}
			fmt.Printf("  [%-4s] %-16s %s\n", mark, c.Name, c.Detail)
		}
	}
	if !res.OK {
		return errors.New("诊断发现错误项")
	}
	return nil
}

func cmdLogs(args []string) error {
	fs := flag.NewFlagSet("logs", flag.ContinueOnError)
	lines := fs.Int("lines", 200, "显示最近行数")
	if err := fs.Parse(args); err != nil {
		return err
	}
	c, err := newAPIClient()
	if err != nil {
		return err
	}
	var res struct {
		Lines []string `json:"lines"`
	}
	if err := c.do(http.MethodGet, "/api/logs?lines="+strconv.Itoa(*lines), nil, &res); err != nil {
		return err
	}
	for _, line := range res.Lines {
		fmt.Println(line)
	}
	return nil
}

func cmdConfig(args []string) error {
	c, err := newAPIClient()
	if err != nil {
		return err
	}
	if len(args) == 0 {
		var cfg model.Config
		if err := c.do(http.MethodGet, "/api/config", nil, &cfg); err != nil {
			return err
		}
		return printJSON(cfg)
	}
	switch args[0] {
	case "set-default":
		if len(args) != 2 {
			return errors.New("用法: approute config set-default <网卡>")
		}
		return mutateConfig(c, func(cfg *model.Config) error {
			cfg.DefaultInterface = args[1]
			return nil
		})
	case "set-fallback":
		if len(args) != 2 {
			return errors.New("用法: approute config set-fallback <网卡>")
		}
		return mutateConfig(c, func(cfg *model.Config) error {
			cfg.FallbackInterface = args[1]
			return nil
		})
	case "rule-add":
		if len(args) < 3 {
			return errors.New("用法: approute config rule-add <App路径或BundleID> <网卡>")
		}
		app, iface := args[1], args[2]
		return mutateConfig(c, func(cfg *model.Config) error {
			rule := model.Rule{App: app, Interface: iface, Enabled: true}
			if !strings.HasSuffix(app, ".app") && !strings.HasPrefix(app, "/") {
				rule.App = ""
				rule.BundleID = app
			}
			for _, existing := range cfg.Rules {
				if (rule.App != "" && existing.App == rule.App) || (rule.BundleID != "" && existing.BundleID == rule.BundleID) {
					return errors.New("规则已存在: " + app)
				}
			}
			cfg.Rules = append(cfg.Rules, rule)
			return nil
		})
	case "rule-remove":
		if len(args) != 2 {
			return errors.New("用法: approute config rule-remove <App路径或BundleID>")
		}
		target := args[1]
		return mutateConfig(c, func(cfg *model.Config) error {
			out := cfg.Rules[:0]
			removed := false
			for _, r := range cfg.Rules {
				if r.App == target || r.BundleID == target {
					removed = true
					continue
				}
				out = append(out, r)
			}
			cfg.Rules = out
			if !removed {
				return errors.New("未找到规则: " + target)
			}
			return nil
		})
	case "dns-add":
		if len(args) != 2 {
			return errors.New("用法: approute config dns-add <域名后缀>")
		}
		suffix := strings.ToLower(strings.Trim(strings.TrimSpace(args[1]), "."))
		return mutateConfig(c, func(cfg *model.Config) error {
			for _, s := range cfg.DNS.Suffixes {
				if s == suffix {
					return errors.New("DNS 后缀已存在: " + suffix)
				}
			}
			cfg.DNS.Suffixes = append(cfg.DNS.Suffixes, suffix)
			return nil
		})
	case "dns-remove":
		if len(args) != 2 {
			return errors.New("用法: approute config dns-remove <域名后缀>")
		}
		suffix := strings.ToLower(strings.Trim(strings.TrimSpace(args[1]), "."))
		return mutateConfig(c, func(cfg *model.Config) error {
			out := cfg.DNS.Suffixes[:0]
			removed := false
			for _, s := range cfg.DNS.Suffixes {
				if s == suffix {
					removed = true
					continue
				}
				out = append(out, s)
			}
			cfg.DNS.Suffixes = out
			if !removed {
				return errors.New("DNS 后缀不存在: " + suffix)
			}
			return nil
		})
	default:
		return fmt.Errorf("未知 config 子命令: %s", args[0])
	}
}

func mutateConfig(c *apiClient, fn func(*model.Config) error) error {
	var cfg model.Config
	if err := c.do(http.MethodGet, "/api/config", nil, &cfg); err != nil {
		return err
	}
	if err := fn(&cfg); err != nil {
		return err
	}
	var saved model.Config
	if err := c.do(http.MethodPut, "/api/config", cfg, &saved); err != nil {
		return err
	}
	return printJSON(saved)
}

func cmdInstall(args []string) error {
	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	app := fs.String("app", "", "AppRoute.app 路径")
	daemon := fs.String("daemon", "", "approuted 二进制路径")
	if err := fs.Parse(args); err != nil {
		return err
	}
	exe, _ := os.Executable()
	exe, _ = filepath.EvalSymlinks(exe)
	exeDir := filepath.Dir(exe)
	daemonPath := *daemon
	if daemonPath == "" {
		candidate := filepath.Join(exeDir, "approuted")
		if _, err := os.Stat(candidate); err == nil {
			daemonPath = candidate
		} else if _, err := os.Stat(install.DaemonBinaryPath); err == nil {
			daemonPath = install.DaemonBinaryPath
		}
	}
	appPath := *app
	if appPath == "" {
		for _, candidate := range []string{
			filepath.Join(exeDir, "AppRoute.app"),
			filepath.Join(exeDir, "..", "..", ".."),
		} {
			if strings.HasSuffix(candidate, ".app") || strings.HasSuffix(candidate, "/AppRoute.app") {
				if info, err := os.Stat(candidate); err == nil && info.IsDir() {
					if abs, err := filepath.Abs(candidate); err == nil {
						appPath = abs
					}
					break
				}
			}
		}
		if appPath == "" {
			if _, err := os.Stat(install.AppBundlePath); err == nil {
				appPath = install.AppBundlePath
			}
		}
	}
	if err := install.Install(install.Options{AppBundle: appPath, DaemonBinary: daemonPath}); err != nil {
		return err
	}
	fmt.Println("AppRoute 后台服务已安装并启动。")
	fmt.Printf("  daemon: %s\n  CLI: %s\n", install.DaemonBinaryPath, install.CLIBinaryPath)
	if appPath != "" {
		fmt.Printf("  App: %s\n", install.AppBundlePath)
	}
	fmt.Println("默认尚未接管流量；打开菜单栏 AppRoute 或运行 `approute start` 开始分流。")
	return nil
}

func cmdUninstall(args []string) error {
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	removeApp := fs.Bool("remove-app", false, "同时删除 /Applications/AppRoute.app")
	purge := fs.Bool("purge", false, "同时删除配置、令牌和日志")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := install.Uninstall(install.Options{RemoveApp: *removeApp, Purge: *purge}); err != nil {
		return err
	}
	fmt.Println("AppRoute 后台服务已停止并卸载，网络已恢复系统默认状态。")
	if !*purge {
		fmt.Printf("已保留配置与日志: %s, %s（加 --purge 可彻底删除）\n", install.InstallDir, install.LogDir)
	}
	if !*removeApp {
		fmt.Printf("已保留应用: %s（加 --remove-app 可删除）\n", install.AppBundlePath)
	}
	return nil
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func formatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%dB", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f%cB", float64(n)/float64(div), "KMGTPE"[exp])
}

func formatDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	sec := int64(d.Seconds())
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	min := sec / 60
	if min < 60 {
		return fmt.Sprintf("%dm%02ds", min, sec%60)
	}
	hour := min / 60
	if hour < 24 {
		return fmt.Sprintf("%dh%02dm", hour, min%60)
	}
	return fmt.Sprintf("%dd%02dh", hour/24, hour%24)
}
