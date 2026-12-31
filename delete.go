package main

import (
	"crypto/rand"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

type confirmation struct {
	session string
	name    string
	id      string
	file    *os.File
	info    os.FileInfo
	tree    []selection
	expires time.Time
	timer   *time.Timer
}

func (sh *share) discard(token string) {
	if c, ok := sh.confirmations[token]; ok {
		delete(sh.confirmations, token)
		c.timer.Stop()
		c.file.Close()
	}
}

func (e endpoint) deleteScope(r *http.Request) *share {
	sh, grants := e.access(r, r.PostForm.Get("share"))
	if !grants.Delete {
		return nil
	}
	return sh
}

func unchanged(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func (sh *share) deleteTarget(id string) (string, os.FileInfo, error) {
	if id == "" {
		return "", nil, os.ErrInvalid
	}
	if sh.files == nil || (sh.files[id] != nil && sh.files[id].info.IsDir()) {
		if name, err := sh.folder(id); err == nil && name != "" {
			info, err := inspect(sh.root, name)
			return name, info, err
		}
	}
	return sh.resolve(id)
}

func containsPath(parent, child string) bool {
	relative, err := filepath.Rel(parent, child)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

// Never use the filtered explorer list for deletion. Every entry, including
// hidden uploads, must pass inspection before anything is removed.
func (s *system) deletionTree(sh *share, name string, info os.FileInfo) ([]selection, error) {
	target := filepath.Join(sh.root.Name(), name)
	if info.IsDir() {
		for _, other := range s.shares {
			root, err := other.root.Lstat(".")
			if err != nil || os.SameFile(info, root) || containsPath(target, other.root.Name()) {
				return nil, os.ErrPermission
			}
		}
	}
	for _, paths := range s.transfers {
		for _, active := range paths {
			if containsPath(target, active) || containsPath(active, target) {
				return nil, os.ErrPermission
			}
		}
	}
	tree := []selection{{name, info}}
	for i := 0; i < len(tree); i++ {
		item := tree[i]
		if !item.info.IsDir() {
			continue
		}
		dir, err := sh.root.Open(item.path)
		if err != nil {
			return nil, err
		}
		names, err := dir.Readdirnames(-1)
		dir.Close()
		if err != nil {
			return nil, err
		}
		sort.Strings(names)
		for _, child := range names {
			if !validName(child) {
				return nil, os.ErrInvalid
			}
			relative := path.Join(item.path, child)
			entry, err := inspect(sh.root, relative)
			if err != nil {
				return nil, err
			}
			tree = append(tree, selection{relative, entry})
		}
	}
	return tree, nil
}

func (s *system) invalidate(removed string) {
	for _, sh := range s.shares {
		for id, item := range sh.files {
			if containsPath(removed, filepath.Join(sh.root.Name(), item.path)) {
				delete(sh.files, id)
			}
		}
	}
}

func (e endpoint) prepare(w http.ResponseWriter, r *http.Request) {
	sh := e.deleteScope(r)
	if sh == nil {
		http.Error(w, "Delete access denied.", 403)
		return
	}

	id := r.PostForm.Get("id")
	name, info, err := sh.deleteTarget(id)
	if err != nil {
		http.Error(w, "Select an available file or subdirectory.", 400)
		return
	}
	file, err := sh.root.Open(name)
	if err != nil {
		http.Error(w, "Cannot open the selected item.", 409)
		return
	}
	actual, err := file.Stat()
	if err != nil || !unchanged(info, actual) {
		file.Close()
		http.Error(w, "Selected item changed.", 409)
		return
	}
	tree, err := e.deletionTree(sh, name, actual)
	if err != nil {
		file.Close()
		http.Error(w, "Cannot delete a protected or busy directory, or a tree containing links, partial uploads or inaccessible entries.", 400)
		return
	}
	session := e.session(r)
	for token, c := range sh.confirmations {
		if c.session == session {
			sh.discard(token)
		}
	}
	token := rand.Text()
	c := confirmation{session: session, name: name, id: id, file: file, info: actual, tree: tree, expires: time.Now().Add(confirmationLifetime)}
	c.timer = time.AfterFunc(confirmationLifetime, func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		sh.discard(token)
	})
	sh.confirmations[token] = c
	writeJSON(w, map[string]any{"token": token, "name": actual.Name(), "id": id, "directory": actual.IsDir()})
}

func (e endpoint) confirm(w http.ResponseWriter, r *http.Request) {
	sh := e.deleteScope(r)
	if sh == nil {
		http.Error(w, "Delete access denied.", 403)
		return
	}

	token := r.PostForm.Get("token")
	c, ok := sh.confirmations[token]
	if !ok || c.session != e.session(r) {
		http.Error(w, "Confirmation expired, used or invalid.", 409)
		return
	}
	defer sh.discard(token)
	if c.id != r.PostForm.Get("id") || !time.Now().Before(c.expires) {
		http.Error(w, "Confirmation expired or file name changed.", 409)
		return
	}
	name, info, err := sh.deleteTarget(c.id)
	if err != nil || name != c.name || !unchanged(c.info, info) {
		http.Error(w, "Selected item changed or disappeared. Confirm again.", 409)
		return
	}
	tree, err := e.deletionTree(sh, name, info)
	if err != nil || !slices.EqualFunc(c.tree, tree, func(a, b selection) bool {
		return a.path == b.path && unchanged(a.info, b.info)
	}) {
		http.Error(w, "Contents changed or are busy or unsafe. Nothing was deleted.", 409)
		return
	}
	if !time.Now().Before(c.expires) || (!sh.expires.IsZero() && !time.Now().Before(sh.expires)) {
		http.Error(w, "Confirmation or share expired.", 409)
		return
	}
	// Keep the original handle open through the identity check, then release
	// it before removal so Windows can delete the file immediately.
	sh.discard(token)
	// Children precede parents. Recheck each entry before removing it, since
	// external filesystem changes can occur even while the app lock is held.
	for i := len(tree) - 1; i >= 0; i-- {
		item := tree[i]
		current, err := inspect(sh.root, item.path)
		if err != nil || !os.SameFile(item.info, current) || (!current.IsDir() && !unchanged(item.info, current)) || sh.root.Remove(item.path) != nil {
			message := "Unable to delete the selected item."
			if i < len(tree)-1 {
				message = "Deletion stopped partway. Some entries were removed and others remain."
			}
			http.Error(w, message, 409)
			return
		}
		e.invalidate(filepath.Join(sh.root.Name(), item.path))
	}
}
