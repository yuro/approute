package model

import "time"

const (
	AppName            = "AppRoute"
	Version            = "0.1.0"
	DefaultConfigDir   = "/Library/Application Support/AppRoute"
	DefaultLogDir      = "/Library/Logs/AppRoute"
	DefaultControlAddr = "127.0.0.1:52731"
	DefaultTUNAddress  = "10.255.0.1"
	DefaultTUNMTU      = 1500
	DefaultDNSListen   = "127.0.0.1:15353"
)

type Rule struct {
	App       string `json:"app"`
	BundleID  string `json:"bundle_id,omitempty"`
	Interface string `json:"interface"`
	Enabled   bool   `json:"enabled"`
}

type DNSConfig struct {
	Enabled   bool     `json:"enabled"`
	Listen    string   `json:"listen"`
	Upstream  string   `json:"upstream"`
	Interface string   `json:"interface"`
	Suffixes  []string `json:"suffixes"`
}

type Config struct {
	DefaultInterface  string    `json:"default_interface"`
	FallbackInterface string    `json:"fallback_interface"`
	AutoStart         bool      `json:"auto_start"`
	TUNAddress        string    `json:"tun_address"`
	TUNMTU            int       `json:"tun_mtu"`
	DNS               DNSConfig `json:"dns"`
	Rules             []Rule    `json:"rules"`
}

type InterfaceInfo struct {
	Name      string `json:"name"`
	Label     string `json:"label"`
	IPv4      string `json:"ipv4,omitempty"`
	Gateway   string `json:"gateway,omitempty"`
	Up        bool   `json:"up"`
	IsDefault bool   `json:"is_default"`
}

type Status struct {
	Running           bool            `json:"running"`
	State             string          `json:"state"`
	Error             string          `json:"error,omitempty"`
	TUNName           string          `json:"tun_name,omitempty"`
	PID               int             `json:"pid"`
	Version           string          `json:"version"`
	StartedAt         string          `json:"started_at,omitempty"`
	UptimeSeconds     int64           `json:"uptime_seconds"`
	DefaultInterface  string          `json:"default_interface"`
	FallbackInterface string          `json:"fallback_interface"`
	Interfaces        []InterfaceInfo `json:"interfaces"`
	Connections       int             `json:"connections"`
	ConfigPath        string          `json:"config_path"`
	ControlAddr       string          `json:"control_addr"`
	DNSListen         string          `json:"dns_listen,omitempty"`
	Warnings          []string        `json:"warnings,omitempty"`
}

type Connection struct {
	ID            string `json:"id"`
	App           string `json:"app"`
	AppPath       string `json:"app_path,omitempty"`
	BundleID      string `json:"bundle_id,omitempty"`
	PID           int    `json:"pid"`
	Proto         string `json:"proto"`
	SrcPort       int    `json:"src_port"`
	Destination   string `json:"destination"`
	DestIP        string `json:"dest_ip"`
	DestPort      int    `json:"dest_port"`
	Interface     string `json:"interface"`
	Rule          string `json:"rule,omitempty"`
	Reason        string `json:"reason,omitempty"`
	BytesSent     int64  `json:"bytes_sent"`
	BytesReceived int64  `json:"bytes_received"`
	StartedAt     string `json:"started_at"`
	LastSeen      string `json:"last_seen"`
	Status        string `json:"status"`
	Error         string `json:"error,omitempty"`
}

type ConnectionsResponse struct {
	Active []Connection `json:"active"`
	Recent []Connection `json:"recent"`
}

type DoctorCheck struct {
	Name     string `json:"name"`
	OK       bool   `json:"ok"`
	Severity string `json:"severity,omitempty"`
	Detail   string `json:"detail"`
}

type DoctorResult struct {
	OK          bool          `json:"ok"`
	GeneratedAt string        `json:"generated_at"`
	Checks      []DoctorCheck `json:"checks"`
}

type State struct {
	Running                 bool      `json:"running"`
	PID                     int       `json:"pid,omitempty"`
	TUNName                 string    `json:"tun_name,omitempty"`
	ResolverFiles           []string  `json:"resolver_files,omitempty"`
	ScopedDefaultInterfaces []string  `json:"scoped_default_interfaces,omitempty"`
	RoutesAdded             bool      `json:"routes_added,omitempty"`
	StartedAt               time.Time `json:"started_at,omitempty"`
}
