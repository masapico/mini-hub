package main

import (
	"crypto/rand"
	"encoding/base64"
	"flag"
	"fmt"
	"io"

	"golang.org/x/crypto/bcrypt"
)

// oidcClientSecret prints a new random client secret and the bcrypt hash to
// put in auth.provider.clients[].secretHash. Nothing is written to disk: the
// plain secret goes to the client application's settings only.
func oidcClientSecret(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("oidc-client-secret", flag.ContinueOnError)
	fs.SetOutput(out)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument: %s", fs.Arg(0))
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return err
	}
	secret := base64.RawURLEncoding.EncodeToString(raw[:])
	hash, err := bcrypt.GenerateFromPassword([]byte(secret), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "client secret (set this in the client application; it is not shown again):\n  %s\nsecretHash (set this in minihub.json auth.provider.clients[].secretHash):\n  %s\n", secret, hash)
	return err
}
