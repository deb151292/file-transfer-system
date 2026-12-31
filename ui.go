package main

import (
	_ "embed"
	"html/template"
	"net/http"
	"runtime"
)

//go:embed page.html
var pageSource string

//go:embed explorer.css
var styles []byte

//go:embed explorer.js
var script []byte

func (e endpoint) asset(contentType string, data []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !e.check(w, r) {
			return
		}
		w.Header().Set("Content-Type", contentType)
		w.Write(data)
	}
}

var page = template.Must(template.New("page").Parse(pageSource))

func (e endpoint) home(w http.ResponseWriter, r *http.Request) {
	if !e.check(w, r) {
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' blob:; media-src 'self' blob:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
	page.Execute(w, struct{ Owner, Windows bool }{Owner: e.ownerSide, Windows: runtime.GOOS == "windows"})
}
