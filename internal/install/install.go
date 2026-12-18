package install

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"approute/internal/api"
	"approute/internal/config"
	"approute/internal/engine"
	"approute/internal/model"
)

const (
	Label              = "com.approute.daemon"
	InstallDir         = "/Library/Application Support/AppRoute"
	DaemonBinaryPath   = InstallDir + "/approuted"
	ConfigPath         = InstallDir + "/config.json"
	StatePath          = InstallDir + "/state.json"
	TokenPath          = InstallDir + "/token"
	LogDir             = "/Library/Logs/AppRoute"
	LogPath            = LogDir + "/daemon.log"
	LaunchDaemonPlist  = "/Library/LaunchDaemons/" + Label + ".plist"
	CLIBinaryPath      = "/usr/local/bin/approute"
	AppBundlePath      = "/Applications/AppRoute.app"
	DefaultControlAddr = model.DefaultControlAddr
)

type Options struct {
	AppBundle    string
	DaemonBinary string
	CLIBinary    string
	RemoveApp    bool
	Purge        bool
}

func Install(opts Options) error {
	if os.Geteuid() != 0 {
		return errors.New("安装后台服务需要管理员权限，请使用 sudo 运行")
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	self, _ = filepath.EvalSymlinks(self)
	cliSrc := opts.CLIBinary
	if cliSrc == "" {
		cliSrc = self
	}
	daemonSrc := opts.DaemonBinary
	if daemonSrc == "" {
		daemonSrc = filepath.Join(filepath.Dir(self), "approuted")
	}
	if _, err := os.Stat(daemonSrc); err != nil {
		return fmt.Errorf("未找到 daemon 可执行文件 %s: %w", daemonSrc, err)
	}

	if err := os.MkdirAll(InstallDir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(LogDir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(CLIBinaryPath), 0o755); err != nil {
		return err
	}
	daemonDstAbs, _ := filepath.Abs(DaemonBinaryPath)
	daemonSrcAbs, _ := filepath.Abs(daemonSrc)
	if daemonSrcAbs != daemonDstAbs {
		if err := copyFileAtomic(daemonSrc, DaemonBinaryPath, 0o755); err != nil {
			return fmt.Errorf("安装 daemon 失败: %w", err)
		}
	}
	if cliSrc != CLIBinaryPath {
		if err := copyFileAtomic(cliSrc, CLIBinaryPath, 0o755); err != nil {
			return fmt.Errorf("安装命令行工具失败: %w", err)
		}
	}

	appSrc := opts.AppBundle
	if appSrc != "" {
		appSrc, _ = filepath.Abs(appSrc)
		appDst, _ := filepath.Abs(AppBundlePath)
		if appSrc != appDst {
			if err := copyAppBundle(appSrc, AppBundlePath); err != nil {
				return fmt.Errorf("安装 AppRoute.app 失败: %w", err)
			}
		}
	}

	if _, err := os.Stat(ConfigPath); errors.Is(err, os.ErrNotExist) {
		if err := config.Save(ConfigPath, config.Default()); err != nil {
			return fmt.Errorf("写入默认配置失败: %w", err)
		}
	}
	if _, err := api.LoadOrCreateToken(TokenPath); err != nil {
		return fmt.Errorf("生成控制令牌失败: %w", err)
	}

	if err := writeLaunchDaemonPlist(); err != nil {
		return fmt.Errorf("写入 LaunchDaemon 配置失败: %w", err)
	}
	if err := reloadLaunchDaemon(); err != nil {
		return err
	}
	return nil
}

func Uninstall(opts Options) error {
	if os.Geteuid() != 0 {
		return errors.New("卸载后台服务需要管理员权限，请使用 sudo 运行")
	}
	_ = runLaunchctl("bootout", "system/"+Label)
	time.Sleep(300 * time.Millisecond)
	_, _ = engine.RecoverStaleState(StatePath, nil)

	var errs []string
	if err := os.Remove(LaunchDaemonPlist); err != nil && !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, "删除 LaunchDaemon 失败: "+err.Error())
	}
	if err := os.Remove(DaemonBinaryPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, "删除 daemon 失败: "+err.Error())
	}
	if err := os.Remove(CLIBinaryPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, "删除命令行工具失败: "+err.Error())
	}
	if opts.RemoveApp {
		if err := os.RemoveAll(AppBundlePath); err != nil {
			errs = append(errs, "删除 AppRoute.app 失败: "+err.Error())
		}
	}
	if opts.Purge {
		if err := os.RemoveAll(InstallDir); err != nil {
			errs = append(errs, "删除配置目录失败: "+err.Error())
		}
		if err := os.RemoveAll(LogDir); err != nil {
			errs = append(errs, "删除日志目录失败: "+err.Error())
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

func copyFileAtomic(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".new"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func copyAppBundle(src, dst string) error {
	if _, err := os.Stat(src); err != nil {
		return err
	}
	tmp := dst + ".new"
	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	cmd := exec.Command("/usr/bin/ditto", src, tmp)
	if out, err := cmd.CombinedOutput(); err != nil {
		_ = os.RemoveAll(tmp)
		return fmt.Errorf("ditto 复制失败: %w: %s", err, strings.TrimSpace(string(out)))
	}
	if err := os.RemoveAll(dst); err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		return err
	}
	return nil
}

func writeLaunchDaemonPlist() error {
	escaped := func(s string) string {
		var b bytes.Buffer
		_ = xml.EscapeText(&b, []byte(s))
		return b.String()
	}
	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
	<key>ProgramArguments</key>
	<array>
		<string>%s</string>
		<string>--config</string>
		<string>%s</string>
		<string>--state</string>
		<string>%s</string>
		<string>--log</string>
		<string>%s</string>
		<string>--listen</string>
		<string>%s</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<dict>
		<key>SuccessfulExit</key>
		<false/>
	</dict>
	<key>ThrottleInterval</key>
	<integer>5</integer>
	<key>ProcessType</key>
	<string>Interactive</string>
	<key>StandardOutPath</key>
	<string>%s</string>
	<key>StandardErrorPath</key>
	<string>%s</string>
</dict>
</plist>
`, escaped(Label), escaped(DaemonBinaryPath), escaped(ConfigPath), escaped(StatePath),
		escaped(LogPath), escaped(DefaultControlAddr), escaped(LogDir+"/launchd.out.log"), escaped(LogDir+"/launchd.err.log"))
	tmp := LaunchDaemonPlist + ".new"
	if err := os.WriteFile(tmp, []byte(plist), 0o644); err != nil {
		return err
	}
	if err := os.Chown(tmp, 0, 0); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, LaunchDaemonPlist); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func reloadLaunchDaemon() error {
	_ = runLaunchctl("bootout", "system/"+Label)
	time.Sleep(300 * time.Millisecond)
	if err := runLaunchctl("bootstrap", "system", LaunchDaemonPlist); err != nil {
		return fmt.Errorf("加载 LaunchDaemon 失败: %w", err)
	}
	_ = runLaunchctl("enable", "system/"+Label)
	if err := runLaunchctl("kickstart", "-k", "system/"+Label); err != nil {
		return fmt.Errorf("启动 LaunchDaemon 失败: %w", err)
	}
	if !waitForTCP(DefaultControlAddr, 6*time.Second) {
		return fmt.Errorf("后台服务已安装，但控制接口 %s 未在预期时间内就绪；请查看 %s/launchd.err.log", DefaultControlAddr, LogDir)
	}
	return nil
}

func runLaunchctl(args ...string) error {
	cmd := exec.Command("/bin/launchctl", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("launchctl %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func waitForTCP(addr string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp4", addr, 250*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return true
		}
		time.Sleep(150 * time.Millisecond)
	}
	return false
}
