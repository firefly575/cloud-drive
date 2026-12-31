package server

import (
	"encoding/json"
	"net"
	"os"
	"strconv"
	"strings"

	"firefly/internal/config"
)

const (
	// DiscoveryMagic is the UDP payload clients broadcast to find a Firefly server on the LAN.
	DiscoveryMagic = "FIREFLY_DISCOVER_V1"
	// DiscoveryDefaultPort is the UDP port used when config.json has no discovery.port.
	DiscoveryDefaultPort = 8097
)

// discoveryReply is answered to a valid discovery probe. The client uses the
// source IP of the packet together with Port to build http://<server>:<port>.
type discoveryReply struct {
	App     string `json:"app"`
	Proto   int    `json:"proto"`
	Name    string `json:"name"`
	Port    int    `json:"port"`
	Version string `json:"version"`
}

func (s *Server) webPort() int {
	if _, port, err := net.SplitHostPort(s.cfg.Listen); err == nil {
		if n, err := strconv.Atoi(port); err == nil && n > 0 {
			return n
		}
	}
	return 8080
}

func (s *Server) discoveryName() string {
	if n := strings.TrimSpace(s.cfg.Discovery.Name); n != "" {
		return n
	}
	if h, err := os.Hostname(); err == nil && strings.TrimSpace(h) != "" {
		return h
	}
	return "firefly"
}

// startDiscovery starts the UDP LAN discovery responder. Clients (desktop and
// Android launchers) broadcast DiscoveryMagic to UDP 8097 and receive this
// server's name and web port, so no Tailscale or manual address is required on
// the same network. Bind/protocol failures are logged and never stop the server.
func (s *Server) startDiscovery() {
	if !s.cfg.Discovery.Enabled {
		s.log.Printf("LAN discovery disabled by configuration")
		return
	}
	port := s.cfg.Discovery.Port
	if port <= 0 || port > 65535 {
		port = DiscoveryDefaultPort
	}
	pc, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: port})
	if err != nil {
		s.log.Printf("LAN discovery unavailable (udp %d): %v", port, err)
		return
	}
	s.discConn = pc
	name := s.discoveryName()
	reply, _ := json.Marshal(discoveryReply{
		App:     "firefly",
		Proto:   1,
		Name:    name,
		Port:    s.webPort(),
		Version: config.Version,
	})
	s.log.Printf("LAN discovery listening on udp %d (name=%s, web port=%d)", port, name, s.webPort())
	go func() {
		buf := make([]byte, 256)
		for {
			n, addr, err := pc.ReadFromUDP(buf)
			if err != nil {
				return
			}
			if strings.TrimSpace(string(buf[:n])) != DiscoveryMagic {
				continue
			}
			_, _ = pc.WriteToUDP(reply, addr)
		}
	}()
}
