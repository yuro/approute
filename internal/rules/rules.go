package rules

import (
	"net/netip"
	"path/filepath"
	"strings"
	"sync"

	"approute/internal/model"
)

var fakeIPPrefix = netip.MustParsePrefix("198.18.0.0/15")

type ProcessInfo struct {
	PID        int
	ExecPath   string
	BundlePath string
	BundleID   string
	Name       string
}

type Decision struct {
	Interface string
	Reason    string
	Rule      string
	App       string
}

type Engine struct {
	mu  sync.RWMutex
	cfg model.Config
}

func New(cfg model.Config) *Engine {
	return &Engine{cfg: cfg}
}

func (e *Engine) Update(cfg model.Config) {
	e.mu.Lock()
	e.cfg = cfg
	e.mu.Unlock()
}

func (e *Engine) Config() model.Config {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.cfg
}

func (e *Engine) MatchApp(info ProcessInfo) (iface, ruleLabel string, matched bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, r := range e.cfg.Rules {
		if !r.Enabled {
			continue
		}
		if matchRule(r, info) {
			label := r.App
			if label == "" {
				label = r.BundleID
			}
			return r.Interface, label, true
		}
	}
	return "", "", false
}

func matchRule(r model.Rule, info ProcessInfo) bool {
	if r.BundleID != "" && info.BundleID != "" && strings.EqualFold(r.BundleID, info.BundleID) {
		return true
	}
	target := cleanPath(r.App)
	if target == "" {
		return false
	}
	if info.BundlePath != "" {
		bp := cleanPath(info.BundlePath)
		if target == bp {
			return true
		}
		if strings.HasSuffix(target, ".app") && strings.HasPrefix(bp, target+"/") {
			return true
		}
	}
	if info.ExecPath != "" {
		ep := cleanPath(info.ExecPath)
		if target == ep {
			return true
		}
		if strings.HasSuffix(target, ".app") && strings.HasPrefix(ep, target+"/") {
			return true
		}
	}
	return false
}

func (e *Engine) Decide(info ProcessInfo, dest netip.Addr, available func(string) bool) Decision {
	e.mu.RLock()
	cfg := e.cfg
	e.mu.RUnlock()

	appName := info.Name
	if appName == "" && info.ExecPath != "" {
		appName = filepath.Base(info.ExecPath)
	}
	if appName == "" {
		appName = "未知应用"
	}

	// Wired FlClash advertises fake-IP addresses in 198.18.0.0/15. They are
	// only reachable through the wired gateway, so never send them to Wi-Fi.
	if dest.IsValid() && dest.Is4() && fakeIPPrefix.Contains(dest) {
		iface := chooseAvailable(cfg.DefaultInterface, cfg, available)
		return Decision{Interface: iface, Reason: "fake-IP 地址仅有线可达", App: appName}
	}

	iface, label, matched := "", "", false
	for _, r := range cfg.Rules {
		if !r.Enabled {
			continue
		}
		if matchRule(r, info) {
			iface, label, matched = r.Interface, r.App, true
			if label == "" {
				label = r.BundleID
			}
			break
		}
	}
	reason := "默认出口"
	ruleLabel := ""
	if matched {
		reason = "App 规则"
		ruleLabel = label
	} else {
		iface = cfg.DefaultInterface
	}
	preferred := iface
	if iface == "" || !isAvailable(iface, available) {
		iface = chooseAvailable(preferred, cfg, available)
		if iface != preferred && iface != "" {
			if matched {
				reason = "App 规则网卡不可用，回退到 " + iface
			} else {
				reason = "默认网卡不可用，回退到 " + iface
			}
		}
	}
	return Decision{Interface: iface, Reason: reason, Rule: ruleLabel, App: appName}
}

func chooseAvailable(preferred string, cfg model.Config, available func(string) bool) string {
	if preferred != "" && isAvailable(preferred, available) {
		return preferred
	}
	candidates := []string{cfg.FallbackInterface, cfg.DefaultInterface, preferred}
	if preferred == cfg.DefaultInterface {
		candidates = []string{cfg.FallbackInterface, cfg.DefaultInterface}
	}
	seen := make(map[string]bool)
	for _, c := range candidates {
		if c == "" || seen[c] {
			continue
		}
		seen[c] = true
		if isAvailable(c, available) {
			return c
		}
	}
	if preferred != "" {
		return preferred
	}
	return cfg.DefaultInterface
}

func isAvailable(iface string, available func(string) bool) bool {
	if available == nil {
		return true
	}
	return available(iface)
}

func IsFakeIP(ip netip.Addr) bool {
	return ip.IsValid() && ip.Is4() && fakeIPPrefix.Contains(ip)
}

func cleanPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	return filepath.Clean(strings.TrimSuffix(p, "/"))
}
