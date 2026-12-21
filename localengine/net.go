package localengine

import (
	"net"
	"net/url"
	"strings"
)

func (s *Server) URL() string {
	addr := s.listener.Addr().(*net.TCPAddr)
	return urlForAddress(addr)
}

func urlForAddress(addr *net.TCPAddr) string {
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
	if s.cfg.LocalhostOnly {
		return nil
	}
	var urls []string
	for _, ln := range append([]net.Listener{s.listener}, s.lanListeners...) {
		addr := ln.Addr().(*net.TCPAddr)
		if !addr.IP.IsLoopback() && !addr.IP.IsUnspecified() {
			urls = append(urls, urlForAddress(addr))
		}
	}
	return urls
}

func candidateLANAddresses() ([]string, error) {
	var addresses []string
	seen := make(map[string]bool)
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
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
			if isPermissionError(err) {
				return nil, err
			}
			continue
		}
		for _, addr := range addrs {
			ip, _, err := net.ParseCIDR(addr.String())
			if err != nil || ip.To4() == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			address := ip.String()
			if !seen[address] {
				seen[address] = true
				addresses = append(addresses, address)
			}
		}
	}
	return addresses, nil
}
