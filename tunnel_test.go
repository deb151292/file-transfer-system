package main

import (
	"encoding/json"
	"io"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestTunnelFixture(t *testing.T) {
	mode := os.Getenv("FILE_TRANSFER_TEST_HELPER")
	if mode == "" {
		return
	}
	if mode == "invalid" {
		os.Stdout.WriteString("{\"url\":\"http://invalid.example\"}\n")
	}
	if mode == "running" || mode == "disconnect" {
		os.Stdout.WriteString("{\"url\":\"https://fixture.loca.lt\"}\n")
	}
	if mode == "disconnect" {
		os.Exit(1)
	}
	io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

func fakeTunnel(f *fixture, mode string) {
	f.tunnel.ready = func(string) bool { return true }
	f.tunnel.command = func() *exec.Cmd {
		cmd := exec.Command(os.Args[0], "-test.run=^TestTunnelFixture$")
		cmd.Env = append(os.Environ(), "FILE_TRANSFER_TEST_HELPER="+mode)
		return cmd
	}
}

func waitTunnel(t *testing.T, f *fixture, want string) {
	t.Helper()
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		if f.tunnel.status().State == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("Expected %s, got %s", want, f.tunnel.status().State)
}

func TestTunnelLifecycle(t *testing.T) {
	f := setupWithHost(t, nil, "192.168.1.42:8081")
	t.Cleanup(f.tunnel.shutdown)
	fakeTunnel(f, "running")
	f.owner.post("/tunnel/start", nil, 202)
	f.owner.post("/tunnel/start", nil, 409)
	waitTunnel(t, f, "running")
	const origin = "https://fixture.loca.lt"
	var state struct{ Shares []shareStatus }
	if json.Unmarshal(f.owner.request("GET", "/status", nil, "", 200).Body.Bytes(), &state) != nil || len(state.Shares) != 1 || state.Shares[0].RemoteLink != origin+"/?share="+f.current.id || state.Shares[0].Link != f.current.link() {
		t.Fatal("Missing separate links")
	}
	qr := "/qr?share=" + f.current.id + "&remote=1"
	remoteQR := f.owner.request("GET", qr, nil, "", 200)
	localQR := f.owner.request("GET", "/qr?share="+f.current.id, nil, "", 200)
	if remoteQR.Body.String() == localQR.Body.String() {
		t.Fatal("Expected separate QR codes")
	}
	forwarded := f.guest
	forwarded.address = "127.0.0.1"
	forwarded.request("GET", "/", nil, "", 200)
	forwarded.request("GET", "/explorer.js", nil, "", 200)
	forwarded.request("POST", "/pair", strings.NewReader(url.Values{"share": {f.current.id}, "code": {f.current.invite}}.Encode()), origin, 200)
	forwarded.request("POST", "/pair", nil, "https://other.loca.lt", 403)
	forwarded.request("POST", "/pair", nil, "", 403)
	forwarded.request("GET", "/status", nil, "", 200)
	reused := f.guest
	reused.address = "fixture.loca.lt"
	reused.request("GET", "/status", nil, "", 200)
	reused.request("POST", "/pair", strings.NewReader(url.Values{"share": {f.current.id}, "code": {f.current.invite}}.Encode()), origin, 200)
	reused.request("POST", "/pair", nil, "https://other.loca.lt", 403)
	reused.request("POST", "/pair", nil, "", 403)
	reused.request("GET", "/network", nil, "", 404)
	reused.request("GET", "/status", nil, "http://"+ownerAddress, 403)
	foreign := reused
	foreign.address = "other.loca.lt"
	foreign.request("GET", "/", nil, "", 403)
	forwarded.request("POST", "/login", nil, origin, 404)
	f.guest.request("POST", "/pair", nil, origin, 403)
	f.owner.post("/tunnel/stop", nil, 202)
	waitTunnel(t, f, "stopped")
	f.owner.request("GET", qr, nil, "", 403)
	reused.request("GET", "/status", nil, "", 403)
	reused.request("POST", "/pair", nil, origin, 403)
	forwarded.request("POST", "/pair", nil, origin, 403)
	forwarded.request("GET", "/", nil, "", 403)
	forwarded.request("GET", "/explorer.js", nil, "", 403)
	f.pair()
	f.guest.request("GET", f.guest.file("/files", ""), nil, "", 200)
	f.owner.post("/tunnel/start", nil, 202)
	waitTunnel(t, f, "running")
	f.tunnel.shutdown()
	waitTunnel(t, f, "stopped")
}

func TestTunnelReadiness(t *testing.T) {
	f := setup(t, nil)
	f.tunnel.ready = func(string) bool { return false }
	f.tunnel.command = func() *exec.Cmd { t.Fatal("Started before guest was ready"); return nil }
	f.owner.post("/tunnel/start", nil, 202)
	waitTunnel(t, f, "failed")
}

func TestStopDuringReadiness(t *testing.T) {
	f := setup(t, nil)
	entered, release := make(chan struct{}), make(chan struct{})
	f.tunnel.ready = func(string) bool { close(entered); <-release; return true }
	f.tunnel.command = func() *exec.Cmd { return exec.Command("missing-node-fixture") }
	done := make(chan struct{})
	go func() { defer close(done); f.tunnel.start(guestAddress) }()
	<-entered
	f.owner.post("/tunnel/stop", nil, 202)
	close(release)
	<-done
	waitTunnel(t, f, "stopped")
}

func TestTunnelURL(t *testing.T) {
	for _, raw := range []string{"not json", `{"url":"https://bad.example"}`, `{"url":"https://user@fixture.loca.lt"}`, `{"url":"https://fixture.loca.lt/path"}`, `{"url":"http://fixture.loca.lt"}`, `{"url":"https://fixture.loca.lt?query"}`, `{"url":"https://127.0.0.1"}`} {
		if tunnelURL([]byte(raw)) != "" {
			t.Fatal("Accepted invalid tunnel response")
		}
	}
}

func TestTunnelFailures(t *testing.T) {
	for _, mode := range []string{"missing", "invalid", "disconnect", "timeout", "stop"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t, nil)
			t.Cleanup(f.tunnel.shutdown)
			fakeTunnel(f, mode)
			if mode == "missing" {
				f.tunnel.command = func() *exec.Cmd { return exec.Command("missing-node-fixture") }
			}
			if mode == "timeout" {
				f.tunnel.timeout = 100 * time.Millisecond
			}
			f.owner.post("/tunnel/start", nil, 202)
			if mode == "stop" {
				f.owner.post("/tunnel/stop", nil, 202)
				waitTunnel(t, f, "stopped")
			} else {
				waitTunnel(t, f, "failed")
			}
			if f.tunnel.status().URL != "" {
				t.Fatal("Stale URL")
			}
		})
	}
}

func TestTunnelControls(t *testing.T) {
	f := setup(t, nil)
	for _, route := range []string{"/tunnel/start", "/tunnel/stop"} {
		f.guest.post(route, nil, 404)
		other := f.owner
		other.cookie = nil
		other.post(route, nil, 403)
		f.owner.request("POST", route, strings.NewReader(""), "http://"+guestAddress, 403)
	}
	owner := f.owner.request("GET", "/", nil, "", 200).Body.String()
	guest := f.guest.request("GET", "/", nil, "", 200).Body.String()
	for _, label := range []string{"Start tunnel", "Stop tunnel"} {
		if !strings.Contains(owner, label) || strings.Contains(guest, label) {
			t.Fatal("Incorrect tunnel controls")
		}
	}
}
