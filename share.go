package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/skip2/go-qrcode"
)

const (
	inviteLifetime       = 5 * time.Minute
	confirmationLifetime = 30 * time.Second
	ownerGrace           = 15 * time.Second
)

type permissions struct {
	Upload   bool
	Download bool
	Delete   bool
}

type share struct {
	guestHost     string
	id            string
	root          *os.Root
	rootPath      string // Absolute path for cross-share checks. Nested Root.Name is relative in Go 1.25.
	expires       time.Time
	timer         *time.Timer
	ctx           context.Context
	cancel        context.CancelFunc
	invite        string
	inviteExpiry  time.Time
	guests        map[string]guestSession
	failures      int
	retryAfter    time.Time
	directory     string
	grants        permissions
	confirmations map[string]confirmation
	files         map[string]*selection
	inbox         string
	uploads       map[string]string
}

type guestSession struct {
	requestID string
	approved  bool
}

type selection struct {
	path string
	info os.FileInfo
}

type system struct {
	idle          chan struct{}
	ownerDeadline time.Time
	ownerTimer    *time.Timer
	tunnel        *tunnel
	transfers     map[string][]string
	guestHost     string
	mu            sync.Mutex
	loginCode     string
	owner         string
	workspace     *share
	shares        map[string]*share
}

func newSystem() *system {
	return &system{
		idle:      make(chan struct{}),
		tunnel:    newTunnel(),
		guestHost: guestAddress,
		loginCode: rand.Text(),
		shares:    make(map[string]*share),
		transfers: make(map[string][]string),
	}
}

type endpoint struct {
	*system
	ownerSide bool
	address   string
	cookie    string
}

func (s *system) router(owner bool) *http.ServeMux {
	e := endpoint{s, owner, s.guestHost, "guest_session"}
	mux := http.NewServeMux()
	if owner {
		e.address = ownerAddress
		e.cookie = "owner_session"
		mux.HandleFunc("POST /login", e.action(e.login))
		mux.HandleFunc("POST /heartbeat", e.action(e.heartbeat))
		mux.HandleFunc("GET /network", e.action(e.network))
		mux.HandleFunc("POST /network", e.action(e.selectIP))
		mux.HandleFunc("POST /tunnel/start", e.controlTunnel)
		mux.HandleFunc("POST /tunnel/stop", e.controlTunnel)
		mux.HandleFunc("POST /root", e.action(e.openRoot))
		mux.HandleFunc("POST /mkdir", e.action(e.mkdir))
		mux.HandleFunc("POST /publish", e.action(e.publish))
		mux.HandleFunc("GET /qr", e.qr)
		mux.HandleFunc("POST /share", e.action(e.start))
		mux.HandleFunc("POST /approve", e.action(e.approve))
		mux.HandleFunc("POST /revoke", e.action(e.revoke))
	} else {
		mux.HandleFunc("POST /pair", e.action(e.pair))
	}
	mux.HandleFunc("GET /{$}", e.home)
	mux.HandleFunc("GET /explorer.css", e.asset("text/css", styles))
	mux.HandleFunc("GET /explorer.js", e.asset("text/javascript", script))
	mux.HandleFunc("GET /status", e.status)
	mux.HandleFunc("GET /files", e.fileRoute(e.list))
	mux.HandleFunc("GET /zip", e.fileRoute(e.archive))
	mux.HandleFunc("POST /upload", e.fileRoute(e.upload))
	mux.HandleFunc("GET /preview", e.fileRoute(e.preview))
	mux.HandleFunc("GET /download", e.fileRoute(e.download))
	mux.HandleFunc("POST /delete/prepare", e.fileRoute(e.action(e.prepare)))
	mux.HandleFunc("POST /delete/confirm", e.fileRoute(e.action(e.confirm)))
	return mux
}

// Keep the file routes unavailable to unpaired guests.
func (e endpoint) fileRoute(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !e.ownerSide && e.session(r) == "" {
			w.Header().Set("Cache-Control", "no-store")
			http.NotFound(w, r)
			return
		}
		next(w, r)
	}
}

