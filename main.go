package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"sync"
	"syscall"
	"time"
)

const (
	ownerAddress = "127.0.0.1:8080"
	guestAddress = "127.0.0.1:8081"
)

var app = newSystem()

func ownerRouter() *http.ServeMux { return app.router(true) }
func guestRouter() *http.ServeMux { return app.router(false) }

// The wildcard is only a bind address. Browsers must use one exact PC address.
func guestAddresses(lanIP string) (listen, host string, err error) {
	return startupGuest(lanIP, nil, net.InterfaceAddrs)
}

func startupGuest(lanIP string, candidates []string, assigned func() ([]net.Addr, error)) (listen, host string, err error) {
	automatic := lanIP == ""
	if automatic && len(candidates) == 1 {
		lanIP = candidates[0]
	}
	if lanIP == "" {
		return guestAddress, guestAddress, nil
	}
	ip, err := netip.ParseAddr(lanIP)
	if err != nil || !ip.Is4() || !ip.IsGlobalUnicast() {
		return "", "", fmt.Errorf("-lan-ip must be a non-loopback unicast IPv4 address")
	}
	addrs, err := assigned()
	if err != nil {
		if automatic {
			return guestAddress, guestAddress, nil
		}
		return "", "", err
	}
	for _, addr := range addrs {
		if network, ok := addr.(*net.IPNet); ok && network.IP.Equal(ip.AsSlice()) {
			return "0.0.0.0:8081", net.JoinHostPort(ip.String(), "8081"), nil
		}
	}
	if automatic {
		return guestAddress, guestAddress, nil
	}
	return "", "", fmt.Errorf("-lan-ip must be assigned to this PC")
}

// Only the local launcher receives the one-use owner credential. The browser
// submits it to /login and removes the fragment before loading the dashboard.
func openDashboard(bootstrap string) {
	address := "http://" + ownerAddress + "/#" + bootstrap
	command := exec.Command("xdg-open", address)
	switch runtime.GOOS {
	case "windows":
		command = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", address)
	case "darwin":
		command = exec.Command("open", address)
	}
	if err := command.Start(); err != nil {
		log.Print("Could not launch the owner dashboard in the default browser.")
		return
	}
	go command.Wait()
}

func main() {
	lanIP := flag.String("lan-ip", "", "PC IPv4 address for guest LAN access (default: auto-detect, empty value: local only)")
	flag.Parse()
	explicit := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "lan-ip" {
			explicit = true
		}
	})
	var candidates []string
	if !explicit {
		candidates = discoverLAN()
	}
	guestListen, guestHost, err := startupGuest(*lanIP, candidates, net.InterfaceAddrs)
	if err != nil {
		log.Fatal(err)
	}
	app.guestHost = guestHost
	owner := &http.Server{
		Addr:              ownerAddress,
		Handler:           ownerRouter(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	guest := &http.Server{
		Addr:              guestListen,
		Handler:           guestRouter(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	// Bind both ports before serving either page.
	ownerListener, err := net.Listen("tcp", owner.Addr)
	if err != nil {
		log.Fatal(err)
	}
	guestListener, err := net.Listen("tcp4", guest.Addr)
	if err != nil {
		log.Fatal(err)
	}

	log.Printf("Owner dashboard http://%s/", owner.Addr)
	if guestHost != guestAddress {
		log.Print("Mode: LAN")
	} else if explicit {
		log.Print("Mode: local only (explicit)")
	} else {
		reason := "no usable LAN IPv4 address"
		if len(candidates) > 1 {
			reason = "multiple LAN IPv4 addresses"
		}
		log.Printf("Mode: local only (%s). To choose an address, run go run . -lan-ip <device-ip>", reason)
	}
	bootstrap := app.loginCode
	log.Printf("Guest listener %s", guestListener.Addr())
	log.Printf("Guest page http://%s/", guestHost)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	errs := make(chan error, 2)
	go func() { errs <- guest.Serve(guestListener) }()
	go openDashboard(bootstrap)
	go func() { errs <- owner.Serve(ownerListener) }()
	select {
	case <-signals:
	case <-app.idle:
		log.Print("Owner heartbeat timed out. Shutting down.")
	case err := <-errs:
		log.Print(err)
	}
	app.shutdown(owner, guest)
}

func (s *system) shutdown(servers ...*http.Server) {
	// Invalidate sessions and interrupt transfers before waiting for handlers.
	s.mu.Lock()
	s.loginCode, s.owner = "", ""
	if s.ownerTimer != nil {
		s.ownerTimer.Stop()
		s.ownerTimer = nil
	}
	s.end()
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var draining sync.WaitGroup
	for _, server := range servers {
		draining.Go(func() {
			if err := server.Shutdown(ctx); err != nil {
				server.Close()
			}
		})
	}
	draining.Wait()
	s.tunnel.shutdown()
}
