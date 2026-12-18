//go:build darwin && cgo

package proc

/*
#include <arpa/inet.h>
#include <libproc.h>
#include <netinet/in.h>
#include <stdlib.h>
#include <string.h>
#include <sys/proc_info.h>
#include <sys/socket.h>
#include <unistd.h>

static int ar_lookup_socket_pid(int proto, int local_port, const char *remote_ip, int remote_port, int exclude_pid) {
	int pids_cap = 16384;
	int fds_cap = 2048;
	int *pids = (int *)malloc(sizeof(int) * pids_cap);
	struct proc_fdinfo *fds = (struct proc_fdinfo *)malloc(sizeof(struct proc_fdinfo) * fds_cap);
	if (pids == NULL || fds == NULL) {
		free(pids);
		free(fds);
		return -1;
	}
	int count = proc_listallpids(pids, sizeof(int) * pids_cap);
	if (count <= 0) {
		free(pids);
		free(fds);
		return -1;
	}
	struct in_addr raddr;
	int have_remote = 0;
	if (remote_ip != NULL && remote_ip[0] != '\0') {
		have_remote = inet_pton(AF_INET, remote_ip, &raddr) == 1;
	}
	int wildcard_pid = -1;
	int result = -1;
	for (int i = 0; i < count; i++) {
		int pid = pids[i];
		if (pid <= 0 || pid == exclude_pid) continue;
		int fdsize = proc_pidinfo(pid, PROC_PIDLISTFDS, 0, fds, sizeof(struct proc_fdinfo) * fds_cap);
		if (fdsize <= 0) continue;
		int nfd = fdsize / (int)sizeof(struct proc_fdinfo);
		if (nfd > fds_cap) nfd = fds_cap;
		for (int j = 0; j < nfd; j++) {
			if (fds[j].proc_fdtype != PROX_FDTYPE_SOCKET) continue;
			struct socket_fdinfo sfi;
			int sz = proc_pidfdinfo(pid, fds[j].proc_fd, PROC_PIDFDSOCKETINFO, &sfi, sizeof(sfi));
			if (sz != (int)sizeof(sfi)) continue;
			if (sfi.psi.soi_family != AF_INET) continue;
			if (sfi.psi.soi_protocol != proto) continue;
			int lport = (int)ntohs((uint16_t)sfi.psi.soi_proto.pri_in.insi_lport);
			if (lport != local_port) continue;
			if (!have_remote) {
				result = pid;
				goto done;
			}
			int fport = (int)ntohs((uint16_t)sfi.psi.soi_proto.pri_in.insi_fport);
			struct in_addr faddr = sfi.psi.soi_proto.pri_in.insi_faddr.ina_46.i46a_addr4;
			if (fport == remote_port && faddr.s_addr == raddr.s_addr) {
				result = pid;
				goto done;
			}
			if (fport == 0 || faddr.s_addr == 0) {
				if (wildcard_pid < 0) wildcard_pid = pid;
			}
		}
	}
	if (result < 0) result = wildcard_pid;
done:
	free(pids);
	free(fds);
	return result;
}

static int ar_pid_path(int pid, char *buf, int len) {
	if (buf == NULL || len <= 0) return -1;
	int n = proc_pidpath(pid, buf, (uint32_t)len);
	if (n <= 0) return -1;
	buf[len - 1] = '\0';
	return 0;
}
*/
import "C"

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unsafe"

	"howett.net/plist"

	"approute/internal/rules"
)

type cacheEntry struct {
	info    rules.ProcessInfo
	ok      bool
	expires time.Time
}

type bundleInfo struct {
	id   string
	name string
}

var (
	cacheMu     sync.Mutex
	lookupCache = map[string]cacheEntry{}
	bundleCache = map[string]bundleInfo{}
)

func Lookup(proto string, localPort int, remoteIP string, remotePort int) (rules.ProcessInfo, bool) {
	return lookup(proto, localPort, remoteIP, remotePort, os.Getpid())
}

func lookup(proto string, localPort int, remoteIP string, remotePort int, excludePID int) (rules.ProcessInfo, bool) {
	protoNum := 0
	switch strings.ToLower(proto) {
	case "tcp":
		protoNum = 6
	case "udp":
		protoNum = 17
	default:
		return rules.ProcessInfo{}, false
	}
	key := proto + "|" + itoa(localPort) + "|" + remoteIP + "|" + itoa(remotePort) + "|" + itoa(excludePID)
	now := time.Now()
	cacheMu.Lock()
	if e, ok := lookupCache[key]; ok && now.Before(e.expires) {
		cacheMu.Unlock()
		return e.info, e.ok
	}
	cacheMu.Unlock()

	cRemote := C.CString(remoteIP)
	defer C.free(unsafe.Pointer(cRemote))
	pid := int(C.ar_lookup_socket_pid(C.int(protoNum), C.int(localPort), cRemote, C.int(remotePort), C.int(excludePID)))
	info := rules.ProcessInfo{PID: pid}
	ok := false
	if pid > 0 {
		buf := make([]byte, 4096)
		if C.ar_pid_path(C.int(pid), (*C.char)(unsafe.Pointer(&buf[0])), C.int(len(buf))) == 0 {
			info.ExecPath = C.GoString((*C.char)(unsafe.Pointer(&buf[0])))
			ok = true
		}
	}
	if ok {
		info.BundlePath = BundlePath(info.ExecPath)
		if info.BundlePath != "" {
			bi := bundleInfoFor(info.BundlePath)
			info.BundleID = bi.id
			info.Name = bi.name
		}
		if info.Name == "" {
			base := filepath.Base(info.ExecPath)
			if info.BundlePath != "" {
				base = strings.TrimSuffix(filepath.Base(info.BundlePath), ".app")
			}
			info.Name = base
		}
	}
	cacheMu.Lock()
	lookupCache[key] = cacheEntry{info: info, ok: ok, expires: now.Add(2 * time.Second)}
	if len(lookupCache) > 4096 {
		cutoff := now.Add(-5 * time.Second)
		for k, v := range lookupCache {
			if v.expires.Before(cutoff) {
				delete(lookupCache, k)
			}
		}
	}
	cacheMu.Unlock()
	return info, ok
}

func BundlePath(execPath string) string {
	if execPath == "" {
		return ""
	}
	parts := strings.Split(execPath, "/")
	for i, p := range parts {
		if strings.HasSuffix(p, ".app") {
			return "/" + strings.Join(parts[1:i+1], "/")
		}
	}
	return ""
}

func bundleInfoFor(bundlePath string) bundleInfo {
	cacheMu.Lock()
	if bi, ok := bundleCache[bundlePath]; ok {
		cacheMu.Unlock()
		return bi
	}
	cacheMu.Unlock()
	var bi bundleInfo
	plistPath := filepath.Join(bundlePath, "Contents", "Info.plist")
	b, err := os.ReadFile(plistPath)
	if err == nil {
		var raw map[string]any
		if _, err := plist.Unmarshal(b, &raw); err == nil {
			if v, ok := raw["CFBundleIdentifier"].(string); ok {
				bi.id = v
			}
			if v, ok := raw["CFBundleDisplayName"].(string); ok && v != "" {
				bi.name = v
			}
			if bi.name == "" {
				if v, ok := raw["CFBundleName"].(string); ok {
					bi.name = v
				}
			}
		}
	}
	if bi.name == "" {
		bi.name = strings.TrimSuffix(filepath.Base(bundlePath), ".app")
	}
	cacheMu.Lock()
	bundleCache[bundlePath] = bi
	cacheMu.Unlock()
	return bi
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [24]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
