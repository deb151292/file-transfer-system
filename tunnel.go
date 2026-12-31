package main

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type tunnelStatus struct {
	State, URL, Error string
}

type tunnel struct {
	mu      sync.Mutex
	current tunnelStatus
	command func() *exec.Cmd
	ready   func(string) bool
	timeout time.Duration
	child   *exec.Cmd
	input   io.WriteCloser
	done    chan struct{}
}

func newTunnel() *tunnel {
	return &tunnel{
		current: tunnelStatus{State: "stopped"},
		timeout: 15 * time.Second,
		ready: func(host string) bool {
			client := http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			req, _ := http.NewRequest("GET", "http://"+guestAddress+"/explorer.js", nil)
			req.Host = host
			res, err := client.Do(req)
			if err != nil {
				return false
			}
			defer res.Body.Close()
			return res.StatusCode == 200 && res.Header.Get("Content-Type") == "text/javascript"
		},
		command: func() *exec.Cmd {
			helper := filepath.Join("tunnel", "helper.js")
			if _, err := os.Stat(helper); err != nil {
				if exe, err := os.Executable(); err == nil {
					helper = filepath.Join(filepath.Dir(exe), helper)
				}
			}
			return exec.Command("node", helper)
		},
	}
}

func (t *tunnel) status() tunnelStatus {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.current
}

func (t *tunnel) start(host string) bool {
	t.mu.Lock()
	if t.child != nil || t.current.State == "starting" {
		t.mu.Unlock()
		return false
	}
	t.current = tunnelStatus{State: "starting"}
	t.done = make(chan struct{})
	t.mu.Unlock()
	ready := t.ready(host)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.current.State == "stopping" {
		t.current = tunnelStatus{State: "stopped"}
		close(t.done)
		return true
	}
	if !ready {
		t.current = tunnelStatus{State: "failed", Error: "Guest service is not ready."}
		close(t.done)
		return true
	}
	cmd := t.command()
	t.current = tunnelStatus{State: "failed", Error: "Cannot start the tunnel. Check Node.js and the installed helper."}
	input, err := cmd.StdinPipe()
	if err != nil {
		close(t.done)
		return true
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		input.Close()
		close(t.done)
		return true
	}
	if cmd.Start() != nil {
		input.Close()
		output.Close()
		close(t.done)
		return true
	}
	t.child, t.input = cmd, input
	t.current = tunnelStatus{State: "starting"}
	timer := time.AfterFunc(t.timeout, func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.child == cmd && t.current.State == "starting" {
			t.stopLocked("Tunnel startup timed out.")
		}
	})
	go t.monitor(cmd, output, timer)
	return true
}

func tunnelURL(line []byte) string {
	var reply struct{ URL string }
	if json.Unmarshal(line, &reply) != nil {
		return ""
	}
	u, err := url.Parse(reply.URL)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || u.Port() != "" || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return ""
	}
	host := u.Hostname()
	if !strings.HasSuffix(host, ".loca.lt") && !strings.HasSuffix(host, ".localtunnel.me") {
		return ""
	}
	if reply.URL != "https://"+host && reply.URL != "https://"+host+"/" {
		return ""
	}
	return "https://" + host
}

func (t *tunnel) monitor(cmd *exec.Cmd, output io.ReadCloser, timer *time.Timer) {
	scanner := bufio.NewScanner(output)
	scanner.Buffer(make([]byte, 1024), 4096)
	if scanner.Scan() {
		address := tunnelURL(scanner.Bytes())
		t.mu.Lock()
		if t.current.State == "starting" {
			timer.Stop()
			if address == "" {
				t.stopLocked("Invalid tunnel response.")
			} else {
				t.current = tunnelStatus{State: "running", URL: address}
			}
		}
		t.mu.Unlock()
	}
	io.Copy(io.Discard, output)
	cmd.Wait()
	t.mu.Lock()
	defer t.mu.Unlock()
	timer.Stop()
	if t.current.State != "stopping" {
		t.current = tunnelStatus{State: "failed", Error: "Tunnel disconnected. Check the helper installation and connection."}
	} else if t.current.Error != "" {
		t.current.State = "failed"
	} else {
		t.current = tunnelStatus{State: "stopped"}
	}
	t.child = nil
	close(t.done)
}

func (t *tunnel) stopLocked(message string) {
	if t.child == nil && t.current.State == "starting" {
		t.current = tunnelStatus{State: "stopping"}
		return
	}
	if t.child == nil || t.current.State == "stopping" {
		return
	}
	t.current = tunnelStatus{State: "stopping", Error: message}
	t.input.Close()
	child := t.child
	time.AfterFunc(2*time.Second, func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.child == child {
			child.Process.Kill()
		}
	})
}

func (t *tunnel) shutdown() {
	t.mu.Lock()
	t.stopLocked("")
	done := t.done
	t.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (e endpoint) controlTunnel(w http.ResponseWriter, r *http.Request) {
	if !e.check(w, r) {
		return
	}
	e.mu.Lock()
	owner, host := e.isOwner(r), e.guestHost
	e.mu.Unlock()
	if !owner {
		http.Error(w, "Sign in first.", 403)
		return
	}
	if r.URL.Path == "/tunnel/start" {
		if !e.tunnel.start(host) {
			http.Error(w, "A tunnel is already active.", 409)
			return
		}
	} else {
		e.tunnel.mu.Lock()
		e.tunnel.stopLocked("")
		e.tunnel.mu.Unlock()
	}
	w.WriteHeader(http.StatusAccepted)
}
