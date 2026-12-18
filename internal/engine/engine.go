package engine

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"

	"approute/internal/applog"
	"approute/internal/dnsserver"
	"approute/internal/model"
	"approute/internal/netutil"
	"approute/internal/proc"
	"approute/internal/rules"
	apptun "approute/internal/tun"
)

const (
	nicID             = tcpip.NICID(1)
	channelQueueSize  = 1024
	maxTCPInFlight    = 1024
	udpIdleTimeout    = 120 * time.Second
	outboundTimeout   = 8 * time.Second
	flowCopyBufferLen = 64 * 1024
)

type LookupFunc func(proto string, srcPort int, dstIP string, dstPort int) (rules.ProcessInfo, bool)
type DialerFunc func(ifname string, timeout time.Duration) (*net.Dialer, error)
type DialFunc func(ctx context.Context, ifname, network, addr string) (net.Conn, error)
type AvailableFunc func(ifname string) bool

type RuntimeInfo struct {
	Running     bool
	TUNName     string
	StartedAt   time.Time
	DNSListen   string
	Warnings    []string
	Connections int
}

type Engine struct {
	log       *applog.Logger
	statePath string
	rules     *rules.Engine
	store     *Store

	lookupFn    LookupFunc
	dialerFn    DialerFunc
	dialFn      DialFunc
	availableFn AvailableFunc
	onFatal     func(error)

	mu            sync.Mutex
	dev           *apptun.Device
	stack         *stack.Stack
	linkEP        *channel.Endpoint
	dns           *dnsserver.Server
	cancel        context.CancelFunc
	ctx           context.Context
	wg            sync.WaitGroup
	startedAt     time.Time
	tunName       string
	resolverFiles []string
	routesAdded   bool
	dnsListen     string
	warnings      []string
	state         model.State

	flowSeq atomic.Uint64
	flowsMu sync.Mutex
	flows   map[string]func()
}

func New(log *applog.Logger, statePath string, cfg model.Config) *Engine {
	return &Engine{
		log:         log,
		statePath:   statePath,
		rules:       rules.New(cfg),
		store:       NewStore(),
		lookupFn:    wrapProcLookup(proc.Lookup),
		dialerFn:    netutil.BoundDialer,
		availableFn: netutil.InterfaceAvailable,
		flows:       make(map[string]func()),
	}
}

func wrapProcLookup(fn func(string, int, string, int) (rules.ProcessInfo, bool)) LookupFunc {
	return func(proto string, srcPort int, dstIP string, dstPort int) (rules.ProcessInfo, bool) {
		return fn(proto, srcPort, dstIP, dstPort)
	}
}

func (e *Engine) SetFatalHandler(fn func(error)) {
	e.mu.Lock()
	e.onFatal = fn
	e.mu.Unlock()
}

func (e *Engine) UpdateConfig(cfg model.Config) {
	e.rules.Update(cfg)
	e.mu.Lock()
	dnsSrv := e.dns
	e.mu.Unlock()
	if dnsSrv != nil {
		dnsSrv.SetFallbackInterface(dnsFallbackInterface(cfg))
	}
}

func dnsFallbackInterface(cfg model.Config) string {
	fallback := cfg.FallbackInterface
	if fallback == cfg.DNS.Interface {
		fallback = cfg.DefaultInterface
	}
	return fallback
}

func (e *Engine) Store() *Store {
	return e.store
}

func (e *Engine) Runtime() RuntimeInfo {
	e.mu.Lock()
	defer e.mu.Unlock()
	running := e.dev != nil && e.cancel != nil
	warnings := append([]string(nil), e.warnings...)
	return RuntimeInfo{
		Running:     running,
		TUNName:     e.tunName,
		StartedAt:   e.startedAt,
		DNSListen:   e.dnsListen,
		Warnings:    warnings,
		Connections: e.store.Count(),
	}
}

