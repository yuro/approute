package netutil

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"strings"
)

type RouteEntry struct {
	Destination string
	Gateway     string
	Flags       string
	Netif       string
}

func ParseNetstatRoutes(output string) []RouteEntry {
	var routes []RouteEntry
	sc := bufio.NewScanner(strings.NewReader(output))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "Routing tables") ||
			strings.HasPrefix(line, "Internet:") || strings.HasPrefix(line, "Destination") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		routes = append(routes, RouteEntry{
			Destination: fields[0],
			Gateway:     fields[1],
			Flags:       fields[2],
			Netif:       fields[3],
		})
	}
	return routes
}

func CurrentRoutes() ([]RouteEntry, error) {
	out, err := osCommand(netstatPath, "-rn", "-f", "inet")
	if err != nil {
		return nil, err
	}
	return ParseNetstatRoutes(string(out)), nil
}

func routeConflictsFrom(routes []RouteEntry, ourTUN string) []string {
	var conflicts []string
	for _, r := range routes {
		if !isSplitDefault(r.Destination) {
			continue
		}
		if ourTUN != "" && r.Netif == ourTUN {
			continue
		}
		conflicts = append(conflicts, fmt.Sprintf("%s -> %s (%s)", r.Destination, r.Netif, r.Flags))
	}
	return conflicts
}

func isSplitDefault(dst string) bool {
	switch dst {
	case "0/1", "0.0.0.0/1", "128/1", "128.0.0.0/1":
		return true
	default:
		return false
	}
}

func RouteConflicts(ourTUN string) ([]string, error) {
	routes, err := CurrentRoutes()
	if err != nil {
		return nil, err
	}
	return routeConflictsFrom(routes, ourTUN), nil
}

func SplitDefaultRoutes() ([]RouteEntry, error) {
	routes, err := CurrentRoutes()
	if err != nil {
		return nil, err
	}
	var out []RouteEntry
	for _, r := range routes {
		if isSplitDefault(r.Destination) {
			out = append(out, r)
		}
	}
	return out, nil
}

func ConfigureTUN(ifname, address string, mtu int) error {
	if _, err := osCommand(ifconfigPath, ifname, "inet", address, address, "netmask", "255.255.255.255", "up"); err != nil {
		return fmt.Errorf("配置 %s 地址失败: %w", ifname, err)
	}
	if _, err := osCommand(ifconfigPath, ifname, "mtu", fmt.Sprintf("%d", mtu)); err != nil {
		return fmt.Errorf("配置 %s MTU 失败: %w", ifname, err)
	}
	return nil
}

func addOneRoute(cidr, ifname string) error {
	if _, err := osCommand(routePath, "-n", "add", "-net", cidr, "-interface", ifname); err == nil {
		return nil
	}
	// Older syntax fallback.
	if cidr == "0.0.0.0/1" {
		_, err := osCommand(routePath, "-n", "add", "-net", "0.0.0.0", "-netmask", "128.0.0.0", "-interface", ifname)
		return err
	}
	if cidr == "128.0.0.0/1" {
		_, err := osCommand(routePath, "-n", "add", "-net", "128.0.0.0", "-netmask", "128.0.0.0", "-interface", ifname)
		return err
	}
	return fmt.Errorf("未知路由: %s", cidr)
}

func deleteOneRoute(cidr string) {
	if _, err := osCommand(routePath, "-n", "delete", "-net", cidr); err == nil {
		return
	}
	switch cidr {
	case "0.0.0.0/1":
		_, _ = osCommand(routePath, "-n", "delete", "-net", "0.0.0.0", "-netmask", "128.0.0.0")
	case "128.0.0.0/1":
		_, _ = osCommand(routePath, "-n", "delete", "-net", "128.0.0.0", "-netmask", "128.0.0.0")
	}
}

func AddTrafficRoutes(ifname string) error {
	conflicts, err := RouteConflicts(ifname)
	if err != nil {
		return err
	}
	if len(conflicts) > 0 {
		return fmt.Errorf("检测到已存在的分流/VPN 路由: %s；请先关闭其他 TUN/VPN", strings.Join(conflicts, "; "))
	}
	added := []string{}
	for _, cidr := range []string{"0.0.0.0/1", "128.0.0.0/1"} {
		if err := addOneRoute(cidr, ifname); err != nil {
			for _, c := range added {
				deleteOneRoute(c)
			}
			return fmt.Errorf("添加路由 %s 失败: %w", cidr, err)
		}
		added = append(added, cidr)
	}
	okLow, gwLow, errLow := RouteLookupInterface("1.1.1.1")
	okHigh, gwHigh, errHigh := RouteLookupInterface("128.0.0.1")
	if errLow != nil || errHigh != nil || okLow != ifname || okHigh != ifname {
		for _, c := range added {
			deleteOneRoute(c)
		}
		return fmt.Errorf("路由校验失败: 1.1.1.1 -> %s/%s(%v), 128.0.0.1 -> %s/%s(%v)",
			okLow, gwLow, errLow, okHigh, gwHigh, errHigh)
	}
	return nil
}

// DeleteTrafficRoutes removes only split-default routes that still belong to
// ifname. It never deletes routes installed by another VPN or TUN process.
func DeleteTrafficRoutes(ifname string) error {
	if ifname == "" {
		return nil
	}
	routes, err := SplitDefaultRoutes()
	if err != nil {
		return err
	}
	ours := make(map[string]bool)
	for _, r := range routes {
		if r.Netif == ifname {
			switch r.Destination {
			case "0/1", "0.0.0.0/1":
				ours["0.0.0.0/1"] = true
			case "128/1", "128.0.0.0/1":
				ours["128.0.0.0/1"] = true
			}
		}
	}
	for _, cidr := range []string{"0.0.0.0/1", "128.0.0.0/1"} {
		if ours[cidr] {
			deleteOneRoute(cidr)
		}
	}
	return nil
}

func CheckSplitRoutes() (ok bool, detail string) {
	conflicts, err := RouteConflicts("")
	if err != nil {
		return false, err.Error()
	}
	if len(conflicts) > 0 {
		return false, "已有路由: " + strings.Join(conflicts, "; ")
	}
	ifname, gw, err := DefaultRoute()
	if err != nil {
		return false, "无法读取默认路由: " + err.Error()
	}
	return true, fmt.Sprintf("默认路由 %s via %s，无 0/1 或 128/1 冲突", ifname, gw)
}

func RouteInfo(target string) (string, error) {
	out, err := osCommand(routePath, "-n", "get", target)
	if err != nil {
		return "", err
	}
	var ifname, gw string
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case strings.HasPrefix(line, "interface:"):
			ifname = strings.TrimSpace(strings.TrimPrefix(line, "interface:"))
		case strings.HasPrefix(line, "gateway:"):
			gw = strings.TrimSpace(strings.TrimPrefix(line, "gateway:"))
		}
	}
	if ifname == "" {
		return "", errors.New("route get 无 interface")
	}
	return fmt.Sprintf("%s via %s", ifname, gw), nil
}
