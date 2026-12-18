package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"approute/internal/model"
)

var (
	ifaceRe  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,15}$`)
	suffixRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$`)
)

type ValidationError struct {
	Err error
}

func (e *ValidationError) Error() string {
	return e.Err.Error()
}

func (e *ValidationError) Unwrap() error {
	return e.Err
}

type Paths struct {
	ConfigDir  string
	ConfigPath string
	StatePath  string
	LogPath    string
	TokenPath  string
}

func ResolvePaths() Paths {
	dir := os.Getenv("APPROUTE_CONFIG_DIR")
	if dir == "" {
		dir = model.DefaultConfigDir
	}
	configPath := os.Getenv("APPROUTE_CONFIG_PATH")
	if configPath == "" {
		configPath = filepath.Join(dir, "config.json")
	}
	logDir := os.Getenv("APPROUTE_LOG_DIR")
	if logDir == "" {
		logDir = model.DefaultLogDir
	}
	tokenPath := os.Getenv("APPROUTE_TOKEN_PATH")
	if tokenPath == "" {
		tokenPath = filepath.Join(dir, "token")
	}
	return Paths{
		ConfigDir:  dir,
		ConfigPath: configPath,
		StatePath:  filepath.Join(dir, "state.json"),
		LogPath:    filepath.Join(logDir, "daemon.log"),
		TokenPath:  tokenPath,
	}
}