func (e *Engine) Start(cfg model.Config) error {
	e.mu.Lock()
	if e.dev != nil || e.cancel != nil {
		e.mu.Unlock()
		return errors.New("分流已经在运行")
	}
	e.mu.Unlock()

	if e.log != nil {
		e.log.Infof("准备启动分流: 默认=%s 回退=%s", cfg.DefaultInterface, cfg.FallbackInterface)
	}
	if !e.availableFn(cfg.DefaultInterface) && !e.availableFn(cfg.FallbackInterface) {
		return fmt.Errorf("网卡 %s 和 %s 都不可用，无法启动分流", cfg.DefaultInterface, cfg.FallbackInterface)
	}
	conflicts, err := netutil.RouteConflicts("")
	if err != nil {
		return fmt.Errorf("检查现有路由失败: %w", err)
	}
	if len(conflicts) > 0 {
		return fmt.Errorf("检测到其他 VPN/TUN 路由: %s；请先关闭其他 TUN 代理", strings.Join(conflicts, "; "))
	}

	dev, err := apptun.Create(cfg.TUNMTU)
	if err != nil {
		if os.Geteuid() != 0 {
			return fmt.Errorf("创建 TUN 需要管理员权限（后台服务需以 root 运行）: %w", err)
		}
		return err
	}
	cleanupDev := true
	defer func() {
		if cleanupDev {
			_ = dev.Close()
		}
	}()
	if err := netutil.ConfigureTUN(dev.Name(), cfg.TUNAddress, cfg.TUNMTU); err != nil {
		return err
	}

	now := time.Now()
	st := model.State{
		Running:   true,
		PID:       os.Getpid(),
		TUNName:   dev.Name(),
		StartedAt: now,
	}
	if err := e.saveState(st); err != nil {
		return fmt.Errorf("写入状态文件失败: %w", err)
	}
	state := st

	ctx, cancel := context.WithCancel(context.Background())
	s, linkEP, err := e.buildStack(ctx, cfg)
	if err != nil {
		cancel()
		e.clearState()
		return err
	}
	e.rules.Update(cfg)
	e.store.FinishAll("restarted", "引擎重新启动")

	var fatalOnce sync.Once
	notifyFatal := func(err error) {
		fatalOnce.Do(func() {
			if e.log != nil {
				e.log.Errorf("分流引擎异常: %v", err)
			}
			e.mu.Lock()
			handler := e.onFatal
			e.mu.Unlock()
			if handler != nil {
				go handler(err)
			}
		})
	}

	// Publish the stack so packet pump goroutines and flow handlers see a
	// consistent running state.
	e.mu.Lock()
	e.dev = dev
	e.stack = s
	e.linkEP = linkEP
	e.cancel = cancel
	e.ctx = ctx
	e.startedAt = now
	e.tunName = dev.Name()
	e.resolverFiles = nil
	e.routesAdded = false
	e.dnsListen = ""
	e.warnings = nil
	e.flows = make(map[string]func())
	e.state = state
	e.mu.Unlock()
	cleanupDev = false

	e.wg.Add(2)
	go func() {
		defer e.wg.Done()
		if err := e.pumpTUN(ctx, dev, linkEP); err != nil && ctx.Err() == nil {
			notifyFatal(err)
		}
	}()
	go func() {
		defer e.wg.Done()
		e.pumpStack(ctx, dev, linkEP)
	}()

	rollback := func(cause error) error {
		if routeErr := netutil.DeleteTrafficRoutes(dev.Name()); routeErr != nil && e.log != nil {
			e.log.Warnf("回滚路由失败: %v", routeErr)
		}
		if len(state.ScopedDefaultInterfaces) > 0 {
			if routeErr := netutil.RemoveScopedDefaults(state.ScopedDefaultInterfaces); routeErr != nil && e.log != nil {
				e.log.Warnf("回滚接口作用域路由失败: %v", routeErr)
			}
		}
		if len(state.ResolverFiles) > 0 {
			netutil.RemoveResolverFiles(state.ResolverFiles)
			netutil.FlushDNSCache()
		}
		cancel()
		e.closeAllFlows()
		_ = dev.Close()
		s.Close()
		s.Wait()
		e.clearState()
		e.mu.Lock()
		e.dev = nil
		e.stack = nil
		e.linkEP = nil
		e.cancel = nil
		e.ctx = nil
		e.startedAt = time.Time{}
		e.tunName = ""
		e.resolverFiles = nil
		e.routesAdded = false
		e.dnsListen = ""
		e.warnings = nil
		e.mu.Unlock()
		e.wg.Wait()
		return cause
	}

	if cfg.DNS.Enabled {
		dnsSrv := dnsserver.New(cfg.DNS.Listen, cfg.DNS.Upstream, cfg.DNS.Interface, e.log)
		dnsSrv.SetFallbackInterface(dnsFallbackInterface(cfg))
		if err := dnsSrv.Start(); err != nil {
			return rollback(err)
		}
		files, warnings, err := netutil.InstallResolvers(cfg.DNS.Suffixes, dnsSrv.Addr())
		if err != nil {
			dnsSrv.Stop()
			return rollback(fmt.Errorf("安装 DNS 分流配置失败: %w", err))
		}
		netutil.FlushDNSCache()
		state.ResolverFiles = files
		if err := e.saveState(state); err != nil {
			dnsSrv.Stop()
			return rollback(fmt.Errorf("写入状态文件失败: %w", err))
		}
		e.mu.Lock()
		e.dns = dnsSrv
		e.dnsListen = dnsSrv.Addr()
		e.resolverFiles = files
		e.warnings = append([]string(nil), warnings...)
		e.state = state
		e.mu.Unlock()
		for _, w := range warnings {
			if e.log != nil {
				e.log.Warnf("%s", w)
			}
		}
	}

	ifaces := configuredInterfaces(cfg)
	scopedDefaults, err := netutil.EnsureScopedDefaults(ifaces)
	if err != nil {
		e.stopDNSAndResolvers(state)
		return rollback(err)
	}
	state.ScopedDefaultInterfaces = scopedDefaults
	if err := e.saveState(state); err != nil {
		e.stopDNSAndResolvers(state)
		return rollback(fmt.Errorf("写入状态文件失败: %w", err))
	}
	e.mu.Lock()
	e.state = state
	e.mu.Unlock()
	if e.log != nil && len(scopedDefaults) > 0 {
		e.log.Infof("已添加接口作用域默认路由: %s", strings.Join(scopedDefaults, ", "))
	}

	if err := netutil.AddTrafficRoutes(dev.Name()); err != nil {
		e.stopDNSAndResolvers(state)
		return rollback(err)
	}
	state.RoutesAdded = true
	if err := e.saveState(state); err != nil {
		_ = netutil.DeleteTrafficRoutes(dev.Name())
		e.stopDNSAndResolvers(state)
		return rollback(fmt.Errorf("写入状态文件失败: %w", err))
	}
	e.mu.Lock()
	e.routesAdded = true
	e.state = state
	e.mu.Unlock()

	if err := e.probeOutboundInterfaces(ifaces); err != nil {
		e.stopDNSAndResolvers(state)
		return rollback(err)
	}

	if e.log != nil {
		e.log.Infof("分流已启动: TUN=%s 默认=%s 回退=%s", dev.Name(), cfg.DefaultInterface, cfg.FallbackInterface)
		if cfg.DNS.Enabled {
			e.log.Infof("DNS 分流: %s -> %s via %s (%d 个后缀)", cfg.DNS.Listen, cfg.DNS.Upstream, cfg.DNS.Interface, len(cfg.DNS.Suffixes))
		}
	}
	return nil
}

