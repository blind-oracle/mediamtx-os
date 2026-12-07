package mtxconf

import (
	"crypto/sha256"
	"encoding/base64"
)

// mustHash mirrors auth.MediaMTXHash for tests (avoids an import cycle risk).
func mustHash(pw string) string {
	sum := sha256.Sum256([]byte(pw))
	return "sha256:" + base64.StdEncoding.EncodeToString(sum[:])
}
