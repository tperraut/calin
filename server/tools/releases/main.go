// Command releases stands in for GitHub's releases on a loopback port, for the browser tests of
// updating Calin (CALIN_UNSAFE_DEV_UPDATE_URL). Never for real use: it publishes what anybody asks.
//
//	go run ./tools/releases
//
// It prints its address, then serves until killed. `POST /publish?tag=v1.1.0&binary=<path>`
// publishes that file as this system's binary, with the body as its notes. Its download then waits
// for `POST /continue`.
package main

import (
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"sync"

	"calin/internal/testkit/releases"
)

func main() {
	log.Fatal(serve())
}

func serve() error {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	github := releases.New()
	github.URL = "http://" + listener.Addr().String()
	d := &desk{github: github, goOn: func() {}}
	mux := http.NewServeMux()
	mux.Handle("/", github)
	mux.HandleFunc("POST /publish", d.publish)
	mux.HandleFunc("POST /continue", d.release)
	fmt.Println(github.URL)
	return http.Serve(listener, mux)
}

type desk struct {
	github *releases.GitHub

	mu   sync.Mutex
	goOn func()
}

func (d *desk) publish(w http.ResponseWriter, r *http.Request) {
	notes, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	binary, err := os.ReadFile(r.FormValue("binary"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	held := make(chan struct{})
	d.mu.Lock()
	defer d.mu.Unlock()
	d.goOn = sync.OnceFunc(func() { close(held) })
	d.github.Publish(releases.Release{
		Tag: r.FormValue("tag"), Notes: string(notes), Binary: binary,
		Download: func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-held:
				http.Redirect(w, r, "/stored", http.StatusFound)
			case <-r.Context().Done():
			}
		},
	})
}

func (d *desk) release(http.ResponseWriter, *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.goOn()
}
