package dnsserver

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"approute/internal/applog"
	"approute/internal/netutil"
)

type Server struct {
	mu            sync.RWMutex
	listen        string
	upstream      string
	iface         string
	fallbackIface string
	log           *applog.Logger

	udpConn *net.UDPConn
	tcpLn   net.Listener
	done    chan struct{}
	once    sync.Once
	wg      sync.WaitGroup
	sem     chan struct{}
}

func New(listen, upstream, iface string, log *applog.Logger) *Server {
	return &Server{
		listen:   listen,
		upstream: upstream,
		iface:    iface,
		log:      log,
		done:     make(chan struct{}),
		sem:      make(chan struct{}, 128),
	}
}

func (s *Server) SetFallbackInterface(ifname string) {
	s.mu.Lock()
	s.fallbackIface = ifname
	s.mu.Unlock()
}

func (s *Server) getFallbackInterface() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.fallbackIface
}

func (s *Server) Start() error {
	udpAddr, err := net.ResolveUDPAddr("udp4", s.listen)
	if err != nil {
		return fmt.Errorf("解析 DNS 监听地址失败: %w", err)
	}
	udpConn, err := net.ListenUDP("udp4", udpAddr)
	if err != nil {
		return fmt.Errorf("监听 DNS UDP 失败: %w", err)
	}
	s.udpConn = udpConn
	s.listen = udpConn.LocalAddr().String()
	if ln, err := net.Listen("tcp4", s.listen); err == nil {
		s.tcpLn = ln
		s.wg.Add(1)
		go s.serveTCP()
	} else if s.log != nil {
		s.log.Warnf("DNS TCP 监听不可用（仅 UDP 转发）: %v", err)
	}
	s.wg.Add(1)
	go s.serveUDP()
	if s.log != nil {
		s.log.Infof("DNS 分流服务已启动: %s -> %s via %s", s.listen, s.upstream, s.iface)
	}
	return nil
}

func (s *Server) Addr() string {
	if s.udpConn != nil {
		return s.udpConn.LocalAddr().String()
	}
	return s.listen
}

func (s *Server) Stop() {
	s.once.Do(func() {
		close(s.done)
		if s.udpConn != nil {
			_ = s.udpConn.Close()
		}
		if s.tcpLn != nil {
			_ = s.tcpLn.Close()
		}
		s.wg.Wait()
		if s.log != nil {
			s.log.Infof("DNS 分流服务已停止")
		}
	})
}

func (s *Server) serveUDP() {
	defer s.wg.Done()
	buf := make([]byte, 4096)
	for {
		n, addr, err := s.udpConn.ReadFromUDP(buf)
		if err != nil {
			select {
			case <-s.done:
				return
			default:
			}
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		query := append([]byte(nil), buf[:n]...)
		select {
		case s.sem <- struct{}{}:
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				defer func() { <-s.sem }()
				resp, err := s.exchange(query)
				if err != nil {
					if s.log != nil {
						s.log.Warnf("DNS 查询失败: %v", err)
					}
					return
				}
				_, _ = s.udpConn.WriteToUDP(resp, addr)
			}()
		default:
			// Too many in-flight queries; drop instead of blocking the TUN path.
		}
	}
}

func (s *Server) serveTCP() {
	defer s.wg.Done()
	for {
		conn, err := s.tcpLn.Accept()
		if err != nil {
			select {
			case <-s.done:
				return
			default:
			}
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		s.wg.Add(1)
		go func(c net.Conn) {
			defer s.wg.Done()
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(8 * time.Second))
			for {
				var l [2]byte
				if _, err := io.ReadFull(c, l[:]); err != nil {
					return
				}
				n := int(binary.BigEndian.Uint16(l[:]))
				if n <= 0 || n > 65535 {
					return
				}
				q := make([]byte, n)
				if _, err := io.ReadFull(c, q); err != nil {
					return
				}
				resp, err := s.exchangeTCP(q)
				if err != nil {
					return
				}
				var hdr [2]byte
				binary.BigEndian.PutUint16(hdr[:], uint16(len(resp)))
				if _, err := c.Write(append(hdr[:], resp...)); err != nil {
					return
				}
			}
		}(conn)
	}
}

func (s *Server) upstreamAddr() string {
	u := strings.TrimSpace(s.upstream)
	if _, _, err := net.SplitHostPort(u); err == nil {
		return u
	}
	return net.JoinHostPort(u, "53")
}

func (s *Server) dialer() (*net.Dialer, error) {
	if s.iface == "" {
		return &net.Dialer{Timeout: 4 * time.Second}, nil
	}
	if !netutil.InterfaceAvailable(s.iface) {
		fallback := s.getFallbackInterface()
		if fallback != "" && fallback != s.iface && netutil.InterfaceAvailable(fallback) {
			if s.log != nil {
				s.log.Warnf("DNS 出口 %s 不可用，临时改用 %s", s.iface, fallback)
			}
			return netutil.BoundDialer(fallback, 4*time.Second)
		}
		return nil, fmt.Errorf("DNS 出口网卡不可用: %s", s.iface)
	}
	return netutil.BoundDialer(s.iface, 4*time.Second)
}

func (s *Server) exchange(query []byte) ([]byte, error) {
	resp, err := s.exchangeUDP(query)
	if err != nil {
		return nil, err
	}
	if len(resp) >= 3 && resp[2]&0x02 != 0 {
		resp, err = s.exchangeTCP(query)
		if err != nil {
			return nil, err
		}
	}
	return flattenCNAME(query, resp), nil
}

func (s *Server) exchangeUDP(query []byte) ([]byte, error) {
	d, err := s.dialer()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := d.DialContext(ctx, "udp4", s.upstreamAddr())
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Write(query); err != nil {
		return nil, err
	}
	resp := make([]byte, 4096)
	n, err := conn.Read(resp)
	if err != nil {
		return nil, err
	}
	return resp[:n], nil
}

func (s *Server) exchangeTCP(query []byte) ([]byte, error) {
	d, err := s.dialer()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := d.DialContext(ctx, "tcp4", s.upstreamAddr())
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	var hdr [2]byte
	binary.BigEndian.PutUint16(hdr[:], uint16(len(query)))
	if _, err := conn.Write(append(hdr[:], query...)); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		return nil, err
	}
	n := int(binary.BigEndian.Uint16(hdr[:]))
	if n <= 0 || n > 65535 {
		return nil, fmt.Errorf("DNS TCP 响应长度非法: %d", n)
	}
	resp := make([]byte, n)
	if _, err := io.ReadFull(conn, resp); err != nil {
		return nil, err
	}
	return resp, nil
}
