package service

import (
	"crypto/rand"
	"encoding/hex"
)

// newID returns a 128-bit random hexadecimal identifier.
func newID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(value[:]), nil
}
