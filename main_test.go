package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHomePages(t *testing.T) {
	for _, page := range []struct {
		name    string
		router  http.Handler
		message string
	}{
		{"owner", ownerRouter(), "Sharing is off."},
		{"guest", guestRouter(), "Pairing is required to access files."},
	} {
		t.Run(page.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			page.router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
			if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), page.message) {
				t.Fatalf("got HTTP %d with body %q, want HTTP 200 with %q", response.Code, response.Body, page.message)
			}
			if page.name == "guest" && strings.Contains(response.Body.String(), "Owner dashboard") {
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
