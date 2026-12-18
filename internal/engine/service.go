package engine

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"approute/internal/applog"
	"approute/internal/config"
	"approute/internal/model"
	"approute/internal/netutil"
)

var ErrAlreadyRunning = errors.New("分流已经在运行")

type Service struct {
	paths       config.Paths
	log         *applog.Logger
	controlAddr string
	engine      *Engine

	applyMu  sync.Mutex
	mu       sync.Mutex
	cfg      model.Config
	cfgErr   string
	state    string
	lastErr  string
	warnings []string
}

func NewService(paths config.Paths, log *applog.Logger, controlAddr string) (*Service, error) {
	cfg, loadErr := config.Load(paths.ConfigPath)
	cfgErr := ""
	if loadErr != nil {
		cfg = config.Default()
		cfgErr = loadErr.Error()
		if log != nil {
			log.Errorf("读取配置失败，暂用默认配置: %v", loadErr)
		}
	} else if _, statErr := os.Stat(paths.ConfigPath); errors.Is(statErr, os.ErrNotExist) {
		if saveErr := config.Save(paths.ConfigPath, cfg); saveErr != nil && log != nil {
			log.Warnf("保存默认配置失败: %v", saveErr)
		}
	}

	eng := New(log, paths.StatePath, cfg)
	svc := &Service{
		paths:       paths,
		log:         log,
		controlAddr: controlAddr,
		engine:      eng,
		cfg:         cfg,
		cfgErr:      cfgErr,
		state:       "stopped",
	}

	if warnings, err := RecoverStaleState(paths.StatePath, log); err != nil {
		svc.warnings = append(svc.warnings, "恢复旧网络状态失败: "+err.Error())
	} else if len(warnings) > 0 {
		svc.warnings = append(svc.warnings, warnings...)
	}
	if cfgErr != "" {
		svc.state = "error"
		svc.lastErr = cfgErr
	}

	eng.SetFatalHandler(func(err error) {
		svc.handleFatal(err)
	})
	return svc, nil
}

func (s *Service) ConfigSnapshot() model.Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

func (s *Service) handleFatal(err error) {
	s.applyMu.Lock()
	defer s.applyMu.Unlock()
	if s.log != nil {
		s.log.Errorf("分流引擎异常退出: %v", err)
	}
	_ = s.engine.Stop()
	s.mu.Lock()
	s.state = "error"
	s.lastErr = err.Error()
	s.mu.Unlock()
}

func (s *Service) Start() error {
	s.applyMu.Lock()
	defer s.applyMu.Unlock()

	s.mu.Lock()
	if s.engine.Runtime().Running {
		s.mu.Unlock()
		return ErrAlreadyRunning
	}
	if s.cfgErr != "" {
		err := fmt.Errorf("配置无效: %s", s.cfgErr)
		s.mu.Unlock()
		return err
	}
	cfg := s.cfg
	s.state = "starting"
	s.lastErr = ""
	s.mu.Unlock()

	if err := s.engine.Start(cfg); err != nil {
		s.mu.Lock()
		s.state = "error"
		s.lastErr = err.Error()
		s.mu.Unlock()
		return err
	}
	s.mu.Lock()
	s.state = "running"
	s.lastErr = ""
	s.mu.Unlock()
	return nil
}

func (s *Service) Stop() error {
	s.applyMu.Lock()
	defer s.applyMu.Unlock()

	if !s.engine.Runtime().Running {
		s.mu.Lock()
		if s.state != "error" {
			s.state = "stopped"
		}
		s.mu.Unlock()
		return nil
	}
	s.mu.Lock()
	s.state = "stopping"
	s.mu.Unlock()

	err := s.engine.Stop()
	s.mu.Lock()
	if err != nil {
		s.state = "error"
		s.lastErr = err.Error()
	} else {
		s.state = "stopped"
		s.lastErr = ""
	}
	s.mu.Unlock()
	return err
}

func (s *Service) Reload() error {
	s.applyMu.Lock()
	defer s.applyMu.Unlock()

	cfg, err := config.Load(s.paths.ConfigPath)
	if err != nil {
		if s.log != nil {
			s.log.Errorf("重新加载配置失败: %v", err)
		}
		return fmt.Errorf("配置无效: %w", err)
	}
	s.mu.Lock()
	oldCfg := s.cfg
	s.mu.Unlock()
	if err := s.applyConfigLocked(oldCfg, cfg); err != nil {
		return err
	}
	s.mu.Lock()
	s.cfg = cfg
	s.cfgErr = ""
	if s.engine.Runtime().Running {
		s.state = "running"
	} else {
		s.state = "stopped"
	}
	s.mu.Unlock()
	if s.log != nil {
		s.log.Infof("配置已重新加载")
	}
	return nil
}

func (s *Service) UpdateConfig(candidate model.Config) error {
	s.applyMu.Lock()
	defer s.applyMu.Unlock()

	s.mu.Lock()
	oldCfg := s.cfg
	oldCfgErr := s.cfgErr
	s.mu.Unlock()
	if err := config.Save(s.paths.ConfigPath, candidate); err != nil {
		return fmt.Errorf("保存配置失败: %w", err)
	}
	cfg, err := config.Load(s.paths.ConfigPath)
	if err != nil {
		return err
	}
	if err := s.applyConfigLocked(oldCfg, cfg); err != nil {
		_ = config.Save(s.paths.ConfigPath, oldCfg)
		s.mu.Lock()
		s.cfg = oldCfg
		s.cfgErr = oldCfgErr
		s.mu.Unlock()
		return err
	}
	s.mu.Lock()
	s.cfg = cfg
	s.cfgErr = ""
	if s.engine.Runtime().Running {
		s.state = "running"
	} else {
		s.state = "stopped"
	}
	s.mu.Unlock()
	return nil
}