func (e *Engine) stopDNSAndResolvers(st model.State) {
	e.mu.Lock()
	dnsSrv := e.dns
	e.dns = nil
	e.mu.Unlock()
	if dnsSrv != nil {
		dnsSrv.Stop()
	}
	if len(st.ResolverFiles) > 0 {
		netutil.RemoveResolverFiles(st.ResolverFiles)
		netutil.FlushDNSCache()
	}
}

func (e *Engine) Stop() error {
	e.mu.Lock()
	dev := e.dev
	s := e.stack
	ep := e.linkEP
	cancel := e.cancel
	dnsSrv := e.dns
	tunName := e.tunName
	resolvers := append([]string(nil), e.resolverFiles...)
	routesAdded := e.routesAdded
	state := e.state
	scopedDefaults := append([]string(nil), state.ScopedDefaultInterfaces...)
	e.mu.Unlock()

	if dev == nil && s == nil && dnsSrv == nil && cancel == nil {
		return nil
	}

	var errs []string
	if routesAdded && tunName != "" {
		if err := netutil.DeleteTrafficRoutes(tunName); err != nil {
			errs = append(errs, "删除路由失败: "+err.Error())
		}
	}
	if len(scopedDefaults) > 0 {
		if err := netutil.RemoveScopedDefaults(scopedDefaults); err != nil {
			errs = append(errs, "删除接口作用域默认路由失败: "+err.Error())
		}
	}
	if len(resolvers) > 0 {
		netutil.RemoveResolverFiles(resolvers)
		netutil.FlushDNSCache()
	}
	if dnsSrv != nil {
		dnsSrv.Stop()
	}

	if cancel != nil {
		cancel()
	}
	e.closeAllFlows()
	if dev != nil {
		_ = dev.Close()
	}
	if s != nil {
		s.Close()
		s.Wait()
	}
	if ep != nil {
		ep.Close()
	}
	e.wg.Wait()
	e.store.FinishAll("stopped", "")

	e.mu.Lock()
	e.dev = nil
	e.stack = nil
	e.linkEP = nil
	e.dns = nil
	e.cancel = nil
	e.ctx = nil
	e.dnsListen = ""
	e.routesAdded = false
	e.resolverFiles = nil
	e.warnings = nil
	e.tunName = ""
	e.mu.Unlock()

	if len(errs) > 0 {
		state.RoutesAdded = routesAdded
		_ = e.saveState(state)
		return errors.New(strings.Join(errs, "; "))
	}
	e.clearState()
	if e.log != nil {
		e.log.Infof("分流已停止，流量已恢复系统默认路由")
	}
	return nil
}

