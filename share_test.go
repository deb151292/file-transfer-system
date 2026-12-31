package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

type client struct {
	t       *testing.T
	router  http.Handler
	address string
	cookie  *http.Cookie
	share   string
	id      string
}

func (c client) request(method, path string, body io.Reader, origin string, want int) *httptest.ResponseRecorder {
	c.t.Helper()
	r := httptest.NewRequest(method, "http://"+c.address+path, body)
	if c.cookie != nil {
		r.AddCookie(c.cookie)
	}
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	if method == "POST" && !strings.HasPrefix(path, "/upload") {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	w := httptest.NewRecorder()
	c.router.ServeHTTP(w, r)
	if w.Code != want {
		c.t.Fatalf("%s %s returned %d, want %d: %s", method, path, w.Code, want, w.Body.String())
	}
	return w
}

func (c client) post(path string, data url.Values, want int) *httptest.ResponseRecorder {
	c.t.Helper()
	if data == nil {
		data = url.Values{}
	}
	if !data.Has("share") {
		data.Set("share", c.share)
	}
	return c.request("POST", path, strings.NewReader(data.Encode()), "http://"+c.address, want)
}

func (c client) file(path, name string) string {
	params := url.Values{"share": {c.share}}
	if path == "/upload" {
		params.Set("name", name)
	} else if name != "" {
		params.Set("id", name)
	}
	return path + "?" + params.Encode()
}

func (c client) prepare(name string) url.Values {
	c.t.Helper()
	w := c.post("/delete/prepare", url.Values{"id": {name}}, 200)
	var reply struct{ ID, Token string }
	if json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.ID != name || reply.Token == "" {
		c.t.Fatal("Invalid confirmation")
	}
	return url.Values{"id": {name}, "token": {reply.Token}}
}

type fixture struct {
	*system
	owner, guest client
	files        *os.Root
	current      *share
}

func setup(t *testing.T, grants url.Values) *fixture {
	return setupWithHost(t, grants, guestAddress)
}

func setupWithHost(t *testing.T, grants url.Values, host string) *fixture {
	t.Helper()
	folder := t.TempDir()
	root, err := os.OpenRoot(folder)
	if err != nil {
		t.Fatal(err)
	}
	s := newSystem()
	s.guestHost = host
	t.Cleanup(func() { s.mu.Lock(); defer s.mu.Unlock(); s.end(); root.Close() })
	owner := client{t, s.router(true), ownerAddress, nil, "", ""}
	guest := client{t, s.router(false), host, nil, "", ""}
	owner.post("/share", url.Values{"folder": {folder}}, 403)
	login := url.Values{"code": {s.loginCode}}
	owner.cookie = owner.post("/login", login, 200).Result().Cookies()[0]
	owner.post("/login", login, 403)
	owner.post("/root", url.Values{"folder": {folder}}, 200)
	owner.share = s.workspace.id
	owner.id = "sample.txt"
	if err := root.WriteFile("sample.txt", []byte("sample"), 0600); err != nil {
		t.Fatal(err)
	}
	f := &fixture{s, owner, guest, root, nil}
	f.create(grants)
	return f
}

func TestLANShare(t *testing.T) {
	const host = "192.168.1.42:8081"
	f := setupWithHost(t, nil, host)
	var state struct{ Shares []shareStatus }
	w := f.owner.request("GET", "/status", nil, "", 200)
	if err := json.Unmarshal(w.Body.Bytes(), &state); err != nil || len(state.Shares) != 1 ||
		state.Shares[0].Link != "http://"+host+"/?share="+f.current.id {
		t.Fatal("Expected a LAN guest link")
	}
	f.owner.request("GET", "/qr?share="+f.current.id, nil, "", 200)
	f.pair()
	f.guest.request("GET", f.guest.file("/files", ""), nil, "", 200)
}

func (f *fixture) create(data url.Values) {
	if data == nil {
		data = url.Values{}
	}
	if !data.Has("file") && !data.Has("directory") {
		data.Set("file", "sample.txt")
	}
	data.Set("workspace", f.owner.share)
	if !data.Has("noExpiry") {
		data.Set("minutes", "60")
	}
	w := f.owner.post("/share", data, 200)
	var response map[string]string
	if json.Unmarshal(w.Body.Bytes(), &response) != nil {
		f.owner.t.Fatal("Invalid share response")
	}
	f.current = f.shares[response["id"]]
	f.guest.share = f.current.id
	f.guest.id = ""
	for id := range f.current.files {
		f.guest.id = id
	}
}

func (f *fixture) pair() {
	code := url.Values{"code": {f.current.invite}}
	f.guest.cookie = f.guest.post("/pair", code, 200).Result().Cookies()[0]
	f.guest.post("/pair", code, 403)
	f.guest.post("/delete/prepare", url.Values{"id": {f.guest.id}}, 403)
	f.guest.request("GET", f.guest.file("/files", ""), nil, "", 404)
	f.guest.post("/approve", nil, 404)
	request := f.current.guests[f.guest.cookie.Value].requestID
	f.owner.post("/approve", url.Values{"share": {f.current.id}, "request": {request}}, 200)
}

func (f *fixture) intact(t *testing.T, content string) {
	t.Helper()
	data, err := f.files.ReadFile("sample.txt")
	if err != nil || string(data) != content {
		t.Fatalf("Fixture changed: %q, %v", data, err)
	}
}

func TestInvitationExpiry(t *testing.T) {
	f := setup(t, nil)
	f.mu.Lock()
	f.current.inviteExpiry = time.Now().Add(-time.Second)
	f.mu.Unlock()
	f.guest.post("/pair", url.Values{"code": {f.current.invite}}, 403)
	f.intact(t, "sample")
}

func TestNewShareResetsAccess(t *testing.T) {
	f := setup(t, url.Values{"delete": {"on"}})
	f.pair()
	oldGuest := f.guest
	oldToken := oldGuest.prepare(oldGuest.id)
	ownerToken := f.owner.prepare("sample.txt")
	f.owner.post("/revoke", url.Values{"share": {f.current.id}}, 200)
	f.owner.post("/delete/confirm", ownerToken, 200)
	if err := f.files.WriteFile("sample.txt", []byte("sample"), 0600); err != nil {
		t.Fatal(err)
	}
	f.intact(t, "sample")
	f.create(url.Values{"file": {"sample.txt"}})
	f.pair()
	oldGuest.share = f.current.id
	oldGuest.request("GET", oldGuest.file("/files", ""), nil, "", 404)
	oldGuest.post("/delete/confirm", oldToken, 403)
	f.intact(t, "sample")
	f.guest.post("/delete/prepare", url.Values{"name": {"sample.txt"}}, 403)
	f.intact(t, "sample")
	f.owner.post("/delete/confirm", ownerToken, 409)
	f.intact(t, "sample")
}

func TestPermissionsAndTransfers(t *testing.T) {
	for _, grant := range []string{"upload", "download", "delete", "none"} {
		t.Run(grant, func(t *testing.T) {
			f := setup(t, url.Values{grant: {"on"}})
			f.pair()
			for _, c := range []client{f.owner, f.guest} {
				status := c.request("GET", "/status", nil, "", 200)
				var state struct{ Grants permissions }
				if json.Unmarshal(status.Body.Bytes(), &state) != nil || c.address == guestAddress && state.Grants != (permissions{grant == "upload", grant == "download", grant == "delete"}) {
					t.Fatal("Incorrect permissions")
				}
				list := c.request("GET", c.file("/files", ""), nil, "", 200)
				if !strings.Contains(list.Body.String(), "sample.txt") {
					t.Fatal("Missing file")
				}
				name := c.address[len(c.address)-1:] + ".bin"
				payload := bytes.Repeat([]byte("test data"), 100000)
				upload, download := 201, 200
				if c.address == guestAddress {
					if grant != "upload" {
						upload = 403
					}
					if grant != "download" {
						download = 403
					}
					if grant != "delete" {
						c.post("/delete/prepare", url.Values{"id": {c.id}}, 403)
						c.post("/delete/confirm", f.owner.prepare("sample.txt"), 403)
						f.intact(t, "sample")
					}
				}
				c.request("POST", c.file("/upload", name), bytes.NewReader(payload), "http://"+c.address, upload)
				if upload == 201 {
					c.request("POST", c.file("/upload", name), strings.NewReader("overwrite"), "http://"+c.address, 409)
					stored := name
					if c.address == guestAddress {
						stored = f.current.inbox + "/" + name
					}
					data, err := f.files.ReadFile(stored)
					if err != nil || !bytes.Equal(data, payload) {
						t.Fatal("Upload mismatch")
					}
				}
				id, expected := "0.bin", payload
				if c.address == guestAddress {
					id = c.id
					expected = []byte("sample")
				}
				w := c.request("GET", c.file("/download", id), nil, "", download)
				if download == 200 && !bytes.Equal(w.Body.Bytes(), expected) {
					t.Fatal("Download mismatch")
				}
			}
		})
	}
}

func TestDelete(t *testing.T) {
	for _, side := range []string{"owner", "guest"} {
		t.Run(side, func(t *testing.T) {
			f := setup(t, url.Values{"delete": {"on"}})
			f.pair()
			c, other := f.owner, f.guest
			if side == "guest" {
				c, other = other, c
			}
			name := "sample.txt"
			canceled := c.prepare(c.id)
			f.intact(t, "sample")
			token := c.prepare(c.id)
			c.post("/delete/confirm", canceled, 409)
			f.intact(t, "sample")
			other.post("/delete/confirm", url.Values{"share": {c.share}, "id": {token.Get("id")}, "token": {token.Get("token")}}, 403)
			f.intact(t, "sample")
			anonymous := c
			anonymous.cookie = nil
			denied := 403
			if side == "guest" {
				denied = 404
			}
			anonymous.post("/delete/confirm", token, denied)
			f.intact(t, "sample")
			for _, origin := range []string{"", "http://" + other.address, "https://invalid.example"} {
				c.request("POST", "/delete/confirm", strings.NewReader(token.Encode()), origin, 403)
				f.intact(t, "sample")
			}
			c.request("GET", "/delete/confirm?"+token.Encode(), nil, "", 405)
			f.intact(t, "sample")
			c.post("/delete/confirm", token, 200)
			if _, err := f.files.Lstat(name); !os.IsNotExist(err) {
				t.Fatal("File still present")
			}
			if err := f.files.WriteFile(name, []byte("sample"), 0600); err != nil {
				t.Fatal(err)
			}
			c.post("/delete/confirm", token, 409)
			f.intact(t, "sample")
		})
	}
}

func TestStaleConfirmation(t *testing.T) {
	for _, scenario := range []string{"expired", "revoked", "share expiry", "replacement", "modified", "different name", "permission removed"} {
		t.Run(scenario, func(t *testing.T) {
			f := setup(t, url.Values{"delete": {"on"}})
			f.pair()
			token := f.guest.prepare(f.guest.id)
			want, content := 409, "sample"
			switch scenario {
			case "expired":
				f.mu.Lock()
				c := f.current.confirmations[token.Get("token")]
				c.expires = time.Now().Add(-time.Second)
				f.current.confirmations[token.Get("token")] = c
				f.mu.Unlock()
			case "revoked":
				f.owner.post("/revoke", url.Values{"share": {f.current.id}}, 200)
				want = 403
			case "share expiry":
				f.mu.Lock()
				f.current.expires = time.Now().Add(-time.Second)
				f.mu.Unlock()
				want = 403
			case "replacement":
				if err := f.files.Remove("sample.txt"); err != nil {
					t.Fatal(err)
				}
				if err := f.files.WriteFile("sample.txt", []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			case "modified":
				content = "updated"
				if err := f.files.WriteFile("sample.txt", []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			case "different name":
				token.Set("id", "another.txt")
			case "permission removed":
				f.mu.Lock()
				f.current.grants.Delete = false
				f.mu.Unlock()
				want = 403
			}
			f.guest.post("/delete/confirm", token, want)
			f.intact(t, content)
		})
	}
}

func TestUnsafeTargets(t *testing.T) {
	f := setup(t, url.Values{"delete": {"on"}, "upload": {"on"}, "download": {"on"}})
	f.pair()
	if err := f.files.Mkdir("dir", 0700); err != nil {
		t.Fatal(err)
	}
	if err := f.files.WriteFile(".transfer-part", []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []client{f.owner, f.guest} {
		for _, name := range []string{"", "..", "../sample.txt", "dir/../sample.txt", "C:\\test", "sample.txt:stream", ".transfer-part", "/sample.txt"} {
			c.post("/delete/prepare", url.Values{"id": {name}}, 400)
			f.intact(t, "sample")
			c.request("POST", c.file("/upload", name), strings.NewReader("test"), "http://"+c.address, 400)
			c.request("GET", c.file("/download", name), nil, "", 404)
		}
		list := c.request("GET", c.file("/files", ""), nil, "", 200)
		if strings.Contains(list.Body.String(), ".transfer-") {
			t.Fatal("Partial file visible")
		}
	}
}

func TestSymlink(t *testing.T) {
	f := setup(t, url.Values{"delete": {"on"}, "download": {"on"}})
	f.pair()
	if err := f.files.Symlink("sample.txt", "alias"); err != nil {
		t.Skipf("Symlink unavailable: %v", err)
	}
	if err := f.files.Mkdir("folder", 0700); err != nil {
		t.Fatal(err)
	}
	if err := f.files.Symlink("../sample.txt", "folder/alias"); err != nil {
		t.Fatal(err)
	}
	if err := f.files.Symlink(t.TempDir(), "folder/outside"); err != nil {
		t.Fatal(err)
	}
	f.owner.request("GET", f.owner.file("/files", "")+"&dir=folder/outside", nil, "", 404)
	f.owner.post("/share", url.Values{"workspace": {f.owner.share}, "directory": {"folder/outside"}, "minutes": {"60"}}, 400)
	w := f.owner.request("GET", f.owner.file("/zip", "")+"&dir=folder", nil, "", 200)
	f.owner.post("/delete/prepare", url.Values{"id": {"folder"}}, 400)
	checkArchive(t, w.Body.Bytes(), nil)
	for _, c := range []client{f.owner, f.guest} {
		c.post("/delete/prepare", url.Values{"id": {"alias"}}, 400)
		c.request("GET", c.file("/download", "alias"), nil, "", 404)
		f.intact(t, "sample")
	}
}

type blockedTransfer struct {
	*httptest.ResponseRecorder
	started     chan struct{}
	interrupted chan struct{}
	upload      bool
}

func (b *blockedTransfer) Read(p []byte) (int, error) {
	close(b.started)
	<-b.interrupted
	return 0, io.ErrUnexpectedEOF
}

func (b *blockedTransfer) Write(p []byte) (int, error) {
	if b.upload {
		return b.ResponseRecorder.Write(p)
	}
	close(b.started)
	<-b.interrupted
	return 0, io.ErrClosedPipe
}

func (b *blockedTransfer) SetReadDeadline(time.Time) error {
	if b.upload {
		close(b.interrupted)
	}
	return nil
}

func (b *blockedTransfer) SetWriteDeadline(time.Time) error {
	if !b.upload {
		close(b.interrupted)
	}
	return nil
}

func TestRevokeDuringTransfer(t *testing.T) {
	testInterruptedTransfer(t, func(f *fixture) {
		f.owner.post("/revoke", url.Values{"share": {f.current.id}}, 200)
	})
}

func TestShutdownDuringTransfer(t *testing.T) {
	testInterruptedTransfer(t, func(f *fixture) { f.shutdown() })
}

func testInterruptedTransfer(t *testing.T, stop func(*fixture)) {
	t.Helper()
	for _, path := range []string{"/upload", "/download"} {
		t.Run(path, func(t *testing.T) {
			f := setup(t, url.Values{"upload": {"on"}, "download": {"on"}})
			f.pair()
			c := f.guest
			b := &blockedTransfer{httptest.NewRecorder(), make(chan struct{}), make(chan struct{}), path == "/upload"}
			r := httptest.NewRequest("GET", "http://"+c.address+c.file(path, c.id), nil)
			if path == "/upload" {
				r = httptest.NewRequest("POST", "http://"+c.address+c.file(path, "new.txt"), b)
				r.Header.Set("Origin", "http://"+c.address)
			}
			r.AddCookie(c.cookie)
			done := make(chan struct{})
			go func() {
				defer close(done)
				c.router.ServeHTTP(b, r)
			}()
			select {
			case <-b.started:
			case <-time.After(5 * time.Second):
				t.Fatal("Transfer did not start")
			}
			list := c.request("GET", c.file("/files", ""), nil, "", 200)
			if !strings.Contains(list.Body.String(), "sample.txt") || strings.Contains(list.Body.String(), "new.txt") {
				t.Fatal("Incomplete upload visible")
			}
			stop(f)
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("Transfer did not stop")
			}
			f.intact(t, "sample")
			dir, err := f.files.Open(".")
			if err != nil {
				t.Fatal(err)
			}
			defer dir.Close()
			names, err := dir.Readdirnames(-1)
			if err != nil || len(names) != 1 && !(path == "/upload" && len(names) == 2 && strings.Contains(strings.Join(names, ","), f.current.inbox)) {
				t.Fatal("Transfer left additional files")
			}
		})
	}
}
