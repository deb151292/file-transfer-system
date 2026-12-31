package main

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const partialPrefix = ".transfer-"

func validName(name string) bool {
	return utf8.ValidString(name) && filepath.IsLocal(name) && name != "." &&
		!strings.ContainsAny(name, "/\\:<>\"|?*") &&
		!strings.HasSuffix(name, ".") && !strings.HasSuffix(name, " ") &&
		!strings.HasPrefix(strings.ToLower(name), partialPrefix) &&
		strings.IndexFunc(name, unicode.IsControl) < 0
}

// Check each component before opening it. Root also confines filesystem access.
func inspect(root *os.Root, relative string) (os.FileInfo, error) {
	if relative == "" {
		return root.Lstat(".")
	}
	var info os.FileInfo
	var err error
	current := ""
	for _, part := range strings.Split(relative, "/") {
		if !validName(part) {
			return nil, os.ErrInvalid
		}
		current = path.Join(current, part)
		info, err = root.Lstat(current)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return nil, os.ErrInvalid
		}
	}
	return info, nil
}

func regular(root *os.Root, name string) (os.FileInfo, error) {
	info, err := inspect(root, name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, os.ErrInvalid
	}
	return info, nil
}

func (sh *share) resolve(id string) (string, os.FileInfo, error) {
	if sh.files == nil {
		info, err := regular(sh.root, id)
		return id, info, err
	}
	item := sh.files[id]
	if item == nil {
		return "", nil, os.ErrNotExist
	}
	info, err := regular(sh.root, item.path)
	if err != nil || !unchanged(item.info, info) {
		return "", nil, os.ErrNotExist
	}
	return item.path, info, nil
}

// Guest folder IDs are issued only for directories listed within the shared
// root. A file-only share never resolves a directory, even with a valid ID.
func (sh *share) folder(id string) (string, error) {
	name := id
	if sh.files != nil {
		if sh.directory == "" {
			return "", os.ErrNotExist
		}
		if id != "" {
			item := sh.files[id]
			if item == nil || !item.info.IsDir() {
				return "", os.ErrNotExist
			}
			name = item.path
		}
	}
	info, err := inspect(sh.root, name)
	if err != nil || !info.IsDir() {
		return "", os.ErrNotExist
	}
	if sh.files != nil && id != "" && !os.SameFile(sh.files[id].info, info) {
		return "", os.ErrNotExist
	}
	return name, nil
}

func (sh *share) directoryEntries(id string) ([]entry, error) {
	dir, err := sh.folder(id)
	if err != nil {
		return nil, err
	}
	list, err := entries(sh.root, dir)
	if err != nil || sh.files == nil {
		return list, err
	}
	ids := make(map[string]string)
	for key, item := range sh.files {
		ids[item.path] = key
	}
	for i, row := range list {
		info, err := inspect(sh.root, row.ID)
		if err != nil {
			return nil, err
		}
		key := ids[row.ID]
		if key == "" || !os.SameFile(sh.files[key].info, info) {
			delete(sh.files, key)
			key = rand.Text()
		}
		sh.files[key] = &selection{row.ID, info}
		list[i].ID = key
	}
	return list, nil
}

type entry struct {
	ID, Name, Type string
	Size           int64
	Modified       time.Time
	Folder         bool
}

func metadata(id string, info os.FileInfo) entry {
	kind := strings.ToUpper(strings.TrimPrefix(path.Ext(info.Name()), "."))
	if kind == "" {
		kind = "File"
	}
	if info.IsDir() {
		kind = "Folder"
	}
	return entry{id, info.Name(), kind, info.Size(), info.ModTime(), info.IsDir()}
}

func entries(root *os.Root, dir string) ([]entry, error) {
	info, err := inspect(root, dir)
	if err != nil || !info.IsDir() {
		return nil, os.ErrInvalid
	}
	name := dir
	if name == "" {
		name = "."
	}
	folder, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer folder.Close()
	names, err := folder.Readdirnames(-1)
	if err != nil {
		return nil, err
	}
	list := []entry{}
	for _, name := range names {
		id := path.Join(dir, name)
		if info, err := inspect(root, id); err == nil {
			list = append(list, metadata(id, info))
		}
	}
	return list, nil
}