func (e endpoint) check(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	origins := r.Header.Values("Origin")
	address := e.address
	origin := "http://" + address
	if !e.ownerSide {
		e.mu.Lock()
		address = e.guestHost
		e.mu.Unlock()
		origin = "http://" + address
		// LocalTunnel rewrites only the first Host on a connection. Later
		// requests can retain the assigned public hostname.
		remote := e.tunnel.status().URL
		if remote != "" && (r.Host == "127.0.0.1" || r.Host == strings.TrimPrefix(remote, "https://")) {
			address, origin = r.Host, remote
		}
	}
	if r.Host != address || (r.Method == http.MethodPost && len(origins) == 0) ||
		(len(origins) != 0 && (len(origins) != 1 || origins[0] != origin)) {
		http.Error(w, "Invalid host or origin.", http.StatusForbidden)
		return false
	}
	return true
}

func (e endpoint) action(fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !e.check(w, r) {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		if r.ParseForm() != nil {
			http.Error(w, "Invalid request.", 400)
			return
		}
		e.mu.Lock()
		defer e.mu.Unlock()
		e.expire()
		fn(w, r)
	}
}

func (e endpoint) session(r *http.Request) string {
	c, err := r.Cookie(e.cookie)
	if err != nil {
		return ""
	}
	return c.Value
}

