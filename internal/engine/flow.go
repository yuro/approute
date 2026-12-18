package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
	"gvisor.dev/gvisor/pkg/waiter"

	"approute/internal/model"
	"approute/internal/rules"
)

type countingWriter struct {
	w      io.Writer
	record *flowRecord
	toUp   bool
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	if n > 0 {
		if c.toUp {
			c.record.addSent(int64(n))
		} else {
			c.record.addReceived(int64(n))
		}
	}
	return n, err
}

func (e *Engine) baseConnection(id, proto string, src, dst netip.AddrPort) model.Connection {
	host := net.JoinHostPort(dst.Addr().String(), strconv.Itoa(int(dst.Port())))
	return model.Connection{
		ID:          id,
		Proto:       proto,
		SrcPort:     int(src.Port()),
		Destination: host,
		DestIP:      dst.Addr().String(),
		DestPort:    int(dst.Port()),
		Status:      "connecting",
	}
}

func (e *Engine) handleTCP(ctx context.Context, req *tcp.ForwarderRequest) {
	id := req.ID()
	src, dst, ok := endpointID(id)
	if !ok {
		req.Complete(true)
		return
	}
	rec := e.baseConnection(e.nextFlowID(), "TCP", src, dst)

	if !dst.IsValid() || !dst.Addr().Is4() || dst.Addr().IsUnspecified() || dst.Addr().IsMulticast() {
		e.finishFailedTCP(ctx, req, rec, errors.New("目标地址不支持"))
		return
	}
	info := e.lookupProcess("tcp", int(src.Port()), dst.Addr().String(), int(dst.Port()))
	dec := e.decide(info, dst.Addr())
	fillConnection(&rec, info, dec)

	if dec.Interface == "" {
		e.finishFailedTCP(ctx, req, rec, errors.New("没有可用的出口网卡"))
		return
	}
	up, err := e.dial(ctx, dec.Interface, "tcp4", rec.Destination)
	if err != nil {
		e.finishFailedTCP(ctx, req, rec, fmt.Errorf("经 %s 连接 %s 失败: %w", dec.Interface, rec.Destination, err))
		return
	}

	var wq waiter.Queue
	ep, terr := req.CreateEndpoint(&wq)
	if terr != nil {
		req.Complete(true)
		_ = up.Close()
		e.recordFailure(ctx, rec, fmt.Errorf("建立 TUN 连接失败: %s", terr.String()))
		return
	}
	req.Complete(false)
	down := gonet.NewTCPConn(&wq, ep)

	rec.Status = "active"
	record := e.store.Add(rec)
	flowID := rec.ID
	closeBoth := func() {
		_ = down.Close()
		_ = up.Close()
	}
	if !e.registerFlow(flowID, closeBoth) {
		closeBoth()
		e.store.Finish(flowID, "stopped", "")
		return
	}
	defer e.unregisterFlow(flowID)
	defer closeBoth()

	errCh := make(chan error, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		buf := make([]byte, flowCopyBufferLen)
		_, err := io.CopyBuffer(&countingWriter{w: up, record: record, toUp: true}, down, buf)
		if tcpConn, ok := up.(*net.TCPConn); ok {
			_ = tcpConn.CloseWrite()
		}
		errCh <- normalizeCopyError(err)
	}()
	go func() {
		defer wg.Done()
		buf := make([]byte, flowCopyBufferLen)
		_, err := io.CopyBuffer(&countingWriter{w: down, record: record, toUp: false}, up, buf)
		_ = down.CloseWrite()
		errCh <- normalizeCopyError(err)
	}()

	firstErr := <-errCh
	if firstErr != nil {
		closeBoth()
	}
	secondErr := <-errCh
	wg.Wait()

	flowErr := firstErr
	if flowErr == nil {
		flowErr = secondErr
	}
	status := "closed"
	errText := ""
	if ctx.Err() != nil {
		status = "stopped"
	} else if flowErr != nil {
		status = "error"
		errText = flowErr.Error()
		e.logWarnf("TCP %s -> %s via %s: %s", infoLabel(info), rec.Destination, dec.Interface, errText)
	}
	e.store.Finish(flowID, status, errText)
}

func (e *Engine) finishFailedTCP(ctx context.Context, req *tcp.ForwarderRequest, rec model.Connection, err error) {
	req.Complete(true)
	e.recordFailure(ctx, rec, err)
}

func (e *Engine) recordFailure(ctx context.Context, rec model.Connection, err error) {
	if ctx.Err() != nil {
		return
	}
	now := time.Now().Format(time.RFC3339)
	rec.Status = "failed"
	rec.Error = err.Error()
	rec.StartedAt = now
	rec.LastSeen = now
	if rec.ID == "" {
		rec.ID = e.nextFlowID()
	}
	e.store.AddRecent(rec)
	appName := rec.App
	if appName == "" {
		appName = "未知应用"
	}
	e.logWarnf("%s %s -> %s via %s 失败: %v", rec.Proto, appName, rec.Destination, rec.Interface, err)
}

func (e *Engine) handleUDP(ctx context.Context, req *udp.ForwarderRequest) bool {
	id := req.ID()
	src, dst, ok := endpointID(id)
	if !ok {
		return true
	}
	var wq waiter.Queue
	ep, terr := req.CreateEndpoint(&wq)
	if terr != nil {
		e.logWarnf("创建 UDP 转发端点失败: %s", terr.String())
		return true
	}
	down := gonet.NewUDPConn(&wq, ep)
	go e.runUDP(ctx, src, dst, down)
	return true
}

