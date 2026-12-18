package netutil

import (
	"fmt"
	"net"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func BindControl(ifname string) (func(network, address string, c syscall.RawConn) error, error) {
	iface, err := net.InterfaceByName(ifname)
	if err != nil {
		return nil, fmt.Errorf("网卡不存在或不可用 %s: %w", ifname, err)
	}
	idx := iface.Index
	return func(network, address string, c syscall.RawConn) error {
		var sockErr error
		err := c.Control(func(fd uintptr) {
			if strings.HasSuffix(network, "6") {
				sockErr = unix.SetsockoptInt(int(fd), unix.IPPROTO_IPV6, unix.IPV6_BOUND_IF, idx)
			} else {
				sockErr = unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_BOUND_IF, idx)
			}
		})
		if err != nil {
			return err
		}
		return sockErr
	}, nil
}

func BoundDialer(ifname string, timeout time.Duration) (*net.Dialer, error) {
	ctrl, err := BindControl(ifname)
	if err != nil {
		return nil, err
	}
	return &net.Dialer{
		Timeout: timeout,
		Control: ctrl,
	}, nil
}

type BindProbe struct {
	Interface string `json:"interface"`
	Target    string `json:"target"`
	LocalAddr string `json:"local_addr,omitempty"`
	Remote    string `json:"remote,omitempty"`
	ConnectMS int64  `json:"connect_ms"`
	OK        bool   `json:"ok"`
	Error     string `json:"error,omitempty"`
}

func ProbeBind(ifname, target string, timeout time.Duration) BindProbe {
	res := BindProbe{Interface: ifname, Target: target}
	d, err := BoundDialer(ifname, timeout)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	start := time.Now()
	conn, err := d.Dial("tcp4", target)
	res.ConnectMS = time.Since(start).Milliseconds()
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer conn.Close()
	res.OK = true
	if conn.LocalAddr() != nil {
		res.LocalAddr = conn.LocalAddr().String()
	}
	if conn.RemoteAddr() != nil {
		res.Remote = conn.RemoteAddr().String()
	}
	return res
}