func (e endpoint) setSession(w http.ResponseWriter) string {
	id := rand.Text()
	http.SetCookie(w, &http.Cookie{Name: e.cookie, Value: id, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
	return id
}

func (e endpoint) isOwner(r *http.Request) bool {
	return e.ownerSide && e.owner != "" && e.session(r) == e.owner
}

func (e endpoint) login(w http.ResponseWriter, r *http.Request) {
	if e.loginCode == "" || subtle.ConstantTimeCompare([]byte(r.PostForm.Get("code")), []byte(e.loginCode)) != 1 {
		http.Error(w, "Invalid or used sign-in code.", 403)
		return
	}
	e.loginCode = ""
	e.owner = e.setSession(w)
}

// action holds the system lock. All owner tabs renew the same deadline.
func (e endpoint) heartbeat(w http.ResponseWriter, r *http.Request) {
	if !e.isOwner(r) {
		http.Error(w, "Sign in first.", http.StatusForbidden)
		return
	}
	e.ownerDeadline = time.Now().Add(ownerGrace)
	if e.ownerTimer == nil {
		e.ownerTimer = time.AfterFunc(ownerGrace, e.checkHeartbeat)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *system) checkHeartbeat() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ownerTimer == nil {
		return
	}
	if remaining := time.Until(s.ownerDeadline); remaining > 0 {
		s.ownerTimer.Reset(remaining)
		return
	}
	s.owner = ""
	s.ownerTimer = nil
	close(s.idle)
}

func newScope(root *os.Root, rootPath string) *share {
	ctx, cancel := context.WithCancel(context.Background())
	return &share{id: rand.Text(), root: root, rootPath: rootPath, ctx: ctx, cancel: cancel, confirmations: make(map[string]confirmation)}
}

func (sh *share) close() {
	if sh.timer != nil {
		sh.timer.Stop()
	}
	sh.cancel()
	for token := range sh.confirmations {
		sh.discard(token)
	}
	sh.root.Close()
}

func (s *system) end() {
	for id, sh := range s.shares {
		sh.close()
		delete(s.shares, id)
	}
	if s.workspace != nil {
		s.workspace.close()
		s.workspace = nil
	}
}

func (s *system) expire() {
	s.expireAt(time.Now())
}

func (s *system) expireAt(now time.Time) {
	for id, sh := range s.shares {
		if !sh.expires.IsZero() && !now.Before(sh.expires) {
			delete(s.shares, id)
			sh.close()
		}
	}
}

func (e endpoint) openRoot(w http.ResponseWriter, r *http.Request) {
	if !e.isOwner(r) {
		http.Error(w, "Sign in first.", 403)
		return
	}
	folder := r.PostForm.Get("folder")
	if !filepath.IsAbs(folder) {
		http.Error(w, "Enter an absolute folder path.", 400)
		return
	}
	folder = filepath.Clean(folder)
	root, err := os.OpenRoot(folder)
	if err != nil {
		http.Error(w, "Cannot open this folder.", 400)
		return
	}
	if e.workspace != nil {
		e.workspace.close()
	}
	e.workspace = newScope(root, folder)
}

func (e endpoint) start(w http.ResponseWriter, r *http.Request) {
	if !e.isOwner(r) || e.workspace == nil || e.workspace.id != r.PostForm.Get("workspace") {
		http.Error(w, "Select a trusted root first.", 403)
		return
	}
	paths := r.PostForm["file"]
	directory := r.PostForm.Get("directory")
	if (len(paths) == 0) == (directory == "") {
		http.Error(w, "Choose individual files or one directory.", 400)
		return
	}
	var duration time.Duration
	if r.PostForm.Has("noExpiry") {
		if len(r.PostForm["noExpiry"]) != 1 || r.PostForm.Get("noExpiry") != "on" || r.PostForm.Has("minutes") {
			http.Error(w, "Choose either No expiry or a duration.", 400)
			return
		}
	} else {
		minutes, err := strconv.Atoi(r.PostForm.Get("minutes"))
		if err != nil || len(r.PostForm["minutes"]) != 1 || minutes < 1 || minutes > 1440 {
			http.Error(w, "Choose an expiry between 1 and 1440 minutes.", 400)
			return
		}
		duration = time.Duration(minutes) * time.Minute
	}
	files := make(map[string]*selection)
	seen := make(map[string]bool)
	for _, path := range paths {
		info, err := regular(e.workspace.root, path)
		if err != nil || seen[path] {
			http.Error(w, "Select distinct regular files.", 400)
			return
		}
		seen[path] = true
		files[rand.Text()] = &selection{path, info}
	}
	base := "."
	if directory != "" {
		info, err := inspect(e.workspace.root, directory)
		if err != nil || !info.IsDir() {
			http.Error(w, "Choose an available directory.", 400)
			return
		}
		base = directory
	}
	root, err := e.workspace.root.OpenRoot(base)
	if err != nil {
		http.Error(w, "Folder unavailable.", 409)
		return
	}
	sh := newScope(root, filepath.Join(e.workspace.rootPath, base))
	sh.guestHost = e.guestHost
	sh.directory = directory
	sh.guests = make(map[string]guestSession)
	sh.files = files
	sh.uploads = make(map[string]string)
	sh.inbox = partialPrefix + "inbox-" + sh.id
	sh.grants = permissions{r.PostForm.Get("upload") == "on", r.PostForm.Get("download") == "on", r.PostForm.Get("delete") == "on"}
	now := time.Now()
	sh.invite = rand.Text()
	sh.inviteExpiry = now.Add(inviteLifetime)
	e.shares[sh.id] = sh
	if duration > 0 {
		sh.expires = now.Add(duration)
		sh.timer = time.AfterFunc(duration, func() {
			e.mu.Lock()
			defer e.mu.Unlock()
			e.expire()
		})
	}
	writeJSON(w, map[string]string{"id": sh.id})
}

func (e endpoint) pair(w http.ResponseWriter, r *http.Request) {
	sh := e.shares[r.PostForm.Get("share")]
	code := r.PostForm.Get("code")
	now := time.Now()
	if sh == nil || !now.Before(sh.inviteExpiry) {
		http.Error(w, "Invalid or expired guest code.", 403)
		return
	}
	if now.Before(sh.retryAfter) {
		http.Error(w, "Too many attempts. Try again in one minute.", 429)
		return
	}
	if subtle.ConstantTimeCompare([]byte(sh.invite), []byte(code)) != 1 {
		sh.failures++
		if sh.failures == 5 {
			sh.retryAfter = now.Add(time.Minute)
			sh.failures = 0
		}
		http.Error(w, "Invalid or expired guest code.", 403)
		return
	}
	if _, exists := sh.guests[e.session(r)]; exists {
		http.Error(w, "This session has already requested access.", 403)
		return
	}
	sh.failures = 0
	sh.guests[e.setSession(w)] = guestSession{requestID: rand.Text()}
}

func (e endpoint) approve(w http.ResponseWriter, r *http.Request) {
	sh := e.shares[r.PostForm.Get("share")]
	if !e.isOwner(r) || sh == nil {
		http.Error(w, "No matching guest awaiting approval.", 403)
		return
	}
	for session, guest := range sh.guests {
		if !guest.approved && guest.requestID == r.PostForm.Get("request") {
			guest.approved = true
			sh.guests[session] = guest
			return
		}
	}
	http.Error(w, "No matching guest awaiting approval.", 403)
}

func (e endpoint) revoke(w http.ResponseWriter, r *http.Request) {
	sh := e.shares[r.PostForm.Get("share")]
	if !e.isOwner(r) || sh == nil {
		http.Error(w, "No matching share.", 403)
		return
	}
	delete(e.shares, sh.id)
	sh.close()
}

func (e endpoint) access(r *http.Request, id string) (*share, permissions) {
	if e.isOwner(r) && e.workspace != nil && e.workspace.id == id {
		return e.workspace, permissions{true, true, true}
	}
	sh := e.shares[id]
	if !e.ownerSide && sh != nil && sh.guests[e.session(r)].approved {
		return sh, sh.grants
	}
	return nil, permissions{}
}

func writeJSON(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(data)
}

func (sh *share) link() string {
	if sh.invite == "" || (!sh.expires.IsZero() && !time.Now().Before(sh.inviteExpiry)) {
		return ""
	}
	return "http://" + sh.guestHost + "/?share=" + sh.id
}

func (sh *share) remoteLink(base string) string {
	if base == "" || sh.link() == "" {
		return ""
	}
	return base + "/?share=" + sh.id
}

func (e endpoint) qr(w http.ResponseWriter, r *http.Request) {
	if !e.check(w, r) {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.expire()
	sh := e.shares[r.URL.Query().Get("share")]
	if !e.isOwner(r) || sh == nil || sh.link() == "" {
		http.Error(w, "Link unavailable.", 403)
		return
	}
	link := sh.link()
	if r.URL.Query().Get("remote") == "1" {
		link = sh.remoteLink(e.tunnel.status().URL)
	}
	if link == "" {
		http.Error(w, "Link unavailable.", 403)
		return
	}
	png, err := qrcode.Encode(link, qrcode.Medium, 256)
	if err != nil {
		http.Error(w, "QR unavailable.", 500)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Write(png)
}

type shareStatus struct {
	RemoteLink        string
	NoExpiry          bool
	ID, Link, Code    string
	Pending, Approved bool
	Requests          []string
	Expires           time.Time `json:",omitzero"`
	Grants            permissions
	Files             []string
	Uploads           map[string]string
}

func (e endpoint) status(w http.ResponseWriter, r *http.Request) {
	if !e.check(w, r) {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.expire()
	state := struct {
		Tunnel                      tunnelStatus
		SignedIn, Pending, Approved bool
		NoExpiry                    bool
		Share, Folder               string
		Grants, Access              permissions
		Expires                     time.Time `json:",omitzero"`
		Drives                      []string
		Shares                      []shareStatus
	}{SignedIn: e.isOwner(r)}
	if state.SignedIn {
		state.Tunnel = e.tunnel.status()
		state.Drives = drives()
		if e.workspace != nil {
			state.Share = e.workspace.id
			state.Folder = e.workspace.rootPath
			state.Access = permissions{true, true, true}
		}
		for _, sh := range e.shares {
			item := shareStatus{ID: sh.id, Link: sh.link(), Expires: sh.expires, Grants: sh.grants, Uploads: sh.uploads}
			item.NoExpiry = sh.expires.IsZero()
			item.RemoteLink = sh.remoteLink(state.Tunnel.URL)
			if item.Link != "" && time.Now().Before(sh.inviteExpiry) {
				item.Code = sh.invite
			}
			for _, guest := range sh.guests {
				if guest.approved {
					item.Approved = true
				} else {
					item.Requests = append(item.Requests, guest.requestID)
				}
			}
			sort.Strings(item.Requests)
			item.Pending = len(item.Requests) != 0
			if sh.directory != "" {
				item.Files = []string{sh.directory + "/"}
			} else {
				for _, file := range sh.files {
					item.Files = append(item.Files, file.path)
				}
			}
			sort.Strings(item.Files)
			state.Shares = append(state.Shares, item)
		}
		sort.Slice(state.Shares, func(i, j int) bool { return state.Shares[i].ID < state.Shares[j].ID })
	} else if !e.ownerSide && e.session(r) != "" {
		id := r.URL.Query().Get("share")
		for _, sh := range e.shares {
			if id != "" && id != sh.id {
				continue
			}
			if guest, ok := sh.guests[e.session(r)]; ok {
				state.Share = sh.id
				state.Approved = guest.approved
				state.Pending = !guest.approved
				if guest.approved {
					if sh.directory != "" {
						state.Folder = path.Base(sh.directory)
					}
					state.Access = sh.grants
					state.Grants = sh.grants
					state.Expires = sh.expires
					state.NoExpiry = sh.expires.IsZero()
				}
			}
		}
	}
	writeJSON(w, state)
}
