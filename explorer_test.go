package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestFileOnlyShare(t *testing.T) {
	f := setup(t, nil)
	for _, dir := range []string{"one", "two"} {
		f.owner.post("/mkdir", url.Values{"name": {dir}}, 200)
		if err := f.files.WriteFile(dir+"/video.mp4", []byte(dir), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.files.WriteFile("one/sibling.txt", []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	f.owner.post("/share", url.Values{"workspace": {f.owner.share}, "folder": {f.files.Name()}, "minutes": {"60"}}, 400)
	f.owner.post("/share", url.Values{"workspace": {f.owner.share}, "file": {"one"}, "minutes": {"60"}}, 400)
	f.create(url.Values{"file": {"two/video.mp4"}})
	other := f.guest
	f.create(url.Values{"file": {"one/video.mp4"}, "upload": {"on"}, "download": {"on"}, "delete": {"on"}})
	code := f.current.invite
	if strings.Contains(f.current.link(), f.files.Name()) {
		t.Fatal("Absolute path in link")
	}
	qr := f.owner.request("GET", "/qr?share="+f.current.id, nil, "", 200)
	if !bytes.HasPrefix(qr.Body.Bytes(), []byte("\x89PNG")) {
		t.Fatal("Expected QR image")
	}
	f.pair()
	c := f.guest
	guestPage := c.request("GET", "/", nil, "", 200).Body.String()
	for _, control := range []string{"changeRoot", "newFolder", "shareDialog", "drive", "cards"} {
		if strings.Contains(guestPage, "id=\""+control+"\"") {
			t.Fatalf("Guest received owner control %s", control)
		}
	}
	if strings.Contains(c.request("GET", "/status", nil, "", 200).Body.String(), f.files.Name()) {
		t.Fatal("Guest status disclosed the root")
	}
	w := c.request("GET", c.file("/files", ""), nil, "", 200)
	var list []entry
	if json.Unmarshal(w.Body.Bytes(), &list) != nil || len(list) != 1 || list[0].Name != "video.mp4" || list[0].ID != c.id {
		t.Fatal("Unexpected share listing")
	}
	for _, id := range []string{"one", "one/sibling.txt", "../sample.txt", "two/video.mp4", other.id} {
		for _, route := range []string{"/preview", "/download"} {
			c.request("GET", c.file(route, id), nil, "", 404)
		}
		c.post("/delete/prepare", url.Values{"id": {id}}, 400)
	}
	c.request("GET", c.file("/files", "")+"&dir=one", nil, "", 404)
	c.request("GET", "/files?share="+other.share, nil, "", 404)
	c.request("GET", c.file("/zip", "")+"&dir=one", nil, "", 404)
	c.request("GET", "/qr", nil, "", 404)
	c.post("/mkdir", nil, 404)
	c.post("/publish", nil, 404)
	c.post("/share", nil, 404)
	c.request("POST", c.file("/upload", "test.txt")+"&dir=two", strings.NewReader("test"), "http://"+c.address, 400)
	c.request("POST", c.file("/upload", "test.txt"), strings.NewReader("test"), "http://"+c.address, 201)
	c.request("POST", c.file("/upload", "test.txt"), strings.NewReader("other"), "http://"+c.address, 409)
	if strings.Contains(c.request("GET", c.file("/files", ""), nil, "", 200).Body.String(), "test.txt") {
		t.Fatal("Private submission exposed")
	}
	for id := range f.current.uploads {
		c.request("GET", c.file("/preview", id), nil, "", 404)
		f.owner.post("/publish", url.Values{"share": {f.current.id}, "id": {id}}, 200)
	}
	if !strings.Contains(c.request("GET", c.file("/files", ""), nil, "", 200).Body.String(), "test.txt") {
		t.Fatal("Published file absent")
	}
	if c.request("GET", c.file("/download", c.id), nil, "", 200).Body.String() != "one" {
		t.Fatal("Wrong file")
	}
	token := c.prepare(c.id)
	c.post("/delete/confirm", token, 200)
	if data, err := f.files.ReadFile("two/video.mp4"); err != nil || string(data) != "two" {
		t.Fatal("Other share changed")
	}
	f.owner.post("/revoke", url.Values{"share": {c.share}}, 200)
	if f.shares[other.share] == nil {
		t.Fatal("Revoking one share affected another")
	}
	c.post("/pair", url.Values{"code": {code}}, 403)
	c.request("GET", c.file("/files", ""), nil, "", 404)
}

func TestViewOnlyAndReplacement(t *testing.T) {
	f := setup(t, nil)
	f.pair()
	c := f.guest
	w := c.request("GET", c.file("/preview", c.id), nil, "", 200)
	if w.Body.String() != "sample" || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") {
		t.Fatal("Invalid preview")
	}
	c.request("GET", c.file("/download", c.id), nil, "", 403)
	c.request("POST", c.file("/upload", "x"), strings.NewReader("x"), "http://"+c.address, 403)
	c.post("/delete/prepare", url.Values{"id": {c.id}}, 403)
	if err := f.files.Rename("sample.txt", "original"); err != nil {
		t.Fatal(err)
	}
	if err := f.files.WriteFile("sample.txt", []byte("sample"), 0600); err != nil {
		t.Fatal(err)
	}
	c.request("GET", c.file("/preview", c.id), nil, "", 404)
	if c.request("GET", c.file("/files", ""), nil, "", 200).Body.String() != "[]\n" {
		t.Fatal("Replacement exposed")
	}
}

func TestRootPermissionDenied(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Requires Unix directory permissions")
	}
	f := setup(t, nil)
	dir := t.TempDir()
	if err := os.Chmod(dir, 0000); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0700)
	if root, err := os.OpenRoot(dir); err == nil {
		root.Close()
		t.Skip("Runner can bypass directory permissions")
	}
	f.owner.post("/root", url.Values{"folder": {dir}}, 400)
	f.owner.request("GET", f.owner.file("/files", ""), nil, "", 200)
}

