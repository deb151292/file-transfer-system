package main

import (
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
)

func TestWindowsDrivePicker(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows drive enumeration")
	}
	volumes := drives()
	if len(volumes) == 0 {
		t.Fatal("No Windows drives detected")
	}
	for _, drive := range volumes {
		if len(drive) != 3 || drive[0] < 'A' || drive[0] > 'Z' || drive[1:] != ":\\" {
			t.Fatal("Expected a Windows drive root")
		}
	}
	w := httptest.NewRecorder()
	ownerRouter().ServeHTTP(w, httptest.NewRequest("GET", "http://"+ownerAddress+"/", nil))
	for _, label := range []string{`id="drive"`, `placeholder="C:\Folder"`, "Back to drive selection"} {
		if !strings.Contains(w.Body.String(), label) {
			t.Errorf("Missing Windows control %q", label)
		}
	}
}

func TestUnixFolderSelector(t *testing.T) {
	var body strings.Builder
	if runtime.GOOS == "windows" {
		// Exercise the same embedded template with a non-Windows host fixture.
		if err := page.Execute(&body, struct{ Owner, Windows bool }{Owner: true}); err != nil {
			t.Fatal(err)
		}
	} else {
		w := httptest.NewRecorder()
		ownerRouter().ServeHTTP(w, httptest.NewRequest("GET", "http://"+ownerAddress+"/", nil))
		body.Write(w.Body.Bytes())
	}
	html := body.String()
	if strings.Contains(html, "Windows drive") || strings.Contains(html, `C:\Folder`) ||
		!strings.Contains(html, `placeholder="/path/to/folder"`) || !strings.Contains(html, "Back to folder selection") {
		t.Fatal("Expected a native absolute path example and folder navigation without Windows drive controls")
	}
}

func TestHomePages(t *testing.T) {
	for _, page := range []struct {
		name    string
		address string
		router  http.Handler
		message string
		heading string
	}{
		{"owner", ownerAddress, ownerRouter(), "Sharing is off.", "Owner Dashboard"},
		{"guest", guestAddress, guestRouter(), "Pairing is required to access files.", "Guest Dashboard"},
	} {
		t.Run(page.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			page.router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "http://"+page.address+"/", nil))
			if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), page.message) {
				t.Fatalf("got HTTP %d with body %q, want HTTP 200 with %q", response.Code, response.Body, page.message)
			}
			if !strings.Contains(response.Body.String(), `class="role">`+page.heading+"<") {
				t.Errorf("Missing %s heading", page.heading)
			}
			if page.name == "guest" && strings.Contains(strings.ToLower(response.Body.String()), "owner dashboard") {
				t.Fatal("guest page exposed the owner dashboard")
			}
		})
	}
}

func TestUnpairedGuestRejectsOwnerAndFileRequests(t *testing.T) {
	router := guestRouter()
	for _, request := range []struct {
		method string
		path   string
		status int
	}{
		{http.MethodGet, "/owner", http.StatusNotFound},
		{http.MethodGet, "/dashboard", http.StatusNotFound},
		{http.MethodPost, "/owner/share", http.StatusNotFound},
		{http.MethodGet, "/files", http.StatusNotFound},
		{http.MethodGet, "/files/video.mp4", http.StatusNotFound},
		{http.MethodPost, "/upload", http.StatusNotFound},
		{http.MethodGet, "/download/video.mp4", http.StatusNotFound},
		{http.MethodDelete, "/files/video.mp4", http.StatusNotFound},
		{http.MethodPost, "/", http.StatusMethodNotAllowed},
		{http.MethodDelete, "/", http.StatusMethodNotAllowed},
	} {
		t.Run(request.method+" "+request.path, func(t *testing.T) {
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(request.method, request.path, nil))
			if response.Code != request.status {
				t.Fatalf("got HTTP %d, want %d", response.Code, request.status)
			}
		})
	}
}

func TestGuestAddresses(t *testing.T) {
	listen, host, err := guestAddresses("")
	if err != nil || listen != guestAddress || host != guestAddress {
		t.Fatal("Local mode must use loopback")
	}
	for _, ip := range []string{"0.0.0.0", "127.0.0.1", "localhost", "::1", "192.168.1.42:8081", "224.0.0.1"} {
		if _, _, err := guestAddresses(ip); err == nil {
			t.Errorf("Accepted invalid LAN address %q", ip)
		}
	}
}

func TestLANHostAndOrigin(t *testing.T) {
	const lan = "192.168.1.42:8081"
	s := newSystem()
	s.guestHost = lan
	guest := s.router(false)
	for _, tc := range []struct {
		method, path, host, origin string
		want                       int
	}{
		{"GET", "/", lan, "", 200},
		{"GET", "/status", lan, "http://" + lan, 200},
		{"GET", "/", "0.0.0.0:8081", "", 403},
		{"GET", "/", guestAddress, "", 403},
		{"GET", "/status", "192.168.1.43:8081", "", 403},
		{"POST", "/pair", lan, "", 403},
		{"POST", "/pair", lan, "http://" + ownerAddress, 403},
		{"POST", "/pair", lan, "https://" + lan, 403},
	} {
		r := httptest.NewRequest(tc.method, "http://"+tc.host+tc.path, nil)
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		w := httptest.NewRecorder()
		guest.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%s %s host=%s origin=%s: got %d, want %d", tc.method, tc.path, tc.host, tc.origin, w.Code, tc.want)
		}
	}
	w := httptest.NewRecorder()
	s.router(true).ServeHTTP(w, httptest.NewRequest("GET", "http://192.168.1.42:8080/", nil))
	if w.Code != http.StatusForbidden {
		t.Fatal("Owner accepted a LAN host")
	}
}