func (e endpoint) list(w http.ResponseWriter, r *http.Request) {
	if !e.check(w, r) {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.expire()
	q := r.URL.Query()
	sh, _ := e.access(r, q.Get("share"))
	if sh == nil || (!e.ownerSide && (q.Has("path") || (sh.directory == "" && q.Has("dir")))) {
		http.Error(w, "Files unavailable.", 404)
		return
	}
	list := []entry{}
	if e.ownerSide || sh.directory != "" {
		var err error
		list, err = sh.directoryEntries(q.Get("dir"))
		if err != nil {
			http.Error(w, "Cannot read this folder.", 404)
			return
		}
	} else {
		for id := range sh.files {
			if _, info, err := sh.resolve(id); err == nil {
				list = append(list, metadata(id, info))
			}
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Folder != list[j].Folder {
			return list[i].Folder
		}
		return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name)
	})
	writeJSON(w, list)
}

func (e endpoint) mkdir(w http.ResponseWriter, r *http.Request) {
	sh, _ := e.access(r, r.PostForm.Get("share"))
	if sh == nil {
		http.Error(w, "Access denied.", 403)
		return
	}
	dir, name := r.PostForm.Get("dir"), r.PostForm.Get("name")
	info, err := inspect(sh.root, dir)
	if err != nil || !info.IsDir() || !validName(name) {
		http.Error(w, "Invalid folder name.", 400)
		return
	}
	if sh.root.Mkdir(path.Join(dir, name), 0700) != nil {
		http.Error(w, "Folder already exists or cannot be created.", 409)
	}
}

func (e endpoint) publish(w http.ResponseWriter, r *http.Request) {
	sh := e.shares[r.PostForm.Get("share")]
	id := r.PostForm.Get("id")
	if !e.isOwner(r) || sh == nil || sh.uploads[id] == "" {
		http.Error(w, "Submission unavailable.", 403)
		return
	}
	name := sh.uploads[id]
	source := path.Join(sh.inbox, name)
	info, err := sh.root.Lstat(source)
	if err != nil || !info.Mode().IsRegular() || sh.root.Link(source, name) != nil {
		http.Error(w, "Cannot publish. Check for an existing file with this name.", 409)
		return
	}
	if sh.directory == "" {
		sh.files[rand.Text()] = &selection{name, info}
	}
	delete(sh.uploads, id)
	sh.root.Remove(source)
}

// Register under the system lock so deletion sees transfers across shares.
func (s *system) trackTransfer(sh *share, names ...string) func() {
	id := rand.Text()
	for _, name := range names {
		s.transfers[id] = append(s.transfers[id], filepath.Join(sh.root.Name(), name))
	}
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.transfers, id)
	}
}

func interruptTransfer(ctx context.Context, w http.ResponseWriter) func() {
	controller := http.NewResponseController(w)
	stop := context.AfterFunc(ctx, func() {
		controller.SetReadDeadline(time.Now())
		controller.SetWriteDeadline(time.Now())
	})
	return func() { stop() }
}

type transferReader struct {
	ctx    context.Context
	source io.Reader
}

func (t transferReader) Read(p []byte) (int, error) {
	if err := t.ctx.Err(); err != nil {
		return 0, err
	}
	return t.source.Read(p)
}