func Default() model.Config {
	return model.Config{
		DefaultInterface:  "en9",
		FallbackInterface: "en0",
		AutoStart:         false,
		TUNAddress:        model.DefaultTUNAddress,
		TUNMTU:            model.DefaultTUNMTU,
		DNS: model.DNSConfig{
			Enabled:   true,
			Listen:    model.DefaultDNSListen,
			Upstream:  "211.136.192.6",
			Interface: "en0",
			Suffixes: []string{
				"feishu.cn",
				"feishu.net",
				"feishucdn.com",
				"feishuapp.com",
				"feishuusercontent.com",
				"larksuite.com",
				"larkoffice.com",
				"larkcloud.com",
				"bytednsdoc.com",
				"bytedance.net",
				"snssdk.com",
				"pstatp.com",
				"byteimg.com",
				"zijieapi.com",
			},
		},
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

func Load(path string) (model.Config, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		cfg := Default()
		normalize(&cfg)
		return cfg, Validate(cfg)
	}
	if err != nil {
		return model.Config{}, err
	}
	var cfg model.Config
	if err := json.Unmarshal(b, &cfg); err != nil {
		return model.Config{}, fmt.Errorf("解析配置失败: %w", err)
	}
	normalize(&cfg)
	if err := Validate(cfg); err != nil {
		return model.Config{}, err
	}
	return cfg, nil
}

func Save(path string, cfg model.Config) error {
	normalize(&cfg)
	if err := Validate(cfg); err != nil {
		return &ValidationError{Err: err}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func normalize(cfg *model.Config) {
	cfg.DefaultInterface = strings.TrimSpace(cfg.DefaultInterface)
	cfg.FallbackInterface = strings.TrimSpace(cfg.FallbackInterface)
	if cfg.FallbackInterface == "" {
		cfg.FallbackInterface = cfg.DefaultInterface
	}
	cfg.TUNAddress = strings.TrimSpace(cfg.TUNAddress)
	if cfg.TUNAddress == "" {
		cfg.TUNAddress = model.DefaultTUNAddress
	}
	if cfg.TUNMTU == 0 {
		cfg.TUNMTU = model.DefaultTUNMTU
	}
	cfg.DNS.Listen = strings.TrimSpace(cfg.DNS.Listen)
	if cfg.DNS.Listen == "" {
		cfg.DNS.Listen = model.DefaultDNSListen
	}
	cfg.DNS.Upstream = strings.TrimSpace(cfg.DNS.Upstream)
	cfg.DNS.Interface = strings.TrimSpace(cfg.DNS.Interface)
	if cfg.DNS.Interface == "" {
		cfg.DNS.Interface = "en0"
	}
	seen := make(map[string]bool)
	suffixes := make([]string, 0, len(cfg.DNS.Suffixes))
	for _, s := range cfg.DNS.Suffixes {
		s = strings.ToLower(strings.TrimSpace(s))
		s = strings.Trim(s, ".")
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		suffixes = append(suffixes, s)
	}
	cfg.DNS.Suffixes = suffixes
	if cfg.DNS.Suffixes == nil {
		cfg.DNS.Suffixes = []string{}
	}
	if cfg.Rules == nil {
		cfg.Rules = []model.Rule{}
	}
	for i := range cfg.Rules {
		cfg.Rules[i].App = strings.TrimSpace(cfg.Rules[i].App)
		cfg.Rules[i].BundleID = strings.TrimSpace(cfg.Rules[i].BundleID)
		cfg.Rules[i].Interface = strings.TrimSpace(cfg.Rules[i].Interface)
	}
}

func Validate(cfg model.Config) error {
	if cfg.DefaultInterface == "" {
		return errors.New("默认出口不能为空")
	}
	if !ifaceRe.MatchString(cfg.DefaultInterface) {
		return fmt.Errorf("默认出口网卡名不合法: %q", cfg.DefaultInterface)
	}
	if cfg.FallbackInterface == "" || !ifaceRe.MatchString(cfg.FallbackInterface) {
		return fmt.Errorf("回退网卡名不合法: %q", cfg.FallbackInterface)
	}
	addr, err := netip.ParseAddr(cfg.TUNAddress)
	if err != nil || !addr.Is4() {
		return fmt.Errorf("TUN 地址必须是 IPv4: %q", cfg.TUNAddress)
	}
	if addr.IsLoopback() || addr.IsUnspecified() || addr.IsMulticast() {
		return fmt.Errorf("TUN 地址不可用: %q", cfg.TUNAddress)
	}
	if cfg.TUNMTU < 1280 || cfg.TUNMTU > 9000 {
		return fmt.Errorf("TUN MTU 超出范围(1280-9000): %d", cfg.TUNMTU)
	}
	for i, r := range cfg.Rules {
		if r.App == "" && r.BundleID == "" {
			return fmt.Errorf("规则 %d 缺少 App 路径或 Bundle ID", i+1)
		}
		if !ifaceRe.MatchString(r.Interface) {
			return fmt.Errorf("规则 %d 的出口网卡不合法: %q", i+1, r.Interface)
		}
	}
	if cfg.DNS.Enabled {
		host, port, err := net.SplitHostPort(cfg.DNS.Listen)
		if err != nil {
			return fmt.Errorf("DNS 监听地址不合法: %q", cfg.DNS.Listen)
		}
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsLoopback() {
			return fmt.Errorf("DNS 监听地址必须绑定本机回环地址: %q", cfg.DNS.Listen)
		}
		if port == "" || port == "0" {
			return fmt.Errorf("DNS 监听端口不合法: %q", cfg.DNS.Listen)
		}
		upstreamHost := cfg.DNS.Upstream
		if host, _, splitErr := net.SplitHostPort(upstreamHost); splitErr == nil {
			upstreamHost = host
		}
		if _, err := netip.ParseAddr(upstreamHost); err != nil {
			return fmt.Errorf("Wi-Fi DNS 上游不合法: %q", cfg.DNS.Upstream)
		}
		if !ifaceRe.MatchString(cfg.DNS.Interface) {
			return fmt.Errorf("DNS 出口网卡不合法: %q", cfg.DNS.Interface)
		}
		for _, s := range cfg.DNS.Suffixes {
			if !suffixRe.MatchString(s) || strings.Contains(s, "..") {
				return fmt.Errorf("DNS 后缀不合法: %q", s)
			}
		}
	}
	return nil
}