func (e *Engine) saveState(st model.State) error {
	if e.statePath == "" {
		return nil
	}
	return netutil.SaveState(e.statePath, st)
}

func (e *Engine) clearState() {
	if e.statePath != "" {
		netutil.RemoveState(e.statePath)
	}
}

func (e *Engine) nextFlowID() string {
	return fmt.Sprintf("f%d", e.flowSeq.Add(1))
}

func (e *Engine) registerFlow(id string, closeFn func()) bool {
	e.flowsMu.Lock()
	defer e.flowsMu.Unlock()
	e.mu.Lock()
	ctx := e.ctx
	e.mu.Unlock()
	if ctx != nil && ctx.Err() != nil {
		return false
	}
	e.flows[id] = closeFn
	return true
}

func (e *Engine) unregisterFlow(id string) {
	e.flowsMu.Lock()
	delete(e.flows, id)
	e.flowsMu.Unlock()
}

func (e *Engine) closeAllFlows() {
	e.flowsMu.Lock()
	closers := make([]func(), 0, len(e.flows))
	for _, fn := range e.flows {
		closers = append(closers, fn)
	}
	e.flows = make(map[string]func())
	e.flowsMu.Unlock()
	for _, fn := range closers {
		if fn != nil {
			fn()
		}
	}
}

