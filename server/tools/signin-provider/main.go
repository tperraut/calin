// Command signin-provider runs the tests' OpenID Connect provider on a loopback port, for trying
// `calin serve` in public mode by hand and for the browser tests. Never for real use: it signs in
// whoever asks, as the user named on the command line.
//
//	go run ./tools/signin-provider [port] [client-id] [email]
//
// It prints the issuer URL, then serves until killed.
package main

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"calin/internal/testkit/signin"
)

func main() {
	log.Fatal(serve(os.Args[1:]))
}

func serve(args []string) error {
	given := []string{"0", "calin-dev", "alice@example.com"}
	copy(given, args)
	listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", given[0]))
	if err != nil {
		return err
	}
	provider, err := signin.New(signin.Config{
		Issuer:   "http://" + listener.Addr().String(),
		ClientID: given[1],
		Claims:   signin.Object{"sub": "user-1", "email": given[2], "email_verified": true},
		Now:      func() uint64 { return uint64(time.Now().Unix()) },
	})
	if err != nil {
		return err
	}
	fmt.Println("http://" + listener.Addr().String())
	return http.Serve(listener, provider)
}
