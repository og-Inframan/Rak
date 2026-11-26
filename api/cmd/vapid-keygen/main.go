// Command vapid-keygen makes the key pair RAK signs its pushes with (VAPID,
// RFC 8292): the private key for RAK_VAPID_PRIVATE_KEY, which is kept as an
// Inframan infrastructure secret, and the public key browsers subscribe
// with, which RAK's web API hands out itself (GET /api/push/key) and needs
// no setting.
//
//	cd api && GOWORK=off go run ./cmd/vapid-keygen
//
// The private key is printed on a line of its own, so it can be piped where
// it is kept and never written to a file:
//
//	GOWORK=off go run ./cmd/vapid-keygen -private | <store it>
//
// A new key pair ends every subscription made with the old one: browsers
// subscribe again as their customers next open RAK.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/og-inframan/rak/api/internal/push"
)

func main() {
	privateOnly := flag.Bool("private", false, "print the private key alone")
	flag.Parse()
	keys, err := push.GenerateKeys()
	if err != nil {
		fmt.Fprintln(os.Stderr, "vapid-keygen:", err)
		os.Exit(1)
	}
	if *privateOnly {
		fmt.Println(keys.PrivateKey())
		return
	}
	fmt.Println("RAK_VAPID_PRIVATE_KEY (keep it secret: an Inframan infrastructure secret):")
	fmt.Println(keys.PrivateKey())
	fmt.Println()
	fmt.Println("Public key (browsers subscribe with it; RAK serves it at /api/push/key):")
	fmt.Println(keys.PublicKey())
}
