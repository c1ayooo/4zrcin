package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/c1ayooo/4zrcin/internal/account"
)

func main() {
	data := os.Args[1]
	raw, err := os.ReadFile(filepath.Join(data, "jwt.key"))
	if err != nil {
		panic(err)
	}
	secret := strings.TrimSpace(string(raw))
	epoch, err := account.OpenConsoleEpoch(account.ConsoleEpochPath(data))
	if err != nil {
		panic(err)
	}
	signer, err := account.NewSigner(account.ConsoleSigningKey([]byte(secret), epoch.Value()), account.DefaultTTL)
	if err != nil {
		panic(err)
	}
	tok, _, err := signer.Sign(&account.User{ID: 1, Username: "admin"})
	if err != nil {
		panic(err)
	}
	fmt.Print(tok)
}