func TestNativePaths(t *testing.T) {
	f := setup(t, nil)
	root := filepath.Join(t.TempDir(), "Sample 资料")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	f.owner.post("/root", url.Values{"folder": {root}}, 200)
	f.owner.share = f.workspace.id
	f.owner.post("/root", url.Values{"folder": {filepath.Join(root, "missing")}}, 400)
	f.owner.post("/root", url.Values{"folder": {"relative"}}, 400)
	f.owner.post("/mkdir", url.Values{"name": {"Folder 1"}}, 200)
	f.owner.post("/mkdir", url.Values{"dir": {"Folder 1"}, "name": {"雪"}}, 200)
	dir := "Folder 1/雪"
	name := "café + 1.txt"
	upload := f.owner.file("/upload", name) + "&dir=" + url.QueryEscape(dir)
	f.owner.request("POST", upload, strings.NewReader("fixture"), "http://"+ownerAddress, 201)
	f.owner.request("POST", upload, strings.NewReader("other"), "http://"+ownerAddress, 409)
	id := dir + "/" + name
	list := f.owner.request("GET", f.owner.file("/files", "")+"&dir="+url.QueryEscape(dir), nil, "", 200)
	var entries []entry
	if json.Unmarshal(list.Body.Bytes(), &entries) != nil || len(entries) != 1 || entries[0].ID != id {
		t.Fatal("Expected a slash-separated explorer ID")
	}
	f.create(url.Values{"file": {id}, "download": {"on"}})
	f.pair()
	if f.guest.request("GET", f.guest.file("/download", f.guest.id), nil, "", 200).Body.String() != "fixture" {
		t.Fatal("Download mismatch")
	}
	zip := f.owner.request("GET", f.owner.file("/zip", "")+"&dir=Folder+1", nil, "", 200)
	checkArchive(t, zip.Body.Bytes(), map[string]string{"雪/" + name: "fixture"})
	f.owner.post("/delete/confirm", f.owner.prepare(id), 200)
	f.guest.request("GET", f.guest.file("/download", f.guest.id), nil, "", 404)
	f.owner.post("/delete/confirm", f.owner.prepare("Folder 1"), 200)
}

func TestOwnerFolderArchive(t *testing.T) {
	f := setup(t, nil)
	f.owner.post("/mkdir", url.Values{"name": {"folder"}}, 200)
	f.owner.post("/mkdir", url.Values{"name": {"nested"}, "dir": {"folder"}}, 200)
	f.owner.request("POST", f.owner.file("/upload", "example.html")+"&dir=folder/nested", strings.NewReader("fixture"), "http://"+ownerAddress, 201)
	f.owner.request("GET", f.owner.file("/preview", "folder/nested/example.html"), nil, "", 415)
	f.owner.request("GET", f.owner.file("/files", "")+"&dir=../", nil, "", 404)
	w := f.owner.request("GET", f.owner.file("/zip", "")+"&dir=folder", nil, "", 200)
	archive, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil || len(archive.File) != 2 || archive.File[1].Name != "nested/example.html" {
		t.Fatal("Invalid ZIP")
	}
}

