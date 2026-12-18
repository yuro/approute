package dnsserver

import (
	"net"
	"testing"
	"time"
)

func startFakeDNS(t *testing.T) (string, func()) {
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
			// Echo a minimal "response" with QR=1 set, same ID and bytes.
			resp := append([]byte(nil), buf[:n]...)
			if len(resp) >= 3 {
				resp[2] |= 0x80
			}
			_, _ = conn.WriteToUDP(resp, addr)
		}
	}()
	return conn.LocalAddr().String(), func() { _ = conn.Close() }
}

func TestForwardUDP(t *testing.T) {
	upstream, stop := startFakeDNS(t)
	defer stop()
	s := New("127.0.0.1:0", upstream, "", nil)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	defer s.Stop()

	c, err := net.Dial("udp4", s.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(2 * time.Second))
	q := []byte{0x12, 0x34, 0x01, 0x00, 0x00, 0x01}
	if _, err := c.Write(q); err != nil {
		t.Fatal(err)
	}
	resp := make([]byte, 256)
	n, err := c.Read(resp)
	if err != nil {
		t.Fatal(err)
	}
	if n != len(q) || resp[0] != 0x12 || resp[2]&0x80 == 0 {
		t.Fatalf("unexpected response: %x", resp[:n])
	}
}