func endpointID(id stack.TransportEndpointID) (src, dst netip.AddrPort, ok bool) {
	if id.RemoteAddress.Len() != 4 || id.LocalAddress.Len() != 4 {
		return netip.AddrPort{}, netip.AddrPort{}, false
	}
	src = netip.AddrPortFrom(netip.AddrFrom4(id.RemoteAddress.As4()), id.RemotePort)
	dst = netip.AddrPortFrom(netip.AddrFrom4(id.LocalAddress.As4()), id.LocalPort)
	return src, dst, true
}

func (e *Engine) runUDP(ctx context.Context, src, dst netip.AddrPort, down *gonet.UDPConn) {
	rec := e.baseConnection(e.nextFlowID(), "UDP", src, dst)
	if !dst.IsValid() || !dst.Addr().Is4() || dst.Addr().IsUnspecified() || dst.Addr().IsMulticast() {
		_ = down.Close()
		e.recordFailure(ctx, rec, errors.New("目标地址不支持"))
		return
	}
	info := e.lookupProcess("udp", int(src.Port()), dst.Addr().String(), int(dst.Port()))
	dec := e.decide(info, dst.Addr())
	fillConnection(&rec, info, dec)
	if dec.Interface == "" {
		_ = down.Close()
		e.recordFailure(ctx, rec, errors.New("没有可用的出口网卡"))
		return
	}
	up, err := e.dial(ctx, dec.Interface, "udp4", rec.Destination)
	if err != nil {
		_ = down.Close()
		e.recordFailure(ctx, rec, fmt.Errorf("经 %s 连接 %s 失败: %w", dec.Interface, rec.Destination, err))
		return
	}
	upConn, ok := up.(*net.UDPConn)
	if !ok {
		_ = up.Close()
		_ = down.Close()
		e.recordFailure(ctx, rec, errors.New("UDP 上游连接类型异常"))
		return
	}

	rec.Status = "active"
	record := e.store.Add(rec)
	flowID := rec.ID
	var closeOnce sync.Once
	closeBoth := func() {
		closeOnce.Do(func() {
			_ = down.Close()
			_ = upConn.Close()
		})
	}
	if !e.registerFlow(flowID, closeBoth) {
		closeBoth()
		e.store.Finish(flowID, "stopped", "")
		return
	}
	defer e.unregisterFlow(flowID)
	defer closeBoth()

	flowDone := make(chan struct{})
	var idle atomic.Bool
	var errMu sync.Mutex
	var firstErr error
	recordErr := func(err error) {
		err = normalizeCopyError(err)
		if err == nil || ctx.Err() != nil {
			return
		}
		errMu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		errMu.Unlock()
	}

	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-flowDone:
				return
			case <-ctx.Done():
				closeBoth()
				return
			case <-ticker.C:
				if time.Since(time.Unix(0, record.lastSeen.Load())) >= udpIdleTimeout {
					idle.Store(true)
					closeBoth()
					return
				}
			}
		}
	}()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		buf := make([]byte, flowCopyBufferLen)
		for {
			n, err := down.Read(buf)
			if err != nil {
				recordErr(err)
				closeBoth()
				return
			}
			if n == 0 {
				continue
			}
			record.addSent(int64(n))
			if _, err := upConn.Write(buf[:n]); err != nil {
				recordErr(err)
				closeBoth()
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		buf := make([]byte, flowCopyBufferLen)
		for {
			n, err := upConn.Read(buf)
			if err != nil {
				recordErr(err)
				closeBoth()
				return
			}
			if n == 0 {
				continue
			}
			record.addReceived(int64(n))
			if _, err := down.Write(buf[:n]); err != nil {
				recordErr(err)
				closeBoth()
				return
			}
		}
	}()
	wg.Wait()
	close(flowDone)

	errMu.Lock()
	flowErr := firstErr
	errMu.Unlock()

	status := "closed"
	errText := ""
	if ctx.Err() != nil {
		status = "stopped"
	} else if idle.Load() {
		status = "closed"
	} else if flowErr != nil {
		status = "error"
		errText = flowErr.Error()
		e.logWarnf("UDP %s -> %s via %s: %s", infoLabel(info), rec.Destination, dec.Interface, errText)
	}
	e.store.Finish(flowID, status, errText)
}

func normalizeCopyError(err error) error {
	if err == nil || errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) || errors.Is(err, os.ErrClosed) {
		return nil
	}
	return err
}

func fillConnection(rec *model.Connection, info rules.ProcessInfo, dec rules.Decision) {
	rec.App = dec.App
	if rec.App == "" {
		if info.Name != "" {
			rec.App = info.Name
		} else {
			rec.App = "未知应用"
		}
	}
	rec.AppPath = info.BundlePath
	if rec.AppPath == "" {
		rec.AppPath = info.ExecPath
	}
	rec.BundleID = info.BundleID
	rec.PID = info.PID
	rec.Interface = dec.Interface
	rec.Rule = dec.Rule
	rec.Reason = dec.Reason
}

func infoLabel(info rules.ProcessInfo) string {
	if info.Name != "" {
		return info.Name
	}
	return "未知应用"
}
