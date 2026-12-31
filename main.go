package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os/exec"
	"runtime"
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
	if lanIP == "" {
		return guestAddress, guestAddress, nil
	}
	ip, err := netip.ParseAddr(lanIP)
	if err != nil || !ip.Is4() || !ip.IsGlobalUnicast() {
		return "", "", fmt.Errorf("-lan-ip must be a non-loopback unicast IPv4 address")
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return "", "", err
	}
	for _, addr := range addrs {
		if network, ok := addr.(*net.IPNet); ok && network.IP.Equal(ip.AsSlice()) {
			return "0.0.0.0:8081", net.JoinHostPort(ip.String(), "8081"), nil
		}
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
	lanIP := flag.String("lan-ip", "", "PC IPv4 address for guest LAN access (default: local only)")
	flag.Parse()
	guestListen, guestHost, err := guestAddresses(*lanIP)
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
	bootstrap := app.loginCode
	log.Printf("Guest listener %s", guestListener.Addr())
	log.Printf("Guest page http://%s/", guestHost)
	go func() {
		log.Fatal(guest.Serve(guestListener))
	}()
	go openDashboard(bootstrap)
	log.Fatal(owner.Serve(ownerListener))
}
