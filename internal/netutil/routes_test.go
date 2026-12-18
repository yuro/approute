package netutil

import "testing"

const sampleNetstat = `Routing tables

Internet:
Destination        Gateway            Flags               Netif Expire
default            192.168.100.101    UGScg                 en9
default            172.16.40.1        UGScIg                en0
0/1                10.255.0.1         UGSc                  utun7
128/1              10.255.0.1         UGSc                  utun7
127                127.0.0.1          UCS                   lo0
172.16.40/23       link#18            UCS                   en0      !
192.168.0.0/16     link#16            UCS                   en9
`

func TestParseNetstatRoutes(t *testing.T) {
	routes := ParseNetstatRoutes(sampleNetstat)
	if len(routes) != 7 {
		t.Fatalf("routes=%d, want 7: %+v", len(routes), routes)
	}
	if routes[0].Destination != "default" || routes[0].Netif != "en9" || routes[0].Gateway != "192.168.100.101" {
		t.Fatalf("unexpected default route: %+v", routes[0])
	}
	if routes[2].Destination != "0/1" || routes[2].Netif != "utun7" {
		t.Fatalf("unexpected split route: %+v", routes[2])
	}
}

func TestRouteConflictsIgnoresOwnTUN(t *testing.T) {
	routes := ParseNetstatRoutes(sampleNetstat)
	conflicts := routeConflictsFrom(routes, "utun7")
	if len(conflicts) != 0 {
		t.Fatalf("unexpected conflicts: %v", conflicts)
	}
	conflicts = routeConflictsFrom(routes, "")
	if len(conflicts) != 2 {
		t.Fatalf("conflicts=%v, want two split routes", conflicts)
	}
}

func TestRouteConflictsDetectsAnotherTUN(t *testing.T) {
	routes := ParseNetstatRoutes(sampleNetstat)
	conflicts := routeConflictsFrom(routes, "utun9")
	if len(conflicts) != 2 {
		t.Fatalf("conflicts=%v, want both routes owned by utun7", conflicts)
	}
}

func TestIsSplitDefault(t *testing.T) {
	cases := map[string]bool{
		"0/1":          true,
		"0.0/1":        true,
		"0.0.0.0/1":    true,
		"128/1":        true,
		"128.0/1":      true,
		"128.0.0.0/1":  true,
		"default":      false,
		"172.16.40/23": false,
		"192.168.0/16": false,
	}
	for destination, want := range cases {
		if got := isSplitDefault(destination); got != want {
			t.Errorf("isSplitDefault(%q)=%v, want %v", destination, got, want)
		}
	}
}

func TestSplitDefaultRoutesParsesMacOSAbbreviation(t *testing.T) {
	routes := ParseNetstatRoutes(`Routing tables
Internet:
Destination        Gateway            Flags               Netif Expire
0/1                link#31            UScg                utun8
128.0/1            link#31            USc                 utun8
`)
	var count int
	for _, r := range routes {
		if isSplitDefault(r.Destination) {
			count++
		}
	}
	if count != 2 {
		t.Fatalf("split routes=%d, want 2", count)
	}
}

func TestHasScopedDefault(t *testing.T) {
	routes := ParseNetstatRoutes(sampleNetstat)
	if hasScopedDefault(routes, "en9") {
		t.Fatal("en9 global default must not count as scoped")
	}
	if !hasScopedDefault(routes, "en0") {
		t.Fatal("en0 scoped default was not detected")
	}
	withZeroDefault := ParseNetstatRoutes(`Routing tables
Internet:
Destination        Gateway            Flags               Netif Expire
0.0.0.0/0          192.168.50.1       UGScIg                en5
`)
	if !hasScopedDefault(withZeroDefault, "en5") {
		t.Fatal("0.0.0.0/0 scoped default was not detected")
	}
}