func (e *Engine) pumpTUN(ctx context.Context, dev *apptun.Device, ep *channel.Endpoint) error {
	buf := make([]byte, 65536)
	for {
		n, err := dev.Read(buf)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, os.ErrClosed) || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return fmt.Errorf("读取 TUN 失败: %w", err)
		}
		if n < header.IPv4MinimumSize {
			continue
		}
		pkt := make([]byte, n)
		copy(pkt, buf[:n])
		pb := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(pkt)})
		ep.InjectInbound(header.IPv4ProtocolNumber, pb)
		pb.DecRef()
	}
}

func (e *Engine) pumpStack(ctx context.Context, dev *apptun.Device, ep *channel.Endpoint) {
	for {
		pkt := ep.ReadContext(ctx)
		if pkt == nil {
			return
		}
		view := pkt.ToView()
		data := view.AsSlice()
		if len(data) > 0 {
			if _, err := dev.Write(data); err != nil {
				if ctx.Err() == nil && e.log != nil {
					e.log.Warnf("写入 TUN 失败: %v", err)
				}
			}
		}
		view.Release()
		pkt.DecRef()
	}
}

func (e *Engine) newDialer(ifname string) (*net.Dialer, error) {
	return e.dialerFn(ifname, outboundTimeout)
}

func (e *Engine) dial(ctx context.Context, ifname, network, addr string) (net.Conn, error) {
	if e.dialFn != nil {
		return e.dialFn(ctx, ifname, network, addr)
	}
	d, err := e.newDialer(ifname)
	if err != nil {
		return nil, err
	}
	return d.DialContext(ctx, network, addr)
}

func (e *Engine) buildStack(ctx context.Context, cfg model.Config) (*stack.Stack, *channel.Endpoint, error) {
	tunAddr, err := netip.ParseAddr(cfg.TUNAddress)
	if err != nil || !tunAddr.Is4() {
		return nil, nil, fmt.Errorf("TUN 地址不合法: %q", cfg.TUNAddress)
	}
	linkEP := channel.New(channelQueueSize, uint32(cfg.TUNMTU), "")
	s := stack.New(stack.Options{
		NetworkProtocols:   []stack.NetworkProtocolFactory{ipv4.NewProtocol},
		TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol},
	})
	if terr := s.CreateNIC(nicID, linkEP); terr != nil {
		return nil, nil, fmt.Errorf("初始化 TUN 协议栈失败: %s", terr.String())
	}
	protoAddr := tcpip.ProtocolAddress{
		Protocol: ipv4.ProtocolNumber,
		AddressWithPrefix: tcpip.AddressWithPrefix{
			Address:   tcpip.AddrFrom4(tunAddr.As4()),
			PrefixLen: 32,
		},
	}
	if terr := s.AddProtocolAddress(nicID, protoAddr, stack.AddressProperties{}); terr != nil {
		s.Destroy()
		return nil, nil, fmt.Errorf("设置 TUN 地址失败: %s", terr.String())
	}
	s.SetRouteTable([]tcpip.Route{{
		Destination: header.IPv4EmptySubnet,
		NIC:         nicID,
	}})
	_ = s.SetPromiscuousMode(nicID, true)
	_ = s.SetSpoofing(nicID, true)

	tcpForwarder := tcp.NewForwarder(s, 0, maxTCPInFlight, func(req *tcp.ForwarderRequest) {
		e.handleTCP(ctx, req)
	})
	udpForwarder := udp.NewForwarder(s, func(req *udp.ForwarderRequest) bool {
		return e.handleUDP(ctx, req)
	})
	s.SetTransportProtocolHandler(tcp.ProtocolNumber, tcpForwarder.HandlePacket)
	s.SetTransportProtocolHandler(udp.ProtocolNumber, udpForwarder.HandlePacket)
	return s, linkEP, nil
}

func (e *Engine) decide(info rules.ProcessInfo, dest netip.Addr) rules.Decision {
	return e.rules.Decide(info, dest, e.availableFn)
}

