package main

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"strings"
	"testing"

	"github.com/skip2/go-qrcode"
)

func TestStartupLAN(t *testing.T) {
	const first, second = "192.168.1.42", "10.0.0.5"
	assigned := func() ([]net.Addr, error) {
		return []net.Addr{&net.IPNet{IP: net.ParseIP(first)}, &net.IPNet{IP: net.ParseIP(second)}}, nil
	}
	for _, tc := range []struct {
		name, explicit string
		candidates     []string
		host           string
	}{
		{"automatic", "", []string{first}, first + ":8081"},
		{"explicit", first, nil, first + ":8081"},
		{"override", second, []string{first}, second + ":8081"},
		{"none", "", nil, guestAddress},
		{"ambiguous", "", []string{first, second}, guestAddress},
		{"invalid", "0.0.0.0", []string{first}, ""},
		{"unassigned", "192.168.1.43", []string{first}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listen, host, err := startupGuest(tc.explicit, tc.candidates, assigned)
			if tc.host == "" {
				if err == nil {
					t.Fatal("Expected invalid configuration")
				}
				return
			}
			bind := "0.0.0.0:8081"
			if tc.host == guestAddress {
				bind = guestAddress
			}
			if err != nil || host != tc.host || listen != bind {
				t.Fatalf("Unexpected configuration: %s, %s, %v", listen, host, err)
			}
		})
	}
}

func TestLANAdminIsolation(t *testing.T) {
	const host = "192.168.1.42:8081"
	f := setupWithHost(t, nil, host)
	for _, route := range []string{"/", "/explorer.js", "/explorer.css", "/status", "/network"} {
		f.owner.request("GET", route, nil, "", 200)
		want := 200
		if route == "/network" {
			want = 404
		}
		f.guest.request("GET", route, nil, "", want)
	}
	for _, route := range []string{"/tunnel/start", "/tunnel/stop"} {
		f.owner.request("POST", route, nil, "", 403)
		f.owner.request("POST", route, nil, "http://"+host, 403)
		f.guest.post(route, nil, 404)
	}
	if f.tunnel.status().State != "stopped" {
		t.Fatal("Tunnel started automatically")
	}
	f.tunnel.command = func() *exec.Cmd { t.Fatal("Unexpected tunnel start"); return nil }
	f.tunnel.ready = func(string) bool { return false }
	f.owner.post("/tunnel/start", nil, 202)
	if f.tunnel.status().State != "failed" {
		t.Fatal("Start did not reach readiness check")
	}
	f.owner.post("/tunnel/stop", nil, 202)
	w := f.owner.request("GET", "/network", nil, "", 200)
	var state struct{ Selected string }
	if json.Unmarshal(w.Body.Bytes(), &state) != nil || state.Selected != "192.168.1.42" {
		t.Fatal("Wrong selected IP")
	}
	qr := f.owner.request("GET", "/qr?share="+f.current.id, nil, "", 200)
	expected, err := qrcode.Encode("http://"+host+"/?share="+f.current.id, qrcode.Medium, 256)
	if err != nil || !bytes.Equal(qr.Body.Bytes(), expected) {
		t.Fatal("QR did not use selected guest address")
	}
	for _, bad := range []string{"http://" + ownerAddress, "https://" + host, "null"} {
		f.guest.request("POST", "/pair", nil, bad, 403)
	}
	r := httptest.NewRequest(http.MethodPost, "http://"+host+"/pair", nil)
	r.Header.Add("Origin", "http://"+host)
	r.Header.Add("Origin", "http://"+host)
	rec := httptest.NewRecorder()
	f.guest.router.ServeHTTP(rec, r)
	if rec.Code != 403 {
		t.Fatal("Duplicate Origin accepted")
	}
	f.pair()
	f.guest.request("GET", f.guest.file("/files", ""), nil, "", 200)
}

func TestGuestNetwork(t *testing.T) {
	f := setup(t, nil)
	f.guest.request("GET", "/network", nil, "", 404)
	anonymous := f.owner
	anonymous.cookie = nil
	anonymous.request("GET", "/network", nil, "", 403)
	w := f.owner.request("GET", "/network", nil, "", 200)
	var state struct {
		LAN      bool
		Selected string
	}
	if json.Unmarshal(w.Body.Bytes(), &state) != nil || state.LAN || state.Selected == "127.0.0.1" {
		t.Fatal("Unexpected local mode")
	}
	f.owner.post("/network", url.Values{"ip": {"192.168.1.2"}}, 409)
	if !strings.Contains(f.owner.request("GET", "/", nil, "", 200).Body.String(), "Guest IP") {
		t.Fatal("Missing Guest IP field")
	}
}

func TestLANOverride(t *testing.T) {
	f := setupWithHost(t, nil, "192.168.1.42:8081")
	f.owner.post("/network", url.Values{"ip": {"0.0.0.0"}}, 400)
	f.owner.post("/network", url.Values{"ip": {"127.0.0.1"}}, 400)
	f.owner.post("/network", url.Values{"ip": {"::1"}}, 400)
	f.owner.request("POST", "/network", strings.NewReader("ip=192.168.1.43"), "http://"+guestAddress, 403)
	if !strings.HasPrefix(f.current.link(), "http://192.168.1.42:8081/") {
		t.Fatal("Invalid input changed the guest link")
	}
	f.guest.request("GET", "/", nil, "", 200)
}

func TestLANCandidates(t *testing.T) {
	up := net.FlagUp
	interfaces := []net.Interface{
		{Name: "Wi-Fi", Flags: up}, {Name: "Ethernet", Flags: up}, {Name: "loop", Flags: up | net.FlagLoopback},
		{Name: "down"}, {Name: "vEthernet", Flags: up}, {Name: "VPN", Flags: up}, {Name: "tun0", Flags: up},
		{Name: "link", Flags: up}, {Name: "ipv6", Flags: up}, {Name: "en0", Flags: up},
	}
	ips := map[string][]string{"Wi-Fi": {"192.168.1.8", "192.168.1.9"}, "Ethernet": {"10.1.2.3"}, "loop": {"127.0.0.1"}, "down": {"10.1.2.4"}, "vEthernet": {"172.20.1.1"}, "VPN": {"10.2.3.4"}, "tun0": {"10.1.2.5"}, "link": {"169.254.1.1"}, "ipv6": {"fe80::1"}, "en0": {"203.0.113.1"}}
	addresses := func(i net.Interface) ([]net.Addr, error) {
		var result []net.Addr
		for _, ip := range ips[i.Name] {
			result = append(result, &net.IPNet{IP: net.ParseIP(ip)})
		}
		return result, nil
	}
	if got := strings.Join(lanCandidates(interfaces, addresses), ","); got != "192.168.1.8,192.168.1.9,10.1.2.3" {
		t.Fatalf("Unexpected candidates %s", got)
	}
	ips["Wi-Fi"] = []string{"192.168.1.10"}
	if got := lanCandidates(interfaces, addresses); len(got) != 2 || got[0] != "192.168.1.10" {
		t.Fatal("Refresh did not update addresses")
	}
	if got := lanCandidates(interfaces[2:], addresses); len(got) != 0 {
		t.Fatal("Expected no suitable addresses")
	}
}
