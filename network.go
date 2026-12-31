package main

import (
	"net"
	"net/http"
	"strings"
)

func lanCandidates(interfaces []net.Interface, addresses func(net.Interface) ([]net.Addr, error)) []string {
	var candidates []string
	seen := map[string]bool{}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		name := strings.ToLower(iface.Name)
		virtual := false
		for _, prefix := range []string{"vethernet", "virtual", "vpn", "tun", "tap", "utun", "wg", "docker", "veth", "vmnet", "vbox", "br-", "tailscale", "zerotier", "hamachi"} {
			if strings.HasPrefix(name, prefix) {
				virtual = true
				break
			}
		}
		if virtual {
			continue
		}
		addrs, err := addresses(iface)
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			network, ok := addr.(*net.IPNet)
			if !ok || network.IP.To4() == nil || !network.IP.IsPrivate() {
				continue
			}
			ip := network.IP.String()
			if !seen[ip] {
				candidates = append(candidates, ip)
				seen[ip] = true
			}
		}
	}
	return candidates
}

func discoverLAN() []string {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	return lanCandidates(interfaces, func(i net.Interface) ([]net.Addr, error) { return i.Addrs() })
}

func (e endpoint) network(w http.ResponseWriter, r *http.Request) {
	if !e.isOwner(r) {
		http.Error(w, "Sign in first.", 403)
		return
	}
	state := struct {
		LAN        bool
		Selected   string
		Candidates []string
	}{LAN: e.guestHost != guestAddress}
	if state.LAN {
		state.Selected, _, _ = net.SplitHostPort(e.guestHost)
	}
	state.Candidates = discoverLAN()
	writeJSON(w, state)
}

func (e endpoint) selectIP(w http.ResponseWriter, r *http.Request) {
	if !e.isOwner(r) {
		http.Error(w, "Sign in first.", 403)
		return
	}
	if e.guestHost == guestAddress {
		http.Error(w, "Start with -lan-ip to enable LAN access.", 409)
		return
	}
	listen, host, err := guestAddresses(r.PostForm.Get("ip"))
	if err != nil || listen == guestAddress {
		http.Error(w, "Enter an IPv4 address assigned to this PC.", 400)
		return
	}
	e.guestHost = host
	for _, sh := range e.shares {
		sh.guestHost = host
	}
}
