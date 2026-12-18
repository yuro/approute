package engine

import (
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"approute/internal/model"
	"approute/internal/netutil"
)

func (s *Service) Doctor() model.DoctorResult {
	start := time.Now()
	s.mu.Lock()
	cfg := s.cfg
	cfgErr := s.cfgErr
	s.mu.Unlock()
	rt := s.engine.Runtime()

	checks := make([]model.DoctorCheck, 0, 12)
	add := func(name string, ok bool, severity, detail string) {
		checks = append(checks, model.DoctorCheck{
			Name:     name,
			OK:       ok,
			Severity: severity,
			Detail:   detail,
		})
	}

	if os.Geteuid() == 0 {
		add("后台权限", true, "", "后台服务以 root 运行，可创建 TUN 与配置路由")
	} else {
		add("后台权限", false, "error", "当前不是 root，无法创建 TUN；请通过安装脚本启动 LaunchDaemon")
	}

	add("控制接口", true, "", "本机控制 API 正常响应，PID="+fmt.Sprintf("%d", os.Getpid()))

	if cfgErr != "" {
		add("配置文件", false, "error", cfgErr)
	} else {
		add("配置文件", true, "", s.paths.ConfigPath+" 语法正常")
	}

	if rt.Running {
		if rt.TUNName == "" {
			add("TUN 设备", false, "error", "引擎标记为运行，但没有 TUN 名称")
		} else if iface, err := net.InterfaceByName(rt.TUNName); err != nil {
			add("TUN 设备", false, "error", fmt.Sprintf("%s 不存在: %v", rt.TUNName, err))
		} else if iface.Flags&net.FlagUp == 0 {
			add("TUN 设备", false, "error", fmt.Sprintf("%s 已存在但未启用", rt.TUNName))
		} else {
			add("TUN 设备", true, "", fmt.Sprintf("%s 已启用，MTU=%d", rt.TUNName, iface.MTU))
		}
	} else {
		add("分流状态", true, "info", "当前为直连模式，未接管流量")
	}

	interfaces := netutil.ListInterfaces()
	ifaceMap := make(map[string]model.InterfaceInfo, len(interfaces))
	for _, info := range interfaces {
		ifaceMap[info.Name] = info
	}
	detail := func(name string) string {
		info, ok := ifaceMap[name]
		if !ok {
			return name + "（未发现）"
		}
		label := info.Label
		if label == "" || label == name {
			label = name
		}
		parts := []string{fmt.Sprintf("%s(%s)", name, label)}
		if info.IPv4 != "" {
			parts = append(parts, info.IPv4)
		}
		if info.Gateway != "" {
			parts = append(parts, "via "+info.Gateway)
		}
		if !info.Up {
			parts = append(parts, "DOWN")
		}
		return strings.Join(parts, " · ")
	}

	defaultUp := netutil.InterfaceAvailable(cfg.DefaultInterface)
	fallbackUp := netutil.InterfaceAvailable(cfg.FallbackInterface)
	switch {
	case defaultUp && fallbackUp:
		add("出口网卡", true, "", "默认 "+detail(cfg.DefaultInterface)+"；回退 "+detail(cfg.FallbackInterface))
	case defaultUp:
		add("出口网卡", true, "warning", "默认 "+detail(cfg.DefaultInterface)+" 可用；回退 "+detail(cfg.FallbackInterface)+" 不可用")
	case fallbackUp:
		add("出口网卡", false, "warning", "默认 "+detail(cfg.DefaultInterface)+" 不可用，将回退 "+detail(cfg.FallbackInterface))
	default:
		add("出口网卡", false, "error", "默认和回退网卡均不可用: "+cfg.DefaultInterface+", "+cfg.FallbackInterface)
	}

	ruleIfaces := map[string]bool{}
	for _, r := range cfg.Rules {
		if r.Enabled {
			ruleIfaces[r.Interface] = true
		}
	}
	if len(ruleIfaces) > 0 {
		var down []string
		var up []string
		for name := range ruleIfaces {
			if netutil.InterfaceAvailable(name) {
				up = append(up, detail(name))
			} else {
				down = append(down, detail(name))
			}
		}
		if len(down) == 0 {
			add("规则出口", true, "", strings.Join(up, "；"))
		} else {
			add("规则出口", false, "warning", "不可用: "+strings.Join(down, "；"))
		}
	}

	addRouteCheck(add, cfg, rt, detail)
	addLANCheck(add, rt)
	addDNSChecks(add, cfg, rt)
	addProbeCheck(add, cfg)

	ok := true
	for _, c := range checks {
		if !c.OK && c.Severity == "error" {
			ok = false
			break
		}
	}
	return model.DoctorResult{
		OK:          ok,
		GeneratedAt: start.Format(time.RFC3339),
		Checks:      checks,
	}
}