func TestGuestEntry(t *testing.T) {
	f := setup(t, url.Values{"download": {"on"}})
	code := f.current.invite
	c := f.guest
	if strings.Contains(f.current.link(), code) {
		t.Fatal("Guest code in link")
	}
	for _, route := range []string{"/", "/status"} {
		if strings.Contains(c.request("GET", route, nil, "", 200).Body.String(), code) {
			t.Fatal("Guest code disclosed")
		}
	}
	for _, route := range []string{"/files", "/download", "/preview", "/zip"} {
		c.request("GET", c.file(route, c.id), nil, "", 404)
	}
	c.post("/pair", url.Values{"code": {"wrong"}}, 403)
	f.pair()
	c = f.guest
	c.request("GET", c.file("/files", ""), nil, "", 200)
	newBrowser := c
	newBrowser.cookie = nil
	newBrowser.request("GET", c.file("/files", ""), nil, "", 404)
	newBrowser.cookie = newBrowser.post("/pair", url.Values{"code": {code}}, 200).Result().Cookies()[0]
	newBrowser.request("GET", c.file("/files", ""), nil, "", 404)
	c.request("GET", c.file("/files", ""), nil, "", 200)
	f.owner.post("/revoke", url.Values{"share": {c.share}}, 200)
	newBrowser.post("/pair", url.Values{"code": {code}}, 403)
}

func TestGuestGuessLimit(t *testing.T) {
	f := setup(t, nil)
	for i := 0; i < 5; i++ {
		f.guest.post("/pair", url.Values{"code": {"wrong"}}, 403)
	}
	f.guest.post("/pair", url.Values{"code": {f.current.invite}}, 429)
}

func TestOwnerLanding(t *testing.T) {
	s := newSystem()
	c := client{t: t, router: s.router(true), address: ownerAddress}
	page := c.request("GET", "/", nil, "", 200).Body.String()
	if !strings.Contains(page, "Open Directory") || strings.Contains(page, "Console code") {
		t.Fatal("Expected directory selection without a code input")
	}
	c.post("/root", url.Values{"folder": {t.TempDir()}}, 403)
	c.cookie = c.post("/login", url.Values{"code": {s.loginCode}}, 200).Result().Cookies()[0]
	c.request("GET", "/files", nil, "", 404)
	if s.workspace != nil {
		t.Fatal("Workspace opened before directory selection")
	}
	c.post("/root", url.Values{"folder": {t.TempDir()}}, 200)
	defer s.end()
	c.share = s.workspace.id
	c.request("GET", c.file("/files", ""), nil, "", 200)
}

