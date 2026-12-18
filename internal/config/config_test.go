package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultConfigTargetsCurrentDualUplinkLayout(t *testing.T) {
	cfg := Default()
	if cfg.DefaultInterface != "en9" || cfg.FallbackInterface != "en0" {
		t.Fatalf("interfaces=%s/%s, want en9/en0", cfg.DefaultInterface, cfg.FallbackInterface)
	}
	if !cfg.DNS.Enabled || cfg.DNS.Interface != "en0" {
		t.Fatalf("unexpected DNS config: %+v", cfg.DNS)
	}
	if len(cfg.Rules) != 1 || cfg.Rules[0].Interface != "en0" || cfg.Rules[0].BundleID != "com.electron.lark" {
		t.Fatalf("unexpected default rules: %+v", cfg.Rules)
	}
	if cfg.AutoStart {
		t.Fatal("auto_start should default to false")
	}
}

func TestSaveLoadNormalizesEmptySlicesAndSuffixes(t *testing.T) {
	cfg := Default()
	cfg.DNS.Suffixes = []string{" .Feishu.CN ", "feishu.cn", ""}
	cfg.Rules = nil
	path := filepath.Join(t.TempDir(), "config.json")
	if err := Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["rules"].([]any); !ok {
		t.Fatalf("rules should serialize as an empty JSON array: %s", b)
	}

	loaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Rules) != 0 {
		t.Fatalf("rules=%+v, want empty", loaded.Rules)
	}
	if len(loaded.DNS.Suffixes) != 1 || loaded.DNS.Suffixes[0] != "feishu.cn" {
		t.Fatalf("suffixes=%v, want [feishu.cn]", loaded.DNS.Suffixes)
	}
}

func TestValidateRejectsUnsafeValues(t *testing.T) {
	cfg := Default()
	cfg.TUNAddress = "not-an-ip"
	if err := Validate(cfg); err == nil {
		t.Fatal("expected invalid TUN address to fail")
	}

	cfg = Default()
	cfg.DefaultInterface = "en9;rm -rf /"
	if err := Validate(cfg); err == nil {
		t.Fatal("expected invalid interface name to fail")
	}

	cfg = Default()
	cfg.DNS.Suffixes = []string{"bad..domain"}
	if err := Validate(cfg); err == nil {
		t.Fatal("expected invalid DNS suffix to fail")
	}

	cfg = Default()
	cfg.DNS.Upstream = "not-a-dns"
	if err := Validate(cfg); err == nil {
		t.Fatal("expected invalid DNS upstream to fail")
	}
}

func TestValidationErrorMessageIncludesValue(t *testing.T) {
	cfg := Default()
	cfg.DNS.Upstream = "not-a-dns"
	err := Validate(cfg)
	if err == nil || !strings.Contains(err.Error(), "not-a-dns") {
		t.Fatalf("error=%v, want upstream value included", err)
	}
}