func addRouteCheck(add func(string, bool, string, string), cfg model.Config, rt RuntimeInfo, detail func(string) string) {
	defIface, defGW, defErr := netutil.DefaultRoute()
	split, splitErr := netutil.SplitDefaultRoutes()
	base := ""
	if defErr != nil {
		base = "读取默认路由失败: " + defErr.Error()
	} else {
		base = fmt.Sprintf("系统默认路由 %s via %s", defIface, defGW)
	}
	if splitErr != nil {
		add("IPv4 路由", false, "error", "读取路由表失败: "+splitErr.Error())
		return
	}
	if rt.Running {
		var ours, others []string
		hasLow, hasHigh := false, false
		for _, r := range split {
			if r.Netif == rt.TUNName {
				ours = append(ours, r.Destination+" -> "+r.Netif)
				if strings.HasPrefix(r.Destination, "0") {
					hasLow = true
				}
				if strings.HasPrefix(r.Destination, "128") {
					hasHigh = true
				}
			} else {
				others = append(others, r.Destination+" -> "+r.Netif)
			}
		}
		if !hasLow || !hasHigh {
			add("IPv4 路由", false, "error", fmt.Sprintf("缺少分流路由: 0/1=%v 128/1=%v；%s", hasLow, hasHigh, base))
			return
		}
		if len(others) > 0 {
			add("IPv4 路由", false, "error", "存在其他 TUN 分流路由: "+strings.Join(others, "; "))
			return
		}
		add("IPv4 路由", true, "", strings.Join(ours, "；")+"；"+base)
		return
	}
	if len(split) > 0 {
		var items []string
		for _, r := range split {
			items = append(items, r.Destination+" -> "+r.Netif)
		}
		add("IPv4 路由", true, "warning", "当前存在 0/1 或 128/1 路由（可能由其他 TUN/VPN 占用）: "+strings.Join(items, "; "))
		return
	}
	add("IPv4 路由", true, "", base+"；未发现 0/1 或 128/1 冲突")
}

func addLANCheck(add func(string, bool, string, string), rt RuntimeInfo) {
	ifaces, err := net.Interfaces()
	if err != nil {
		add("局域网直连", false, "warning", "读取网卡失败: "+err.Error())
		return
	}
	var details []string
	var bad []string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagUp == 0 {
			continue
		}
		if rt.Running && iface.Name == rt.TUNName {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipnet, ok := a.(*net.IPNet)
			if !ok || ipnet.IP.To4() == nil {
				continue
			}
			target := ""
			if gw, err := netutil.InterfaceGateway(iface.Name); err == nil && gw != "" {
				target = strings.Split(gw, "%")[0]
			}
			if target == "" {
				network := ipnet.IP.Mask(ipnet.Mask).To4()
				if network == nil {
					continue
				}
				host := append(net.IP(nil), network...)
				host[3]++
				target = host.String()
			}
			routeIface, _, err := netutil.RouteLookupInterface(target)
			if err != nil {
				continue
			}
			text := fmt.Sprintf("%s -> %s", ipnet.String(), routeIface)
			if rt.Running && routeIface == rt.TUNName {
				bad = append(bad, text)
			} else {
				details = append(details, text)
			}
		}
	}
	if len(bad) > 0 {
		add("局域网直连", false, "error", "这些内网子网会被 TUN 接管: "+strings.Join(bad, "; "))
		return
	}
	if len(details) == 0 {
		add("局域网直连", true, "info", "未发现可检查的局域网 IPv4 子网")
		return
	}
	add("局域网直连", true, "", "内网直连不经过 TUN: "+strings.Join(details, "; "))
}

