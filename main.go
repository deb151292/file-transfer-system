package main

import (
	"log"
	"net"
	"net/http"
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
	owner := &http.Server{
		Addr:              ownerAddress,
		Handler:           ownerRouter(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	guest := &http.Server{
		Addr:              guestAddress,
		Handler:           guestRouter(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	// Bind both ports before serving either page.
	ownerListener, err := net.Listen("tcp", owner.Addr)
	if err != nil {
		log.Fatal(err)
	}
	guestListener, err := net.Listen("tcp", guest.Addr)
	if err != nil {
		log.Fatal(err)
	}

	log.Printf("Owner dashboard http://%s/", owner.Addr)
	bootstrap := app.loginCode
	log.Printf("Guest page http://%s/", guest.Addr)
	go func() {
		log.Fatal(guest.Serve(guestListener))
	}()
	go openDashboard(bootstrap)
	log.Fatal(owner.Serve(ownerListener))
}
