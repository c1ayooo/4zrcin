package opsledger

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/c1ayooo/4zops/ops"
	"github.com/c1ayooo/4zwebshell/webshell"
)

// WebShellSealer implements ops.Sealer with the sealing implementation the
// managed WebShell already uses: an AES-GCM key derived from the instance
// signing secret (webshell.NewSealer). The ops interface binds the sealed block
// to a connection id; this adapter carries that id inside the encrypted payload
// and checks it on open, so moving a sealed block onto another connection fails
// instead of opening the wrong credential.
type WebShellSealer struct{ inner webshell.Sealer }

// NewWebShellSealer derives the key from the instance secret. An empty secret
// yields a sealer whose Ready is false; Seal and Open refuse rather than
// sealing under a key anyone can derive.
func NewWebShellSealer(instanceSecret []byte) WebShellSealer {
	return WebShellSealer{inner: webshell.NewSealer(instanceSecret)}
}

// Ready reports whether the sealer holds a key.
func (s WebShellSealer) Ready() bool { return s.inner.Ready() }

// sealedCredential is the explicit encoding of the credential fields. The
// module's Credential refuses direct JSON serialization on purpose, so the one
// place that must encode it for sealing spells the fields out.
type sealedCredential struct {
	ConnectionID string `json:"connection_id"`
	Password     string `json:"password,omitempty"`
	PrivateKey   string `json:"private_key,omitempty"`
	Passphrase   string `json:"passphrase,omitempty"`
}

// Seal encrypts one credential for one connection.
func (s WebShellSealer) Seal(connectionID string, credential ops.Credential) ([]byte, error) {
	if !s.inner.Ready() {
		return nil, errors.New("凭据封存器未就绪")
	}
	if strings.TrimSpace(connectionID) == "" {
		return nil, errors.New("封存凭据需要连接 id")
	}
	payload, err := json.Marshal(sealedCredential{
		ConnectionID: connectionID,
		Password:     credential.Password,
		PrivateKey:   credential.PrivateKey,
		Passphrase:   credential.Passphrase,
	})
	if err != nil {
		return nil, err
	}
	sealed, err := s.inner.Seal(payload)
	if err != nil {
		return nil, err
	}
	return []byte(sealed), nil
}

// Open decrypts one credential and refuses a block sealed for another
// connection.
func (s WebShellSealer) Open(connectionID string, sealed []byte) (ops.Credential, error) {
	if !s.inner.Ready() {
		return ops.Credential{}, errors.New("凭据封存器未就绪")
	}
	raw, err := s.inner.Open(string(sealed))
	if err != nil {
		return ops.Credential{}, fmt.Errorf("解封连接凭据失败：%w", err)
	}
	var payload sealedCredential
	if err := json.Unmarshal(raw, &payload); err != nil {
		return ops.Credential{}, fmt.Errorf("封存凭据格式无效：%w", err)
	}
	if payload.ConnectionID != connectionID {
		return ops.Credential{}, errors.New("封存凭据与连接不匹配")
	}
	return ops.Credential{
		Password:   payload.Password,
		PrivateKey: payload.PrivateKey,
		Passphrase: payload.Passphrase,
	}, nil
}