func addDNSChecks(add func(string, bool, string, string), cfg model.Config, rt RuntimeInfo) {
	if !cfg.DNS.Enabled {
		add("DNS 分流", true, "info", "DNS 分流已关闭")
		return
	}
	managed, missing, conflicts := netutil.CheckResolvers(cfg.DNS.Suffixes)
	_ = managed
	if len(conflicts) > 0 {
		add("DNS resolver 文件", false, "warning", "存在非 AppRoute 管理的同名 /etc/resolver 文件: "+strings.Join(conflicts, ", "))
	} else if rt.Running && len(missing) > 0 {
		add("DNS resolver 文件", false, "error", "缺少分流 resolver: "+strings.Join(missing, ", "))
	} else if rt.Running {
		add("DNS resolver 文件", true, "", fmt.Sprintf("%d 个域名后缀已安装到 /etc/resolver", len(managed)))
	} else {
		add("DNS resolver 文件", true, "info", "分流未启动，/etc/resolver 将在启动时安装")
	}

	if rt.Running {
		ok, detail := netutil.DoctorDNS(cfg)
		add("飞书 DNS 解析", ok, boolSeverity(ok, "error"), detail)
		return
	}
	addrs, err := netutil.LookupViaBoundDNS(cfg.DNS.Interface, cfg.DNS.Upstream, "www.feishu.cn")
	if err != nil {
		add("Wi-Fi DNS 上游", false, "warning", fmt.Sprintf("经 %s 查询 %s 失败: %v", cfg.DNS.Interface, cfg.DNS.Upstream, err))
		return
	}
	var fake []string
	var real []string
	for _, a := range addrs {
		if strings.HasPrefix(a, "198.18.") || strings.HasPrefix(a, "198.19.") {
			fake = append(fake, a)
		} else {
			real = append(real, a)
		}
	}
	if len(real) > 0 && len(fake) == 0 {
		add("Wi-Fi DNS 上游", true, "", fmt.Sprintf("经 %s 查询 www.feishu.cn -> %s (真实 IP)", cfg.DNS.Interface, strings.Join(real, ", ")))
	} else {
		add("Wi-Fi DNS 上游", false, "warning", fmt.Sprintf("经 %s 查询 www.feishu.cn -> %s (含 fake-IP 或为空)", cfg.DNS.Interface, strings.Join(addrs, ", ")))
	}
}

func boolSeverity(ok bool, fail string) string {
	if ok {
		return ""
	}
	return fail
}

func addProbeCheck(add func(string, bool, string, string), cfg model.Config) {
	ifaces := configuredInterfaces(cfg)
	type probeResult struct {
		iface string
		probe netutil.BindProbe
	}
	results := make([]probeResult, 0, len(ifaces))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, iface := range ifaces {
		if !netutil.InterfaceAvailable(iface) {
			continue
		}
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			probe := netutil.ProbeBind(name, "223.5.5.5:443", 1500*time.Millisecond)
			mu.Lock()
			results = append(results, probeResult{iface: name, probe: probe})
			mu.Unlock()
		}(iface)
	}
	wg.Wait()
	if len(results) == 0 {
		add("出口连通性", false, "warning", "没有可探测的出口网卡")
		return
	}
	var okParts, badParts []string
	for _, r := range results {
		if r.probe.OK {
			okParts = append(okParts, fmt.Sprintf("%s %dms", r.iface, r.probe.ConnectMS))
		} else {
			badParts = append(badParts, fmt.Sprintf("%s: %s", r.iface, r.probe.Error))
		}
	}
	if len(badParts) == 0 {
		add("出口连通性", true, "", "独立网卡绑定连通正常: "+strings.Join(okParts, "；"))
	} else if len(okParts) > 0 {
		add("出口连通性", true, "warning", "可用: "+strings.Join(okParts, "；")+"；探测失败: "+strings.Join(badParts, "；"))
	} else {
		add("出口连通性", false, "warning", "各出口探测均失败（可能是测试目标被防火墙拦截）: "+strings.Join(badParts, "；"))
	}
}