func (s *Service) applyConfigLocked(oldCfg, newCfg model.Config) error {
	running := s.engine.Runtime().Running
	if !running {
		s.engine.UpdateConfig(newCfg)
		return nil
	}
	if !requiresRestart(oldCfg, newCfg) {
		s.engine.UpdateConfig(newCfg)
		if s.log != nil {
			s.log.Infof("规则配置已热更新")
		}
		return nil
	}
	if s.log != nil {
		s.log.Infof("配置涉及 TUN 或 DNS 参数，重启分流引擎")
	}
	if err := s.engine.Stop(); err != nil {
		return fmt.Errorf("应用新配置前停止旧引擎失败: %w", err)
	}
	s.engine.UpdateConfig(newCfg)
	if err := s.engine.Start(newCfg); err != nil {
		s.engine.UpdateConfig(oldCfg)
		restoreErr := s.engine.Start(oldCfg)
		if restoreErr != nil {
			return fmt.Errorf("应用新配置失败: %v；恢复旧配置也失败: %v", err, restoreErr)
		}
		return fmt.Errorf("应用新配置失败，已恢复旧配置: %w", err)
	}
	return nil
}

func requiresRestart(a, b model.Config) bool {
	if a.TUNAddress != b.TUNAddress || a.TUNMTU != b.TUNMTU {
		return true
	}
	return a.DNS.Enabled != b.DNS.Enabled ||
		a.DNS.Listen != b.DNS.Listen ||
		a.DNS.Upstream != b.DNS.Upstream ||
		a.DNS.Interface != b.DNS.Interface ||
		!slices.Equal(a.DNS.Suffixes, b.DNS.Suffixes)
}

func (s *Service) Status() model.Status {
	s.mu.Lock()
	cfg := s.cfg
	cfgErr := s.cfgErr
	state := s.state
	lastErr := s.lastErr
	baseWarnings := append([]string(nil), s.warnings...)
	s.mu.Unlock()

	rt := s.engine.Runtime()
	interfaces := netutil.ListInterfaces()
	if rt.Running {
		state = "running"
	} else if cfgErr != "" {
		state = "error"
	}
	warnings := append([]string(nil), baseWarnings...)
	warnings = append(warnings, rt.Warnings...)
	if cfgErr != "" {
		warnings = append(warnings, "配置错误: "+cfgErr)
	}

	seenWarnings := make(map[string]bool)
	addWarning := func(w string) {
		if w != "" && !seenWarnings[w] {
			seenWarnings[w] = true
			warnings = append(warnings, w)
		}
	}
	for _, w := range append([]string(nil), warnings...) {
		seenWarnings[w] = true
	}
	for _, iface := range configuredInterfaces(cfg) {
		if !netutil.InterfaceAvailable(iface) {
			addWarning(fmt.Sprintf("网卡 %s 当前不可用", iface))
		}
	}
	errorText := ""
	if !rt.Running && cfgErr != "" {
		errorText = cfgErr
	} else if !rt.Running && lastErr != "" {
		errorText = lastErr
	}

	status := model.Status{
		Running:           rt.Running,
		State:             state,
		Error:             errorText,
		TUNName:           rt.TUNName,
		PID:               os.Getpid(),
		Version:           model.Version,
		DefaultInterface:  cfg.DefaultInterface,
		FallbackInterface: cfg.FallbackInterface,
		Interfaces:        interfaces,
		Connections:       rt.Connections,
		ConfigPath:        s.paths.ConfigPath,
		ControlAddr:       s.controlAddr,
		DNSListen:         rt.DNSListen,
		Warnings:          warnings,
	}
	if rt.Running && !rt.StartedAt.IsZero() {
		status.StartedAt = rt.StartedAt.Format(time.RFC3339)
		status.UptimeSeconds = int64(time.Since(rt.StartedAt).Seconds())
	}
	return status
}

func configuredInterfaces(cfg model.Config) []string {
	seen := map[string]bool{}
	var out []string
	add := func(name string) {
		if name != "" && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	add(cfg.DefaultInterface)
	add(cfg.FallbackInterface)
	if cfg.DNS.Enabled {
		add(cfg.DNS.Interface)
	}
	for _, r := range cfg.Rules {
		if r.Enabled {
			add(r.Interface)
		}
	}
	return out
}

func (s *Service) Connections() model.ConnectionsResponse {
	return s.engine.Store().Snapshot()
}

func (s *Service) Logs(lines int) []string {
	if s.log == nil {
		return nil
	}
	return s.log.Lines(lines)
}

func (s *Service) ControlAddr() string {
	return s.controlAddr
}

func (s *Service) ConfigPath() string {
	return s.paths.ConfigPath
}

func appendErr(parts []string, err error) []string {
	if err != nil && strings.TrimSpace(err.Error()) != "" {
		return append(parts, err.Error())
	}
	return parts
}
