package rules

import (
	"net/netip"
	"testing"

	"approute/internal/model"
)

func testConfig() model.Config {
	return model.Config{
		DefaultInterface:  "en9",
		FallbackInterface: "en0",
		Rules: []model.Rule{
			{
				App:       "/Applications/Lark.app",
				BundleID:  "com.electron.lark",
				Interface: "en0",
				Enabled:   true,
			},
		},
	}
}

func availableAll(name string) bool {
	return name == "en0" || name == "en9"
}

func TestDecideMatchesBundleIDForNestedHelper(t *testing.T) {
	engine := New(testConfig())
	info := ProcessInfo{
		PID:        42,
		ExecPath:   "/Applications/Lark.app/Contents/Frameworks/Lark Helper.app/Contents/MacOS/Lark Helper",
		BundlePath: "/Applications/Lark.app",
		BundleID:   "com.electron.lark",
		Name:       "Lark Helper",
	}
	got := engine.Decide(info, netip.MustParseAddr("203.0.113.10"), availableAll)
	if got.Interface != "en0" {
		t.Fatalf("interface=%q, want en0", got.Interface)
	}
	if got.Reason != "App 规则" {
		t.Fatalf("reason=%q, want App 规则", got.Reason)
	}
	if got.App != "Lark Helper" {
		t.Fatalf("app=%q, want Lark Helper", got.App)
	}
}

func TestDecideMatchesBundleOnlyRuleAndUsesBundleName(t *testing.T) {
	cfg := model.Config{
		DefaultInterface:  "en9",
		FallbackInterface: "en0",
		Rules: []model.Rule{{
			BundleID:  "com.example.chat",
			Interface: "en0",
			Enabled:   true,
		}},
	}
	engine := New(cfg)
	info := ProcessInfo{PID: 7, BundleID: "com.example.chat", Name: "Chat"}
	got := engine.Decide(info, netip.MustParseAddr("203.0.113.11"), availableAll)
	if got.Interface != "en0" || got.Rule != "com.example.chat" {
		t.Fatalf("decision=%+v, want en0 via bundle rule", got)
	}
}

func TestDecideUsesDefaultForUnknownOrDisabledRule(t *testing.T) {
	cfg := testConfig()
	cfg.Rules[0].Enabled = false
	engine := New(cfg)
	info := ProcessInfo{
		BundlePath: "/Applications/Lark.app",
		BundleID:   "com.electron.lark",
		Name:       "Lark",
	}
	got := engine.Decide(info, netip.MustParseAddr("203.0.113.12"), availableAll)
	if got.Interface != "en9" {
		t.Fatalf("interface=%q, want en9", got.Interface)
	}
	if got.Reason != "默认出口" {
		t.Fatalf("reason=%q, want 默认出口", got.Reason)
	}
}

func TestDecideFallsBackWhenPreferredInterfaceUnavailable(t *testing.T) {
	engine := New(testConfig())
	info := ProcessInfo{BundlePath: "/Applications/Lark.app", BundleID: "com.electron.lark", Name: "Lark"}
	got := engine.Decide(info, netip.MustParseAddr("203.0.113.13"), func(name string) bool {
		return name == "en9"
	})
	if got.Interface != "en9" {
		t.Fatalf("interface=%q, want en9 fallback", got.Interface)
	}
	if got.Reason != "App 规则网卡不可用，回退到 en9" {
		t.Fatalf("reason=%q", got.Reason)
	}
}

func TestDecideFallsBackFromDefaultInterface(t *testing.T) {
	engine := New(testConfig())
	info := ProcessInfo{Name: "Safari"}
	got := engine.Decide(info, netip.MustParseAddr("203.0.113.14"), func(name string) bool {
		return name == "en0"
	})
	if got.Interface != "en0" {
		t.Fatalf("interface=%q, want en0 fallback", got.Interface)
	}
	if got.Reason != "默认网卡不可用，回退到 en0" {
		t.Fatalf("reason=%q", got.Reason)
	}
}

func TestDecideForcesFakeIPToDefaultInterface(t *testing.T) {
	engine := New(testConfig())
	info := ProcessInfo{BundlePath: "/Applications/Lark.app", BundleID: "com.electron.lark", Name: "Lark"}
	got := engine.Decide(info, netip.MustParseAddr("198.18.3.4"), availableAll)
	if got.Interface != "en9" {
		t.Fatalf("interface=%q, want default en9 for fake-IP", got.Interface)
	}
	if got.Reason != "fake-IP 地址仅有线可达" {
		t.Fatalf("reason=%q", got.Reason)
	}
}

func TestMatchRuleFirstEnabledWins(t *testing.T) {
	cfg := testConfig()
	cfg.Rules = append([]model.Rule{{
		BundleID:  "com.electron.lark",
		Interface: "en9",
		Enabled:   true,
	}}, cfg.Rules...)
	engine := New(cfg)
	got := engine.Decide(ProcessInfo{BundleID: "com.electron.lark", Name: "Lark"}, netip.MustParseAddr("203.0.113.15"), availableAll)
	if got.Interface != "en9" {
		t.Fatalf("first enabled rule should win, got %q", got.Interface)
	}
}
