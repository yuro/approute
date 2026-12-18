//go:build darwin && cgo

package proc

import (
	"net"
	"os"
	"strings"
	"testing"
)

func TestLookupSelfTCPSocket(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err == nil {
			defer c.Close()
			buf := make([]byte, 1)
			_, _ = c.Read(buf)
		}
	}()
	c, err := net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	local := c.LocalAddr().(*net.TCPAddr)
	remote := c.RemoteAddr().(*net.TCPAddr)
	info, ok := lookup("tcp", local.Port, remote.IP.String(), remote.Port, 0)
	if !ok {
		t.Fatalf("lookup failed for port %d", local.Port)
	}
	if info.PID != os.Getpid() {
		t.Fatalf("pid=%d, want %d", info.PID, os.Getpid())
	}
	exe, _ := os.Executable()
	if exe != "" && info.ExecPath != "" && !strings.Contains(exe, "test") {
		t.Logf("exec=%s", info.ExecPath)
	}
}

func TestBundlePath(t *testing.T) {
	cases := map[string]string{
		"/Applications/Lark.app/Contents/MacOS/Feishu": "/Applications/Lark.app",
		"/Applications/Lark.app/Contents/Frameworks/Lark Framework.framework/Versions/1/Helpers/Lark Helper.app/Contents/MacOS/Lark Helper": "/Applications/Lark.app",
		"/usr/bin/ssh": "",
	}
	for in, want := range cases {
		if got := BundlePath(in); got != want {
			t.Errorf("BundlePath(%q)=%q, want %q", in, got, want)
		}
	}
}
