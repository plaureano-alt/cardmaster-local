package localengine

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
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
	s.lanMu.Lock()
	defer s.lanMu.Unlock()
	if s.lanClosed || s.cfg.LocalhostOnly {
		return nil
	}
	if s.lanDynamic {
		// Let the background poll retry an unknown initial discovery rather than
		// treating status requests during startup as a successful discovery.
		if s.lanInitialUnknown {
			return nil
		}
		if err := s.syncLANLocked(); err != nil {
			return nil
		}
	}
	var urls []string
	listeners := make([]net.Listener, 0, len(s.lanListeners)+1)
	listeners = append(listeners, s.listener)
	for _, ln := range s.lanListeners {
		listeners = append(listeners, ln)
	}
	for _, ln := range listeners {
		addr := ln.Addr().(*net.TCPAddr)
		if !addr.IP.IsLoopback() && !addr.IP.IsUnspecified() {
			urls = append(urls, urlForAddress(addr))
		}
	}
	sort.Strings(urls)
	return urls
}

// RefreshLAN immediately reconciles dynamic LAN listeners with the current addresses.
func (s *Server) RefreshLAN() {
	s.lanMu.Lock()
	defer s.lanMu.Unlock()
	if s.lanClosed || s.cfg.LocalhostOnly || !s.lanDynamic {
		return
	}
	if s.cfg.LANAddresses != nil {
		s.lanDenied = nil
	}
	_ = s.syncLANLocked()
}

// The caller holds lanMu.
func (s *Server) syncLANLocked() error {
	if err := s.reconcileLANLocked(); err != nil {
		if s.lanLastError != err.Error() {
			fmt.Fprintf(os.Stderr, "localengine: LAN interface sync unavailable: %v\n", err)
			s.lanLastError = err.Error()
		}
		return err
	}
	s.lanLastError = ""
	s.lanInitialUnknown = false
	return nil
}

type lanListener struct {
	net.Listener
	once sync.Once
	err  error
}

func (l *lanListener) Close() error {
	l.once.Do(func() { l.err = l.Listener.Close() })
	return l.err
}

// The caller holds lanMu. A failed interface lookup is unknown, not removal.
func (s *Server) reconcileLANLocked() error {
	if s.lanDenied != nil {
		return s.lanDenied
	}
	addresses, err := s.lanIPsFn()
	if err != nil {
		if isPermissionError(err) {
			s.lanDenied = err
		}
		return err
	}
	desired := make(map[string]bool)
	for _, address := range addresses {
		ip := net.ParseIP(address)
		if ip == nil || ip.To4() == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
			continue
		}
		desired[ip.To4().String()] = true
	}
	for address, ln := range s.lanListeners {
		if !desired[address] {
			delete(s.lanListeners, address)
			_ = ln.Close()
		}
	}
	for address := range desired {
		if _, exists := s.lanListeners[address]; exists {
			continue
		}
		listen := s.cfg.lanListen
		if listen == nil {
			listen = listenExclusive
		}
		raw, err := listen("tcp4", net.JoinHostPort(address, portString(s.Port())))
		if err != nil {
			if isPermissionError(err) {
				s.lanDenied = err
				return err
			}
			continue
		}
		ln := &lanListener{Listener: raw}
		s.lanListeners[address] = ln
		go func(address string, listener net.Listener) {
			_ = s.http.Serve(listener)
			s.lanMu.Lock()
			if s.lanListeners[address] == listener {
				delete(s.lanListeners, address)
			}
			s.lanMu.Unlock()
		}(address, ln)
	}
	return nil
}

func candidateLANAddresses() ([]string, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	return candidateLANAddressesFrom(ifaces, func(iface net.Interface) ([]net.Addr, error) {
		return iface.Addrs()
	})
}

func candidateLANAddressesFrom(ifaces []net.Interface, interfaceAddrs func(net.Interface) ([]net.Addr, error)) ([]string, error) {
	var addresses []string
	seen := make(map[string]bool)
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
		addrs, err := interfaceAddrs(iface)
		if err != nil {
			return nil, fmt.Errorf("interface %s: %w", iface.Name, err)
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
