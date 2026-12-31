package manager

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type tsPeer struct {
	HostName     string   `json:"hostname"`
	DNSName      string   `json:"dns_name"`
	OS           string   `json:"os"`
	IPs          []string `json:"ips"`
	Online       bool     `json:"online"`
	Connection   string   `json:"connection"` // direct | relay | idle
	CurAddr      string   `json:"cur_addr"`
	Relay        string   `json:"relay"`
	LastSeen     string   `json:"last_seen"`
	RxBytes      int64    `json:"rx_bytes"`
	TxBytes      int64    `json:"tx_bytes"`
	Active       bool     `json:"active"`
}

type tailscaleInfo struct {
	Available   bool     `json:"available"`
	Error       string   `json:"error,omitempty"`
	BackendState string  `json:"backend_state"`
	Version     string   `json:"version"`
	Self        tsPeer   `json:"self"`
	Peers       []tsPeer `json:"peers"`
	DirectCount int      `json:"direct_count"`
	RelayCount  int      `json:"relay_count"`
	OnlineCount int      `json:"online_count"`
}

type tsRawPeer struct {
	HostName     string   `json:"HostName"`
	DNSName      string   `json:"DNSName"`
	OS           string   `json:"OS"`
	TailscaleIPs []string `json:"TailscaleIPs"`
	Online       bool     `json:"Online"`
	CurAddr      string   `json:"CurAddr"`
	Relay        string   `json:"Relay"`
	LastSeen     string   `json:"LastSeen"`
	RxBytes      int64    `json:"RxBytes"`
	TxBytes      int64    `json:"TxBytes"`
	Active       bool     `json:"Active"`
}

type tsRaw struct {
	BackendState string               `json:"BackendState"`
	Version      string               `json:"Version"`
	Self         tsRawPeer            `json:"Self"`
	Peer         map[string]tsRawPeer `json:"Peer"`
}

func findTailscale() string {
	candidates := []string{
		`C:\Program Files\Tailscale\tailscale.exe`,
		`C:\Program Files (x86)\Tailscale\tailscale.exe`,
	}
	if p, err := exec.LookPath("tailscale"); err == nil {
		candidates = append([]string{p}, candidates...)
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	if p := filepath.Join(os.Getenv("ProgramFiles"), "Tailscale", "tailscale.exe"); p != "" {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

func convertPeer(p tsRawPeer, active bool) tsPeer {
	conn := "idle"
	if p.CurAddr != "" {
		conn = "direct"
	} else if p.Relay != "" {
		conn = "relay"
	}
	return tsPeer{
		HostName: p.HostName, DNSName: strings.TrimSuffix(p.DNSName, "."), OS: p.OS,
		IPs: p.TailscaleIPs, Online: p.Online, Connection: conn, CurAddr: p.CurAddr, Relay: p.Relay,
		LastSeen: p.LastSeen, RxBytes: p.RxBytes, TxBytes: p.TxBytes, Active: active,
	}
}

func (m *Manager) queryTailscale() *tailscaleInfo {
	info := &tailscaleInfo{Peers: []tsPeer{}}
	bin := findTailscale()
	if bin == "" {
		info.Error = "未检测到 Tailscale 客户端（tailscale.exe）"
		return info
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "status", "--json")
	hideCmdWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		info.Error = "无法获取 Tailscale 状态（服务未启动或未登录）"
		return info
	}
	var raw tsRaw
	if err := json.Unmarshal(out, &raw); err != nil {
		info.Error = "Tailscale 状态解析失败"
		return info
	}
	info.Available = true
	info.BackendState = raw.BackendState
	info.Version = raw.Version
	info.Self = convertPeer(raw.Self, false)
	info.Self.Online = true
	if info.Self.Connection == "relay" {
		info.Self.Connection = "idle"
	}
	for _, p := range raw.Peer {
		peer := convertPeer(p, p.Active)
		info.Peers = append(info.Peers, peer)
		if p.Online {
			info.OnlineCount++
			switch peer.Connection {
			case "direct":
				info.DirectCount++
			case "relay":
				info.RelayCount++
			}
		}
	}
	sort.Slice(info.Peers, func(i, j int) bool {
		a, b := info.Peers[i], info.Peers[j]
		if a.Online != b.Online {
			return a.Online
		}
		if a.Active != b.Active {
			return a.Active
		}
		return strings.ToLower(a.HostName) < strings.ToLower(b.HostName)
	})
	return info
}

func (m *Manager) handleTailscale(w http.ResponseWriter, r *http.Request) {
	m.tsMu.Lock()
	if m.tsCache != nil && time.Since(m.tsAt) < 5*time.Second {
		cached := *m.tsCache
		m.tsMu.Unlock()
		writeJSON(w, 200, cached)
		return
	}
	m.tsMu.Unlock()
	info := m.queryTailscale()
	m.tsMu.Lock()
	m.tsCache = info
	m.tsAt = time.Now()
	m.tsMu.Unlock()
	writeJSON(w, 200, info)
}
