package netutil

import (
	"testing"

	"approute/internal/model"
)

func TestIsUsableEgress(t *testing.T) {
	cases := []struct {
		name string
		info model.InterfaceInfo
		want bool
	}{
		{
			name: "wifi with ipv4 and gateway",
			info: model.InterfaceInfo{Name: "en0", Up: true, IPv4: "172.16.41.156", Gateway: "172.16.40.1"},
			want: true,
		},
		{
			name: "down interface",
			info: model.InterfaceInfo{Name: "en1", Up: false, IPv4: "192.168.1.2", Gateway: "192.168.1.1"},
			want: false,
		},
		{
			name: "no ipv4",
			info: model.InterfaceInfo{Name: "en2", Up: true},
			want: false,
		},
		{
			name: "no gateway",
			info: model.InterfaceInfo{Name: "en3", Up: true, IPv4: "192.168.1.2"},
			want: false,
		},
		{
			name: "link local address",
			info: model.InterfaceInfo{Name: "en4", Up: true, IPv4: "169.254.10.20", Gateway: "169.254.1.1"},
			want: false,
		},
		{
			name: "link gateway",
			info: model.InterfaceInfo{Name: "en5", Up: true, IPv4: "10.0.0.2", Gateway: "link#5"},
			want: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isUsableEgress(tc.info); got != tc.want {
				t.Fatalf("isUsableEgress(%+v)=%v, want %v", tc.info, got, tc.want)
			}
		})
	}
}
