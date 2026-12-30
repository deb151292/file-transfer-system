package main

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"os"
	"time"
)

type confirmation struct {
	session string
	name    string
	id      string
	file    *os.File
	info    os.FileInfo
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

func (e endpoint) prepare(w http.ResponseWriter, r *http.Request) {
	sh := e.deleteScope(r)
	if sh == nil {
		http.Error(w, "Delete access denied.", 403)
		return
	}

	id := r.PostForm.Get("id")
	name, info, err := sh.resolve(id)
	if err != nil {
		http.Error(w, "Select an available regular file.", 400)
		return
	}
	file, err := sh.root.Open(name)
	if err != nil {
		http.Error(w, "Cannot open file.", 409)
		return
	}
	actual, err := file.Stat()
	if err != nil || !unchanged(info, actual) {
		file.Close()
		http.Error(w, "File changed.", 409)
		return
	}
	session := e.session(r)
	for token, c := range sh.confirmations {
		if c.session == session {
			sh.discard(token)
		}
	}
	token := rand.Text()
	c := confirmation{session: session, name: name, id: id, file: file, info: actual, expires: time.Now().Add(confirmationLifetime)}
	c.timer = time.AfterFunc(confirmationLifetime, func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		sh.discard(token)
	})
	sh.confirmations[token] = c
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"token": token, "name": actual.Name(), "id": id})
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
	_, info, err := sh.resolve(c.id)
	if err != nil || !unchanged(c.info, info) {
		http.Error(w, "File changed or disappeared. Confirm again.", 409)
		return
	}
	if !time.Now().Before(c.expires) || (!sh.expires.IsZero() && !time.Now().Before(sh.expires)) {
		http.Error(w, "Confirmation or share expired.", 409)
		return
	}
	// Keep the original handle open through the identity check, then release
	// it before removal so Windows can delete the file immediately.
	sh.discard(token)
	if err := sh.root.Remove(c.name); err != nil {
		http.Error(w, "Unable to delete file.", 409)
		return
	}
	delete(sh.files, c.id)
}