func TestSharedDirectory(t *testing.T) {
	f := setup(t, nil)
	for _, dir := range []string{"shared", "shared/one", "shared/two", "sibling"} {
		if err := f.files.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"shared/one/a.txt", "shared/two/b.txt", "shared/one/.transfer-part", "sibling/secret.txt"} {
		if err := f.files.WriteFile(name, []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	f.create(url.Values{"directory": {"shared"}})
	f.pair()
	f.guest.request("GET", f.guest.file("/zip", "")+"&dir=one", nil, "", 403)
	f.create(url.Values{"directory": {"shared"}, "download": {"on"}, "delete": {"on"}})
	f.pair()
	c := f.guest
	ids := func(dir string) map[string]string {
		t.Helper()
		var list []entry
		w := c.request("GET", c.file("/files", "")+"&dir="+url.QueryEscape(dir), nil, "", 200)
		if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
			t.Fatal(err)
		}
		result := make(map[string]string)
		for _, item := range list {
			result[item.Name] = item.ID
		}
		return result
	}
	root := ids("")
	if len(root) != 2 || root["one"] == "" || root["two"] == "" || root["one"] == "one" {
		t.Fatal("Unexpected shared root")
	}
	nested := ids(root["one"])
	if len(nested) != 1 || nested["a.txt"] == "" {
		t.Fatal("Unexpected nested listing")
	}
	c.request("GET", c.file("/files", "")+"&dir=../sibling", nil, "", 404)
	c.request("GET", c.file("/download", "../sibling/secret.txt"), nil, "", 404)
	c.post("/delete/prepare", url.Values{"id": {root["one"]}}, 400) // Contains a partial upload.
	c.post("/mkdir", nil, 404)
	query := c.file("/zip", "") + "&dir=" + root["one"] + "&dir=" + root["two"]
	c.request("GET", query+"&dir=../sibling", nil, "", 404)
	w := c.request("GET", query, nil, "", 200)
	checkArchive(t, w.Body.Bytes(), map[string]string{"one/a.txt": "shared/one/a.txt", "two/b.txt": "shared/two/b.txt"})
	c.post("/delete/confirm", c.prepare(nested["a.txt"]), 200)
	if len(ids(root["one"])) != 0 {
		t.Fatal("Deleted file still listed")
	}
}

func TestArchiveOverlapsAndNames(t *testing.T) {
	f := setup(t, nil)
	for _, dir := range []string{"one", "one/docs", "two", "two/docs"} {
		if err := f.files.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{"one/docs/a.txt", "two/docs/a.txt"} {
		if err := f.files.WriteFile(file, []byte(file), 0600); err != nil {
			t.Fatal(err)
		}
	}
	base := f.owner.file("/zip", "")
	w := f.owner.request("GET", base+"&dir=one/docs&dir=two/docs", nil, "", 200)
	checkArchive(t, w.Body.Bytes(), map[string]string{"docs/a.txt": "one/docs/a.txt", "docs (2)/a.txt": "two/docs/a.txt"})
	w = f.owner.request("GET", base+"&dir=one&dir=one/docs&dir=two", nil, "", 200)
	checkArchive(t, w.Body.Bytes(), map[string]string{"one/docs/a.txt": "one/docs/a.txt", "two/docs/a.txt": "two/docs/a.txt"})
	f.owner.request("GET", base+"&dir=one&dir=../outside", nil, "", 404)
	f.owner.request("GET", base+"&dir=one&dir=%ZZ", nil, "", 400)
}

func directoryFixture(t *testing.T, grant bool) (*fixture, string) {
	t.Helper()
	f := setup(t, nil)
	for _, name := range []string{"shared", "shared/empty", "shared/tree", "shared/tree/nested"} {
		if err := f.files.Mkdir(name, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.files.WriteFile("shared/tree/nested/a.txt", []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	settings := url.Values{"directory": {"shared"}}
	if grant {
		settings.Set("delete", "on")
	}
	f.create(settings)
	f.pair()
	var list []entry
	w := f.guest.request("GET", f.guest.file("/files", ""), nil, "", 200)
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || len(list) != 2 {
		t.Fatal("Missing folders")
	}
	for _, item := range list {
		if item.Name == "tree" {
			return f, item.ID
		}
	}
	t.Fatal("Missing tree")
	return nil, ""
}

func TestDeleteDirectories(t *testing.T) {
	for _, role := range []string{"owner", "guest"} {
		t.Run(role, func(t *testing.T) {
			f, tree := directoryFixture(t, true)
			c, empty := f.owner, "shared/empty"
			if role == "guest" {
				c = f.guest
				for id, item := range f.current.files {
					if item.path == "empty" {
						empty = id
					}
				}
			} else {
				tree = "shared/tree"
			}
			c.prepare(tree) // Dismiss the prompt without submitting it.
			if _, err := f.files.Lstat("shared/tree/nested/a.txt"); err != nil {
				t.Fatal(err)
			}
			c.post("/delete/confirm", c.prepare(empty), 200)
			token := c.prepare(tree)
			c.post("/delete/confirm", token, 200)
			c.post("/delete/confirm", token, 409)
			for _, dir := range []string{"shared/empty", "shared/tree"} {
				if _, err := f.files.Lstat(dir); !os.IsNotExist(err) {
					t.Fatal("Directory still exists")
				}
			}
			if len(f.current.files) != 0 {
				t.Fatal("Stale directory IDs")
			}
			f.intact(t, "sample")
		})
	}
}

func TestDirectoryDenials(t *testing.T) {
	f, id := directoryFixture(t, false)
	f.guest.post("/delete/prepare", url.Values{"id": {id}}, 403)
	f.owner.post("/delete/prepare", url.Values{"id": {"shared"}}, 400)
	for _, root := range []string{"", ".", "..", "C:/", "shared/tree/.."} {
		f.owner.post("/delete/prepare", url.Values{"id": {root}}, 400)
	}
	f.create(url.Values{"directory": {"shared"}, "delete": {"on"}})
	f.pair()
	for _, target := range []string{"", ".", "tree", "../shared", "shared"} {
		f.guest.post("/delete/prepare", url.Values{"id": {target}}, 400)
	}
	f.create(url.Values{"delete": {"on"}})
	f.pair()
	f.guest.post("/delete/prepare", url.Values{"id": {"shared/tree"}}, 400)
	if _, err := f.files.Lstat("shared/tree/nested/a.txt"); err != nil {
		t.Fatal(err)
	}
}

func TestDirectoryChanges(t *testing.T) {
	for _, scenario := range []string{"modified", "partial", "revoked", "active"} {
		t.Run(scenario, func(t *testing.T) {
			f, id := directoryFixture(t, true)
			token := f.guest.prepare(id)
			want := 409
			switch scenario {
			case "modified":
				if err := f.files.WriteFile("shared/tree/nested/a.txt", []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			case "partial":
				if err := f.files.WriteFile("shared/tree/nested/.transfer-part", nil, 0600); err != nil {
					t.Fatal(err)
				}
			case "revoked":
				f.owner.post("/revoke", url.Values{"share": {f.current.id}}, 200)
				want = 403
			case "active":
				f.mu.Lock()
				done := f.trackTransfer(f.workspace, "shared/tree/nested/a.txt")
				f.mu.Unlock()
				defer done()
			}
			f.guest.post("/delete/confirm", token, want)
			if _, err := f.files.Lstat("shared/tree/nested/a.txt"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestShareDeadline(t *testing.T) {
	f := setup(t, url.Values{"noExpiry": {"on"}})
	f.pair()
	permanent := f.current
	if !permanent.expires.IsZero() || permanent.timer != nil {
		t.Fatal("Unexpected deadline")
	}
	for _, c := range []client{f.owner, f.guest} {
		body := c.request("GET", "/status", nil, "", 200).Body.String()
		if !strings.Contains(body, `"NoExpiry":true`) || strings.Contains(body, `"Expires":`) {
			t.Fatal("Incorrect expiry summary")
		}
	}
	f.create(nil)
	timed := f.current
	if !timed.expires.After(time.Now()) || timed.timer == nil {
		t.Fatal("Expected timed share")
	}
	f.mu.Lock()
	permanent.inviteExpiry = time.Now().Add(-time.Minute)
	f.expireAt(time.Now().Add(48 * time.Hour))
	f.mu.Unlock()
	if f.shares[timed.id] != nil || f.shares[permanent.id] == nil {
		t.Fatal("Wrong share expired")
	}
	f.guest.share = permanent.id
	f.guest.post("/pair", url.Values{"code": {permanent.invite}}, 403)
	if permanent.link() == "" || strings.Contains(f.owner.request("GET", "/status", nil, "", 200).Body.String(), permanent.invite) {
		t.Fatal("Expected the share link without the expired guest code")
	}
	f.guest.request("GET", f.guest.file("/files", ""), nil, "", 200)
	f.owner.post("/revoke", url.Values{"share": {permanent.id}}, 200)
	f.guest.request("GET", f.guest.file("/files", ""), nil, "", 404)
}

func TestInvalidDeadline(t *testing.T) {
	f := setup(t, nil)
	for _, data := range []url.Values{
		{}, {"minutes": {"0"}}, {"minutes": {"-1"}}, {"minutes": {"1441"}},
		{"minutes": {"bad"}}, {"minutes": {"1", "2"}}, {"noExpiry": {"false"}},
		{"noExpiry": {"on"}, "minutes": {"60"}}, {"noExpiry": {"on"}, "minutes": {""}},
	} {
		data.Set("workspace", f.owner.share)
		data.Set("file", "sample.txt")
		f.owner.post("/share", data, 400)
	}
}

func checkArchive(t *testing.T, data []byte, expected map[string]string) {
	t.Helper()
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range archive.File {
		if item.FileInfo().IsDir() {
			continue
		}
		reader, err := item.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(reader)
		reader.Close()
		want, ok := expected[item.Name]
		if err != nil || !ok || want != string(content) {
			t.Fatalf("Unexpected archive entry %s", item.Name)
		}
		delete(expected, item.Name)
	}
	if len(expected) != 0 {
		t.Fatal("Missing archive entries")
	}
}
