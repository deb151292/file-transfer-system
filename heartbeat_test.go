package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"testing/synctest"
	"time"
)

func TestOwnerHeartbeat(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSystem()
		admin := client{t: t, router: s.router(true), address: ownerAddress}
		checkRunning := func() {
			t.Helper()
			synctest.Wait()
			select {
			case <-s.idle:
				t.Fatal("Unexpected shutdown")
			default:
			}
		}
		admin.post("/heartbeat", nil, 403)
		time.Sleep(30 * time.Second)
		checkRunning()
		admin.cookie = admin.post("/login", url.Values{"code": {s.loginCode}}, 200).Result().Cookies()[0]
		time.Sleep(30 * time.Second)
		checkRunning()

		otherTab := admin
		otherTab.router = s.router(true)
		if admin.post("/heartbeat", nil, 204).Body.Len() != 0 {
			t.Fatal("Heartbeat returned a body")
		}
		for range 6 {
			time.Sleep(3 * time.Second)
			otherTab.post("/heartbeat", nil, 204)
			checkRunning()
		}
		// A refresh just before the old deadline must extend the same timer.
		time.Sleep(14 * time.Second)
		admin.post("/heartbeat", nil, 204)
		time.Sleep(14 * time.Second)
		checkRunning()

		invalid := admin
		invalid.cookie = &http.Cookie{Name: "owner_session", Value: "invalid"}
		invalid.post("/heartbeat", nil, 403)
		invalid.cookie = &http.Cookie{Name: "guest_session", Value: admin.cookie.Value}
		invalid.post("/heartbeat", nil, 403)
		admin.request("POST", "/heartbeat", nil, "", 403)
		admin.request("POST", "/heartbeat", nil, "http://"+guestAddress, 403)
		admin.request("GET", "/heartbeat", nil, "", 405)
		invalid = admin
		invalid.address = guestAddress
		invalid.request("POST", "/heartbeat", nil, "http://"+ownerAddress, 403)
		guest := client{t: t, router: s.router(false), address: guestAddress, cookie: admin.cookie}
		guest.post("/heartbeat", nil, 404)
		guest.request("GET", "/status", nil, "", 200)
		admin.request("GET", "/status", nil, "", 200)
		time.Sleep(time.Second)
		synctest.Wait()
		select {
		case <-s.idle:
		default:
			t.Fatal("Expected shutdown 15 seconds after the last valid heartbeat")
		}
		admin.post("/heartbeat", nil, 403)
	})
}

func TestHeartbeatShutdownRace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSystem()
		admin := client{t: t, router: s.router(true), address: ownerAddress}
		admin.cookie = admin.post("/login", url.Values{"code": {s.loginCode}}, 200).Result().Cookies()[0]
		admin.post("/heartbeat", nil, 204)
		// A signal can start cleanup while the timer callback is running.
		time.AfterFunc(15*time.Second, func() { s.shutdown() })
		time.Sleep(15 * time.Second)
		synctest.Wait()
		admin.post("/heartbeat", nil, 403)
		if s.ownerTimer != nil {
			t.Fatal("Shutdown left the heartbeat timer running")
		}
	})
}

func TestHeartbeatShutdown(t *testing.T) {
	f := setup(t, nil)
	f.pair()
	f.guest.post("/heartbeat", nil, 404)
	guestSession := f.owner
	guestSession.cookie = f.guest.cookie
	guestSession.post("/heartbeat", nil, 403)
	fakeTunnel(f, "running")
	t.Cleanup(f.tunnel.shutdown)
	f.owner.post("/tunnel/start", nil, 202)
	waitTunnel(t, f, "running")
	owner := httptest.NewServer(f.owner.router)
	guest := httptest.NewServer(f.guest.router)
	t.Cleanup(owner.Close)
	t.Cleanup(guest.Close)
	f.owner.post("/heartbeat", nil, 204)
	f.shutdown(owner.Config, guest.Config)
	if f.tunnel.status().State != "stopped" || f.current.ctx.Err() == nil {
		t.Fatal("Shutdown left the tunnel or share active")
	}
	for _, server := range []*httptest.Server{owner, guest} {
		if res, err := server.Client().Get(server.URL); err == nil {
			res.Body.Close()
			t.Error("Server still accepting requests")
		}
	}
}
