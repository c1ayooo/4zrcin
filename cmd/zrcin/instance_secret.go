package main

// 4z fork-owned. The instance signing secret the console sessions and the Hub
// credential derive from (main.go resolves it before the host starts).

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
)

// ensureInstanceSecret resolves the instance's signing secret, generating and
// persisting one on first start. The file is the source a restart reads, so
// sessions survive a restart without a new registration. A legacy
// console.token is adopted as the secret when present: its only role was
// entropy, and reusing it keeps the derived Hub credential stable across the
// upgrade.
func ensureInstanceSecret(dataDir string) (secret, path string, generated bool, err error) {
	for _, p := range []string{
		filepath.Join(dataDir, "jwt.key"),
		filepath.Join(dataDir, "console.token"), // legacy: entropy carries over
	} {
		if b, err := os.ReadFile(p); err == nil {
			if v := strings.TrimSpace(string(b)); len(v) >= 32 {
				return v, p, false, nil
			}
		}
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", "", false, err
	}
	secret = hex.EncodeToString(buf)
	path = filepath.Join(dataDir, "jwt.key")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return "", "", false, err
	}
	if err := os.WriteFile(path, []byte(secret+"\n"), 0o600); err != nil {
		return "", "", false, err
	}
	return secret, path, true, nil
}
