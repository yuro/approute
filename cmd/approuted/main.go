package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"approute/internal/api"
	"approute/internal/applog"
	"approute/internal/config"
	"approute/internal/engine"
	"approute/internal/model"
)

func main() {
	paths := config.ResolvePaths()
	var configPath, statePath, logPath, listen string
	flag.StringVar(&configPath, "config", paths.ConfigPath, "配置文件路径")
	flag.StringVar(&statePath, "state", paths.StatePath, "运行状态文件路径")
	flag.StringVar(&logPath, "log", paths.LogPath, "日志文件路径")
	flag.StringVar(&listen, "listen", defaultControlAddr(), "控制接口监听地址")
	flag.Parse()

	tokenPath := os.Getenv("APPROUTE_TOKEN_PATH")
	if tokenPath == "" {
		if configPath != paths.ConfigPath {
			tokenPath = filepath.Join(filepath.Dir(configPath), "token")
		} else {
			tokenPath = paths.TokenPath
		}
	}
	paths = config.Paths{
		ConfigDir:  filepath.Dir(configPath),
		ConfigPath: configPath,
		StatePath:  statePath,
		LogPath:    logPath,
		TokenPath:  tokenPath,
	}

	log, err := applog.New(paths.LogPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "初始化日志失败: %v\n", err)
		os.Exit(1)
	}
	defer log.Close()
	log.Infof("AppRoute daemon %s 启动，PID=%d", model.Version, os.Getpid())

	svc, err := engine.NewService(paths, log, listen)
	if err != nil {
		log.Errorf("初始化服务失败: %v", err)
		fmt.Fprintf(os.Stderr, "初始化服务失败: %v\n", err)
		os.Exit(1)
	}
	srv, err := api.NewServer(svc, listen, paths.TokenPath, log)
	if err != nil {
		log.Errorf("初始化控制接口失败: %v", err)
		fmt.Fprintf(os.Stderr, "初始化控制接口失败: %v\n", err)
		os.Exit(1)
	}
	if err := srv.Start(); err != nil {
		log.Errorf("启动控制接口失败: %v", err)
		fmt.Fprintf(os.Stderr, "启动控制接口失败: %v\n", err)
		os.Exit(1)
	}

	cfg := svc.ConfigSnapshot()
	if cfg.AutoStart {
		go func() {
			if err := svc.Start(); err != nil {
				log.Errorf("自动启动分流失败: %v", err)
			}
		}()
	}

	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	for sig := range sigs {
		if sig == syscall.SIGHUP {
			if err := svc.Reload(); err != nil {
				log.Errorf("SIGHUP 重新加载失败: %v", err)
			}
			continue
		}
		log.Infof("收到信号 %s，准备停止", sig)
		break
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_ = srv.Shutdown(ctx)
	cancel()
	if err := svc.Stop(); err != nil {
		log.Errorf("停止分流失败: %v", err)
	}
	log.Infof("AppRoute daemon 已退出")
}

func defaultControlAddr() string {
	if v := os.Getenv("APPROUTE_CONTROL_ADDR"); v != "" {
		return v
	}
	return model.DefaultControlAddr
}