func (e endpoint) upload(w http.ResponseWriter, r *http.Request) {
	if !e.check(w, r) {
		return
	}
	q := r.URL.Query()
	name, dir := q.Get("name"), q.Get("dir")
	e.mu.Lock()
	e.expire()
	sh, grants := e.access(r, q.Get("share"))
	if sh == nil || !grants.Upload {
		e.mu.Unlock()
		http.Error(w, "Upload denied.", 403)
		return
	}
	if !validName(name) || (!e.ownerSide && (q.Has("dir") || q.Has("path"))) {
		e.mu.Unlock()
		http.Error(w, "Invalid file name or destination.", 400)
		return
	}
	if !e.ownerSide {
		dir = sh.inbox
		if err := sh.root.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			e.mu.Unlock()
			http.Error(w, "Cannot create inbox.", 500)
			return
		}
		info, err := sh.root.Lstat(dir)
		if err != nil || !info.IsDir() {
			e.mu.Unlock()
			http.Error(w, "Inbox unavailable.", 409)
			return
		}
	} else if info, err := inspect(sh.root, dir); err != nil || !info.IsDir() {
		e.mu.Unlock()
		http.Error(w, "Invalid destination.", 400)
		return
	}
	if dir == "" {
		dir = "."
	}
	root, err := sh.root.OpenRoot(dir)
	defer e.trackTransfer(sh, path.Join(dir, name))()
	e.mu.Unlock()
	if err != nil {
		http.Error(w, "Folder unavailable.", 409)
		return
	}
	defer root.Close()
	defer interruptTransfer(sh.ctx, w)()
	partial := partialPrefix + rand.Text()
	f, err := root.OpenFile(partial, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		http.Error(w, "Cannot create temporary file.", 500)
		return
	}
	defer root.Remove(partial)
	n, err := io.Copy(f, transferReader{sh.ctx, r.Body})
	closeErr := f.Close()
	if err != nil || closeErr != nil || (r.ContentLength >= 0 && n != r.ContentLength) {
		http.Error(w, "Upload interrupted.", 400)
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.expire()
	active, grants := e.access(r, q.Get("share"))
	if active != sh || !grants.Upload || r.Context().Err() != nil {
		http.Error(w, "Upload canceled.", 403)
		return
	}
	// Link publishes the complete file atomically and fails if the name exists.
	if err := root.Link(partial, name); err != nil {
		if errors.Is(err, os.ErrExist) {
			http.Error(w, "File already exists.", 409)
			return
		}
		http.Error(w, "Cannot publish file. Check folder permissions and hard link support.", 500)
		return
	}
	if !e.ownerSide {
		sh.uploads[rand.Text()] = name
	}
	w.WriteHeader(http.StatusCreated)
}

func (e endpoint) download(w http.ResponseWriter, r *http.Request) {
	e.serveFile(w, r, false)
}

func (e endpoint) preview(w http.ResponseWriter, r *http.Request) {
	e.serveFile(w, r, true)
}

