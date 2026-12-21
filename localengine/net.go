package localengine

import (
	"net"
	"strings"
)

func (s *Server) LANURLs() []string {
	if s.cfg.LocalhostOnly || s.listener.Addr().(*net.TCPAddr).IP.IsLoopback() {
		return nil
	}
	urls := []string{}
	ifaces, err := net.Interfaces()
	if err != nil {
		return urls
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		name := strings.ToLower(iface.Name)
		skip := false
		for _, prefix := range []string{"utun", "docker", "veth", "bridge", "lo"} {
			if strings.HasPrefix(name, prefix) {
				skip = true
			}
		}
		if skip {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ip, _, err := net.ParseCIDR(addr.String())
			if err != nil || ip.To4() == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			urls = append(urls, "http://"+net.JoinHostPort(ip.String(), portString(s.Port())))
		}
	}
	return urls
}
