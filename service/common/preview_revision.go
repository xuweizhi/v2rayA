package common

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"hash"
)

// A preview is valid only in the instance that produced it. Use a keyed
// revision so even low-entropy credentials cannot be guessed from a preview.
var previewKey = func() (key [32]byte) { _, _ = rand.Read(key[:]); return }()

func NewPreviewRevision(purpose string) hash.Hash {
	mac := hmac.New(sha256.New, previewKey[:])
	mac.Write([]byte(purpose + "\x00"))
	return mac
}
