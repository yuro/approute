//go:build darwin

package tun

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"

	"golang.org/x/sys/unix"
)

const (
	sysprotoControl = 2
	utunOptIfname   = 2
)

type Device struct {
	name string
	mtu  int
	fd   int
	file *os.File

	readMu  sync.Mutex
	writeMu sync.Mutex
	closeMu sync.Mutex
	closed  bool
}

func Create(mtu int) (*Device, error) {
	if mtu <= 0 {
		mtu = 1500
	}
	fd, err := unix.Socket(unix.AF_SYSTEM, unix.SOCK_DGRAM, sysprotoControl)
	if err != nil {
		return nil, fmt.Errorf("创建 utun socket 失败: %w", err)
	}
	if err := unix.SetNonblock(fd, true); err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	ctl := &unix.CtlInfo{}
	copy(ctl.Name[:], []byte("com.apple.net.utun_control"))
	if err := unix.IoctlCtlInfo(fd, ctl); err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("获取 utun control 信息失败: %w", err)
	}
	if err := unix.Connect(fd, &unix.SockaddrCtl{ID: ctl.Id, Unit: 0}); err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("连接 utun 失败: %w", err)
	}
	name, err := unix.GetsockoptString(fd, sysprotoControl, utunOptIfname)
	if err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("读取 utun 名称失败: %w", err)
	}
	f := os.NewFile(uintptr(fd), name)
	return &Device{name: name, mtu: mtu, fd: fd, file: f}, nil
}

func (d *Device) Name() string { return d.name }
func (d *Device) MTU() int     { return d.mtu }

func (d *Device) Read(p []byte) (int, error) {
	d.readMu.Lock()
	defer d.readMu.Unlock()
	buf := make([]byte, len(p)+4)
	for {
		n, err := d.file.Read(buf)
		if err != nil {
			return 0, err
		}
		if n <= 4 {
			continue
		}
		proto := binary.BigEndian.Uint32(buf[:4])
		if proto != 2 { // AF_INET only; IPv6 traffic stays on the wired route.
			continue
		}
		copied := copy(p, buf[4:n])
		if copied == 0 {
			return 0, io.ErrShortBuffer
		}
		return copied, nil
	}
}

func (d *Device) Write(p []byte) (int, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	if len(p) == 0 {
		return 0, nil
	}
	buf := make([]byte, len(p)+4)
	buf[3] = 2 // AF_INET in the last byte of the 4-byte utun header
	copy(buf[4:], p)
	if _, err := d.file.Write(buf); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (d *Device) Close() error {
	d.closeMu.Lock()
	defer d.closeMu.Unlock()
	if d.closed {
		return nil
	}
	d.closed = true
	if d.file != nil {
		err := d.file.Close()
		if errors.Is(err, os.ErrClosed) {
			return nil
		}
		return err
	}
	return nil
}
