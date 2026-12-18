package netutil

import (
	"bufio"
	"bytes"
	"fmt"
	"net"
	"os/exec"
	"sort"
	"strings"

	"approute/internal/model"
)

const (
	routePath       = "/sbin/route"
	ifconfigPath    = "/sbin/ifconfig"
	netstatPath     = "/usr/sbin/netstat"
	networksetup    = "/usr/sbin/networksetup"
	resolverDir     = "/etc/resolver"
	dscacheutilPath = "/usr/bin/dscacheutil"
	killallPath     = "/usr/bin/killall"
)

func ListInterfaces() []model.InterfaceInfo {
	defaultIface := DefaultRouteInterface()
	labels := hardwarePortLabels()
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	out := make([]model.InterfaceInfo, 0, len(ifaces))
	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if !strings.HasPrefix(iface.Name, "en") {
			continue
		}
		info := model.InterfaceInfo{
			Name:      iface.Name,
			Label:     labels[iface.Name],
			Up:        iface.Flags&net.FlagUp != 0,
			IsDefault: iface.Name == defaultIface,
		}
		if info.Label == "" {
			info.Label = iface.Name
		}
		if addrs, err := iface.Addrs(); err == nil {
			for _, a := range addrs {
				if ipnet, ok := a.(*net.IPNet); ok {
					if v4 := ipnet.IP.To4(); v4 != nil {
						info.IPv4 = v4.String()
						break
					}
				}
			}
		}
		if gw, err := InterfaceGateway(iface.Name); err == nil {
			info.Gateway = gw
		}
		if !isUsableEgress(info) {
			continue
		}
		out = append(out, info)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Name == "en0" {
			return true
		}
		if out[j].Name == "en0" {
			return false
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func isUsableEgress(info model.InterfaceInfo) bool {
	if !info.Up || info.IPv4 == "" || info.Gateway == "" {
		return false
	}
	ip := net.ParseIP(info.IPv4)
	if ip == nil || ip.IsLinkLocalUnicast() || strings.HasPrefix(info.Gateway, "link#") {
		return false
	}
	return true
}

func hardwarePortLabels() map[string]string {
	out := map[string]string{}
	data, err := osCommand(networksetup, "-listallhardwareports")
	if err != nil {
		return out
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	var port string
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "Hardware Port:") {
			port = strings.TrimSpace(strings.TrimPrefix(line, "Hardware Port:"))
		} else if strings.HasPrefix(line, "Device:") && port != "" {
			dev := strings.TrimSpace(strings.TrimPrefix(line, "Device:"))
			out[dev] = port
			port = ""
		}
	}
	return out
}

func InterfaceAvailable(name string) bool {
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return false
	}
	if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
		return false
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if ipnet, ok := a.(*net.IPNet); ok && ipnet.IP.To4() != nil {
			return true
		}
	}
	return false
}

func InterfaceIPv4(name string) string {
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return ""
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return ""
	}
	for _, a := range addrs {
		if ipnet, ok := a.(*net.IPNet); ok {
			if v4 := ipnet.IP.To4(); v4 != nil {
				return v4.String()
			}
		}
	}
	return ""
}

func DefaultRouteInterface() string {
	ifname, _, err := DefaultRoute()
	if err != nil {
		return ""
	}
	return ifname
}

func DefaultRoute() (ifname, gateway string, err error) {
	return routeGetParsed("default", "")
}

func InterfaceGateway(ifname string) (string, error) {
	actual, gw, err := routeGetParsed("default", ifname)
	if err != nil {
		return "", err
	}
	if actual != ifname || gw == "" {
		return "", fmt.Errorf("%s 没有独立默认网关", ifname)
	}
	return gw, nil
}

func routeGetParsed(target, ifscope string) (ifname, gateway string, err error) {
	args := []string{"-n", "get"}
	if ifscope != "" {
		args = append(args, "-ifscope", ifscope)
	}
	args = append(args, target)
	out, err := osCommand(routePath, args...)
	if err != nil {
		return "", "", err
	}
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "interface:") {
			ifname = strings.TrimSpace(strings.TrimPrefix(line, "interface:"))
		} else if strings.HasPrefix(line, "gateway:") {
			gateway = strings.TrimSpace(strings.TrimPrefix(line, "gateway:"))
		}
	}
	if ifname == "" {
		return "", "", fmt.Errorf("route get %s 未找到 interface", target)
	}
	return ifname, gateway, nil
}

func RouteLookupInterface(ip string) (ifname, gateway string, err error) {
	return routeGetParsed(ip, "")
}

func osCommand(path string, args ...string) ([]byte, error) {
	cmd := exec.Command(path, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return out, fmt.Errorf("%s %s: %v: %s", path, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return out, nil
}