func (e endpoint) serveFile(w http.ResponseWriter, r *http.Request, preview bool) {
	if !e.check(w, r) {
		return
	}
	q := r.URL.Query()
	e.mu.Lock()
	e.expire()
	sh, grants := e.access(r, q.Get("share"))
	if sh == nil || (!preview && !grants.Download) {
		e.mu.Unlock()
		http.Error(w, "Access denied.", 403)
		return
	}
	id := q.Get("id")
	if !e.ownerSide && (q.Has("name") || q.Has("dir") || q.Has("path")) {
		e.mu.Unlock()
		http.Error(w, "File unavailable.", 404)
		return
	}
	name, info, err := sh.resolve(id)
	if err != nil {
		e.mu.Unlock()
		http.Error(w, "File unavailable.", 404)
		return
	}
	f, err := sh.root.Open(name)
	defer e.trackTransfer(sh, name)()
	e.mu.Unlock()
	if err != nil {
		http.Error(w, "File unavailable.", 404)
		return
	}
	defer f.Close()
	defer interruptTransfer(sh.ctx, w)()
	actual, err := f.Stat()
	if err != nil || !unchanged(info, actual) || sh.ctx.Err() != nil {
		http.Error(w, "File changed or share ended.", 409)
		return
	}
	if preview {
		// Only deliver passive formats. Text is displayed using textContent.
		types := map[string]string{
			".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg",
			".gif": "image/gif", ".webp": "image/webp",
			".txt": "text/plain; charset=utf-8", ".log": "text/plain; charset=utf-8",
			".mp4": "video/mp4", ".webm": "video/webm", ".mp3": "audio/mpeg", ".wav": "audio/wav",
		}
		kind := types[strings.ToLower(path.Ext(name))]
		if kind == "" || (strings.HasPrefix(kind, "text/") && info.Size() > 1<<20) {
			http.Error(w, "Preview unavailable for this file.", 415)
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		w.Header().Set("Content-Type", kind)
		http.ServeContent(w, r, info.Name(), info.ModTime(), f)
		return
	} else {
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": info.Name()}))
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	w.Header().Set("Content-Length", strconv.FormatInt(actual.Size(), 10))
	io.CopyN(w, transferReader{sh.ctx, f}, actual.Size())
}

func (e endpoint) archive(w http.ResponseWriter, r *http.Request) {
	if !e.check(w, r) {
		return
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		http.Error(w, "Invalid directory selection.", 400)
		return
	}
	e.mu.Lock()
	e.expire()
	sh, grants := e.access(r, q.Get("share"))
	if sh == nil || !grants.Download {
		e.mu.Unlock()
		http.Error(w, "Download denied.", 403)
		return
	}
	// Validate the entire request before writing response headers or ZIP bytes.
	dirs := make(map[string]bool)
	for _, id := range q["dir"] {
		dir, err := sh.folder(id)
		if err != nil || dir == "" {
			e.mu.Unlock()
			http.Error(w, "Directory unavailable.", 404)
			return
		}
		dirs[dir] = true
	}
	if len(dirs) == 0 || q.Has("path") {
		e.mu.Unlock()
		http.Error(w, "Select directories to download.", 400)
		return
	}
	root, err := sh.root.OpenRoot(".")
	paths := make([]string, 0, len(dirs))
	for dir := range dirs {
		paths = append(paths, dir)
	}
	defer e.trackTransfer(sh, paths...)()
	e.mu.Unlock()
	if err != nil {
		http.Error(w, "Folder unavailable.", 404)
		return
	}
	defer root.Close()
	defer interruptTransfer(sh.ctx, w)()
	paths = paths[:0]
	for dir := range dirs {
		covered := false
		for parent := path.Dir(dir); parent != "."; parent = path.Dir(parent) {
			if dirs[parent] {
				covered = true
				break
			}
		}
		if !covered {
			paths = append(paths, dir)
		}
	}
	sort.Strings(paths)
	filename := "directories.zip"
	if len(paths) == 1 {
		filename = path.Base(paths[0]) + ".zip"
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	archive := zip.NewWriter(w)
	used := make(map[string]bool)
	for _, dir := range paths {
		prefix := ""
		if len(dirs) > 1 {
			base := path.Base(dir)
			name := base
			for n := 2; used[strings.ToLower(name)]; n++ {
				name = fmt.Sprintf("%s (%d)", base, n)
			}
			used[strings.ToLower(name)] = true
			prefix = name + "/"
			if _, err := archive.Create(prefix); err != nil {
				panic(http.ErrAbortHandler)
			}
		}
		if err := zipFolder(sh.ctx, root, archive, dir, prefix); err != nil {
			panic(http.ErrAbortHandler)
		}
	}
	if err := archive.Close(); err != nil {
		panic(http.ErrAbortHandler)
	}
}

func zipFolder(ctx context.Context, root *os.Root, archive *zip.Writer, dir, prefix string) error {
	list, err := entries(root, dir)
	if err != nil {
		return err
	}
	for _, item := range list {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := prefix + item.Name
		if item.Folder {
			if _, err := archive.Create(name + "/"); err != nil {
				return err
			}
			if err := zipFolder(ctx, root, archive, item.ID, name+"/"); err != nil {
				return err
			}
			continue
		}
		f, err := root.Open(item.ID)
		if err != nil {
			return err
		}
		dst, err := archive.Create(name)
		if err == nil {
			_, err = io.Copy(dst, transferReader{ctx, f})
		}
		f.Close()
		if err != nil {
			return fmt.Errorf("archive entry: %w", err)
		}
	}
	return nil
}
