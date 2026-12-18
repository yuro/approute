package netutil

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"approute/internal/model"
)

const resolverMarker = "# AppRoute managed"

func InstallResolvers(suffixes []string, listen string) (files []string, warnings []string, err error) {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return nil, nil, fmt.Errorf("DNS 监听地址不合法: %w", err)
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	if err := os.MkdirAll(resolverDir, 0o755); err != nil {
		return nil, nil, err
	}
	contentFmt := resolverMarker + "\ndomain %s\nnameserver " + host + "\nport " + port + "\n"
	for _, s := range suffixes {
		s = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(s, ".")))
		if s == "" || strings.ContainsAny(s, "/ \t\r\n") || strings.Contains(s, "..") {
			warnings = append(warnings, fmt.Sprintf("跳过后缀 %q: 不合法", s))
			continue
		}
		path := filepath.Join(resolverDir, s)
		if b, readErr := os.ReadFile(path); readErr == nil {
			if !strings.Contains(string(b), resolverMarker) {
				warnings = append(warnings, fmt.Sprintf("跳过 %s: 已存在非 AppRoute 管理的 resolver 文件", path))
				continue
			}
		} else if !errors.Is(readErr, os.ErrNotExist) {
			warnings = append(warnings, fmt.Sprintf("读取 %s 失败: %v", path, readErr))
			continue
		}
		body := fmt.Sprintf(contentFmt, s)
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			return files, warnings, err
		}
		files = append(files, path)
	}
	return files, warnings, nil
}

func RemoveResolverFiles(files []string) {
	for _, p := range files {
		removeResolverIfManaged(p)
	}
}

func removeResolverIfManaged(path string) {
	clean := filepath.Clean(path)
	if filepath.Dir(clean) != resolverDir {
		return
	}
	b, err := os.ReadFile(clean)
	if err != nil {
		return
	}
	if strings.Contains(string(b), resolverMarker) {
		_ = os.Remove(clean)
	}
}

func CleanupManagedResolvers() ([]string, error) {
	entries, err := os.ReadDir(resolverDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var removed []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		path := filepath.Join(resolverDir, e.Name())
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if strings.Contains(string(b), resolverMarker) {
			if err := os.Remove(path); err == nil {
				removed = append(removed, path)
			}
		}
	}
	return removed, nil
}

func ManagedResolverFiles() []string {
	entries, err := os.ReadDir(resolverDir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		path := filepath.Join(resolverDir, e.Name())
		if b, err := os.ReadFile(path); err == nil && strings.Contains(string(b), resolverMarker) {
			out = append(out, path)
		}
	}
	return out
}

func CheckResolvers(suffixes []string) (managed, missing, conflicts []string) {
	for _, s := range suffixes {
		s = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(s, ".")))
		if s == "" {
			continue
		}
		path := filepath.Join(resolverDir, s)
		b, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			missing = append(missing, s)
			continue
		}
		if err != nil {
			conflicts = append(conflicts, fmt.Sprintf("%s: %v", s, err))
			continue
		}
		if strings.Contains(string(b), resolverMarker) {
			managed = append(managed, s)
		} else {
			conflicts = append(conflicts, s)
		}
	}
	return managed, missing, conflicts
}

func FlushDNSCache() {
	_, _ = osCommand(dscacheutilPath, "-flushcache")
	_, _ = osCommand(killallPath, "-HUP", "mDNSResponder")
}

func LookupViaResolver(listen, name string) ([]string, error) {
	res := &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, listen)
		},
	}
	return res.LookupHost(context.Background(), name)
}

func LookupViaBoundDNS(ifname, upstream, name string) ([]string, error) {
	ctrl, err := BindControl(ifname)
	if err != nil {
		return nil, err
	}
	res := &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			d := net.Dialer{Timeout: 4 * time.Second, Control: ctrl}
			return d.DialContext(ctx, network, upstream+":53")
		},
	}
	return res.LookupHost(context.Background(), name)
}

func DoctorDNS(cfg model.Config) (ok bool, detail string) {
	if !cfg.DNS.Enabled {
		return true, "DNS 分流已关闭"
	}
	addrs, err := LookupViaResolver(cfg.DNS.Listen, "www.feishu.cn")
	if err != nil {
		return false, "本地 DNS 解析失败: " + err.Error()
	}
	hasReal := false
	var fake []string
	for _, a := range addrs {
		ip := net.ParseIP(a)
		if ip == nil {
			continue
		}
		if ip.To4() != nil {
			if strings.HasPrefix(a, "198.18.") || strings.HasPrefix(a, "198.19.") {
				fake = append(fake, a)
			} else {
				hasReal = true
			}
		}
	}
	if hasReal && len(fake) == 0 {
		return true, "www.feishu.cn -> " + strings.Join(addrs, ", ") + " (真实 IP)"
	}
	return false, "www.feishu.cn -> " + strings.Join(addrs, ", ") + " (含 fake-IP 或为空)"
}
