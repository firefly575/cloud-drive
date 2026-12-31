package main

import (
	"encoding/json"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

// LAN discovery protocol shared with the server (server/internal/server/discovery.go).
const (
	discoverPort  = 8097
	discoverMagic = "FIREFLY_DISCOVER_V1"
)

type discoveredServer struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

type discoveryReply struct {
	App  string `json:"app"`
	Name string `json:"name"`
	Port int    `json:"port"`
}

// defaultServerFile stores the last server address chosen by the user (settings page or
// the built-in connect page) so the next launch reconnects to it without Tailscale.
func defaultServerFile(profile string) string {
	return filepath.Join(filepath.Dir(defaultStateFile(profile)), "server.txt")
}

func readSavedServer(path string) string {
	if path == "" {
		return ""
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	normalized, ok := normalizeServerURL(string(b))
	if !ok {
		return ""
	}
	return normalized
}

// normalizeServerURL accepts "203.0.113.5:8080", "nas.example.com" or full URLs and returns
// scheme://host[:port]. Bare addresses default to http:// and port 8080.
func normalizeServerURL(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", false
	}
	lower := strings.ToLower(s)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		if strings.Contains(s, "://") {
			return "", false
		}
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	host := u.Hostname()
	if host == "" {
		return "", false
	}
	port := u.Port()
	if port == "" {
		if scheme == "http" {
			port = "8080"
		}
	}
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n <= 0 || n > 65535 {
			return "", false
		}
		host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return scheme + "://" + host, true
}

// serverReachable does a quick TCP connect so the UI can show a clear error instead of a blank page.
func serverReachable(base string) bool {
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" {
		return false
	}
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(u.Hostname(), port), 1500*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func broadcastTargets() []string {
	seen := map[string]bool{}
	out := []string{}
	add := func(host string) {
		t := net.JoinHostPort(host, strconv.Itoa(discoverPort))
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	add("255.255.255.255")
	ifaces, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagBroadcast == 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipn.IP.To4()
			if ip4 == nil || len(ipn.Mask) < 4 {
				continue
			}
			b := make(net.IP, 4)
			for i := 0; i < 4; i++ {
				b[i] = ip4[i] | ^ipn.Mask[i]
			}
			add(b.String())
		}
	}
	return out
}

// discoverLAN broadcasts a discovery probe and collects replies from Firefly servers
// on the local network. It returns http://<server-ip>:<port> entries (deduplicated).
func discoverLAN(timeout time.Duration) []discoveredServer {
	out := []discoveredServer{}
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
	if err != nil {
		dbg("discover listen failed: %v", err)
		return out
	}
	defer conn.Close()
	if raw, err := conn.SyscallConn(); err == nil {
		_ = raw.Control(func(fd uintptr) {
			_ = windows.SetsockoptInt(windows.Handle(fd), windows.SOL_SOCKET, windows.SO_BROADCAST, 1)
		})
	}
	targets := broadcastTargets()
	if len(targets) == 0 {
		return out
	}
	probe := []byte(discoverMagic)
	for round := 0; round < 2; round++ {
		for _, t := range targets {
			if addr, err := net.ResolveUDPAddr("udp4", t); err == nil {
				_, _ = conn.WriteToUDP(probe, addr)
			}
		}
		if round == 0 {
			time.Sleep(120 * time.Millisecond)
		}
	}
	subnets := localIPv4Subnets()
	type hit struct {
		name  string
		url   string
		port  int
		local bool
	}
	hits := []hit{}
	hitsPerReply := map[string]bool{}
	deadline := time.Now().Add(timeout)
	buf := make([]byte, 512)
	for {
		_ = conn.SetReadDeadline(deadline)
		n, addr, err := conn.ReadFromUDP(buf)
		if err != nil {
			break
		}
		var rep discoveryReply
		if json.Unmarshal(buf[:n], &rep) != nil || rep.App != "firefly" {
			continue
		}
		port := rep.Port
		if port <= 0 || port > 65535 {
			port = 8080
		}
		name := strings.TrimSpace(rep.Name)
		if name == "" {
			name = "Firefly 服务器"
		}
		srvURL := "http://" + net.JoinHostPort(addr.IP.String(), strconv.Itoa(port))
		key := name + "|" + strconv.Itoa(port)
		// A multi-homed host answers once per interface; prefer an address on a subnet we are in.
		local := false
		if ip4 := addr.IP.To4(); ip4 != nil {
			for _, sn := range subnets {
				if sn.Contains(ip4) {
					local = true
					break
				}
			}
		}
		if !hitsPerReply[key] {
			hitsPerReply[key] = true
			hits = append(hits, hit{name: name, url: srvURL, port: port, local: local})
			continue
		}
		for i := range hits {
			if hits[i].name+"|"+strconv.Itoa(hits[i].port) == key && local && !hits[i].local {
				hits[i].url = srvURL
				hits[i].local = true
			}
		}
	}
	for _, h := range hits {
		out = append(out, discoveredServer{Name: h.name, URL: h.url})
	}
	dbg("discoverLAN found %d server(s)", len(out))
	return out
}

func localIPv4Subnets() []*net.IPNet {
	out := []*net.IPNet{}
	ifaces, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil {
				out = append(out, ipn)
			}
		}
	}
	return out
}
