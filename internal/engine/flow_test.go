package engine

import (
	"context"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"

	"approute/internal/config"
	"approute/internal/model"
	"approute/internal/rules"
)

func newClientStack(t *testing.T) (*stack.Stack, *channel.Endpoint) {
	t.Helper()
	ep := channel.New(512, 1500, "")
	s := stack.New(stack.Options{
		NetworkProtocols:   []stack.NetworkProtocolFactory{ipv4.NewProtocol},
		TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol},
	})
	if err := s.CreateNIC(1, ep); err != nil {
		t.Fatalf("CreateNIC: %v", err)
	}
	addr := tcpip.ProtocolAddress{
		Protocol: ipv4.ProtocolNumber,
		AddressWithPrefix: tcpip.AddressWithPrefix{
			Address:   tcpip.AddrFrom4([4]byte{10, 255, 0, 2}),
			PrefixLen: 32,
		},
	}
	if err := s.AddProtocolAddress(1, addr, stack.AddressProperties{}); err != nil {
		t.Fatalf("AddProtocolAddress: %v", err)
	}
	s.SetRouteTable([]tcpip.Route{{
		Destination: header.IPv4EmptySubnet,
		NIC:         1,
	}})
	return s, ep
}

func pumpTestPackets(ctx context.Context, src, dst *channel.Endpoint, wg *sync.WaitGroup) {
	defer wg.Done()
	for {
		pkt := src.ReadContext(ctx)
		if pkt == nil {
			return
		}
		view := pkt.ToView()
		data := view.ToSlice()
		view.Release()
		pkt.DecRef()
		if len(data) == 0 {
			continue
		}
		pb := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(data)})
		dst.InjectInbound(header.IPv4ProtocolNumber, pb)
		pb.DecRef()
	}
}

func startTCPEcho(t *testing.T) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = io.Copy(c, c)
			}(conn)
		}
	}()
	return ln.Addr().String(), func() { _ = ln.Close() }
}

func startUDPEcho(t *testing.T) (string, func()) {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		buf := make([]byte, 2048)
		for {
			n, addr, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			_, _ = conn.WriteToUDP(buf[:n], addr)
		}
	}()
	return conn.LocalAddr().String(), func() { _ = conn.Close() }
}

func setupFlowTest(t *testing.T, dialTarget string) (*Engine, *stack.Stack, context.Context, context.CancelFunc, *[]string, *sync.Mutex) {
	t.Helper()
	cfg := config.Default()
	cfg.TUNAddress = "10.255.0.1"
	cfg.TUNMTU = 1400
	cfg.DefaultInterface = "en9"
	cfg.FallbackInterface = "en0"
	cfg.Rules = []model.Rule{{App: "/Applications/Lark.app", Interface: "en0", Enabled: true}}

	e := New(nil, "", cfg)
	e.availableFn = func(string) bool { return true }
	e.lookupFn = func(proto string, srcPort int, dstIP string, dstPort int) (rules.ProcessInfo, bool) {
		return rules.ProcessInfo{
			PID:        1234,
			ExecPath:   "/Applications/Lark.app/Contents/MacOS/Feishu",
			BundlePath: "/Applications/Lark.app",
			BundleID:   "com.electron.lark",
			Name:       "Lark",
		}, true
	}
	ifaces := []string{}
	ifaceMu := &sync.Mutex{}
	e.dialFn = func(ctx context.Context, ifname, network, addr string) (net.Conn, error) {
		ifaceMu.Lock()
		ifaces = append(ifaces, ifname)
		ifaceMu.Unlock()
		var d net.Dialer
		return d.DialContext(ctx, network, dialTarget)
	}

	ctx, cancel := context.WithCancel(context.Background())
	serverStack, serverEP, err := e.buildStack(ctx, cfg)
	if err != nil {
		cancel()
		t.Fatalf("buildStack: %v", err)
	}
	clientStack, clientEP := newClientStack(t)
	var wg sync.WaitGroup
	wg.Add(2)
	go pumpTestPackets(ctx, clientEP, serverEP, &wg)
	go pumpTestPackets(ctx, serverEP, clientEP, &wg)
	t.Cleanup(func() {
		cancel()
		clientStack.Destroy()
		serverStack.Destroy()
		wg.Wait()
	})
	return e, clientStack, ctx, cancel, &ifaces, ifaceMu
}

func TestTCPForwardingUsesAppRuleInterface(t *testing.T) {
	echoAddr, stop := startTCPEcho(t)
	defer stop()
	e, clientStack, _, _, ifaces, mu := setupFlowTest(t, echoAddr)
	_ = e

	dst := tcpip.FullAddress{
		Addr: tcpip.AddrFrom4([4]byte{203, 0, 113, 10}),
		Port: 443,
	}
	conn, err := gonet.DialTCP(clientStack, dst, ipv4.ProtocolNumber)
	if err != nil {
		t.Fatalf("DialTCP: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Write([]byte("hello-approute")); err != nil {
		t.Fatalf("write: %v", err)
	}
	buf := make([]byte, len("hello-approute"))
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(buf) != "hello-approute" {
		t.Fatalf("got %q", string(buf))
	}
	mu.Lock()
	defer mu.Unlock()
	if len(*ifaces) == 0 || (*ifaces)[0] != "en0" {
		t.Fatalf("dial interfaces=%v, want en0", *ifaces)
	}
}

func TestUDPForwardingUsesAppRuleInterface(t *testing.T) {
	echoAddr, stop := startUDPEcho(t)
	defer stop()
	_, clientStack, _, _, ifaces, mu := setupFlowTest(t, echoAddr)

	dst := tcpip.FullAddress{
		Addr: tcpip.AddrFrom4([4]byte{203, 0, 113, 20}),
		Port: 443,
	}
	conn, err := gonet.DialUDP(clientStack, nil, &dst, ipv4.ProtocolNumber)
	if err != nil {
		t.Fatalf("DialUDP: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Write([]byte("udp-approute")); err != nil {
		t.Fatalf("write: %v", err)
	}
	buf := make([]byte, 64)
	n, err := conn.Read(buf)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(buf[:n]) != "udp-approute" {
		t.Fatalf("got %q", string(buf[:n]))
	}
	mu.Lock()
	defer mu.Unlock()
	if len(*ifaces) == 0 || (*ifaces)[0] != "en0" {
		t.Fatalf("dial interfaces=%v, want en0", *ifaces)
	}
}
