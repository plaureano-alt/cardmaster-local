package localengine

import (
	"net"
	"net/url"
	"strings"
)

func (s *Server) URL() string {
	addr := s.listener.Addr().(*net.TCPAddr)
	ip := addr.IP
	if ip.IsUnspecified() {
		if ip.To4() != nil {
			ip = net.IPv4(127, 0, 0, 1)
		} else {
			ip = net.IPv6loopback
		}
	}
	host := ip.String()
	if addr.Zone != "" {
		host += "%" + addr.Zone
	}
	u := url.URL{Scheme: "http", Host: net.JoinHostPort(host, portString(addr.Port))}
	return u.String()
}

func (s *Server) LANURLs() []string {
	ip := s.listener.Addr().(*net.TCPAddr).IP
	if s.cfg.LocalhostOnly || ip.IsLoopback() || ip.To4() == nil {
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