func (e *Engine) lookupProcess(proto string, srcPort int, dstIP string, dstPort int) rules.ProcessInfo {
	info, _ := e.lookupFn(proto, srcPort, dstIP, dstPort)
	return info
}

func (e *Engine) probeOutboundInterfaces(ifaces []string) error {
	type probeResult struct {
		ifname string
		err    error
	}
	results := make(chan probeResult, len(ifaces))
	count := 0
	for _, ifname := range ifaces {
		if ifname == "" || !e.availableFn(ifname) {
			continue
		}
		count++
		go func(name string) {
			ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
			defer cancel()
			conn, err := e.dial(ctx, name, "tcp4", "223.5.5.5:443")
			if err == nil {
				_ = conn.Close()
			}
			results <- probeResult{ifname: name, err: err}
		}(ifname)
	}
	if count == 0 {
		return errors.New("启动自检失败：没有可用的出口网卡")
	}
	var failed []string
	for i := 0; i < count; i++ {
		result := <-results
		if result.err != nil {
			failed = append(failed, fmt.Sprintf("%s: %v", result.ifname, result.err))
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("启动自检失败，已回滚 TUN 路由: %s", strings.Join(failed, "; "))
	}
	return nil
}

func (e *Engine) logInfof(format string, args ...any) {
	if e.log != nil {
		e.log.Infof(format, args...)
	}
}

func (e *Engine) logWarnf(format string, args ...any) {
	if e.log != nil {
		e.log.Warnf(format, args...)
	}
}

// RecoverStaleState cleans up routes and resolver files left by a previous
// daemon that exited without a normal Stop. It refuses to touch state owned by
// another live AppRoute process.
func RecoverStaleState(statePath string, log *applog.Logger) ([]string, error) {
	st, err := netutil.LoadState(statePath)
	if err != nil {
		return nil, fmt.Errorf("读取旧状态失败: %w", err)
	}
	if !st.Running && st.TUNName == "" && len(st.ResolverFiles) == 0 && len(st.ScopedDefaultInterfaces) == 0 {
		return nil, nil
	}
	if st.PID > 0 && st.PID != os.Getpid() && netutil.PIDAlive(st.PID) {
		return nil, fmt.Errorf("检测到另一个 AppRoute 进程仍在运行 (PID %d)", st.PID)
	}
	var warnings []string
	if st.TUNName != "" {
		if err := netutil.DeleteTrafficRoutes(st.TUNName); err != nil {
			warnings = append(warnings, "恢复旧路由失败: "+err.Error())
		}
	}
	if len(st.ScopedDefaultInterfaces) > 0 {
		if err := netutil.RemoveScopedDefaults(st.ScopedDefaultInterfaces); err != nil {
			warnings = append(warnings, "恢复接口作用域默认路由失败: "+err.Error())
		}
	}
	removedAny := false
	if len(st.ResolverFiles) > 0 {
		netutil.RemoveResolverFiles(st.ResolverFiles)
		removedAny = true
	}
	if files, err := netutil.CleanupManagedResolvers(); err == nil && len(files) > 0 {
		removedAny = true
	} else if err != nil {
		warnings = append(warnings, "清理旧 DNS 配置失败: "+err.Error())
	}
	if removedAny {
		netutil.FlushDNSCache()
	}
	if len(warnings) == 0 {
		netutil.RemoveState(statePath)
	} else if st.TUNName != "" {
		_ = netutil.SaveState(statePath, model.State{
			TUNName:                 st.TUNName,
			RoutesAdded:             st.RoutesAdded,
			ScopedDefaultInterfaces: st.ScopedDefaultInterfaces,
		})
	}
	if log != nil {
		log.Warnf("已恢复上次异常退出遗留的网络状态: tun=%s", st.TUNName)
		for _, w := range warnings {
			log.Warnf("%s", w)
		}
	}
	return warnings, nil
}
