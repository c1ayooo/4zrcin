// Package pierdeploy turns a bare Linux host into a deployed node: the
// control plane's relay (optional), a node record and token, the node
// package (zrcin, cyber-scan, join file) put on the host with 4zpier's
// deploy, a wait for the node's first heartbeat, and an optional project
// binding. Each step's outcome is returned; nothing is rolled back silently
// and running the same deploy again converges.
package pierdeploy

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// RelayRecord is the relay this control plane publishes the Hub and the
// console through. Auth is a credential in a 0600 file; the host password of
// a deployment is never stored anywhere.
type RelayRecord struct {
	// Addr is the relay's socks5 address host:port.
	Addr string `json:"addr"`
	// Auth is user:pass for the relay, empty when the relay has none.
	Auth string `json:"auth,omitempty"`
	// HubPort and ConsolePort are the ports published on the relay.
	HubPort     int    `json:"hub_port"`
	ConsolePort int    `json:"console_port"`
	// PublishAddr is the relay-side bind address of the published ports
	// (empty is every address).
	PublishAddr string `json:"publish_addr,omitempty"`
	// JoinHost is the host nodes dial for the published ports (defaults to
	// the relay's host).
	JoinHost string `json:"join_host,omitempty"`
}

// NodeRecord remembers where one deployed node lives on its host.
type NodeRecord struct {
	ID         string    `json:"id"`
	Name       string    `json:"name,omitempty"`
	Host       string    `json:"host,omitempty"` // SSH address only, no credential
	Service    string    `json:"service"`
	Dir        string    `json:"dir"`
	Project    string    `json:"project,omitempty"`
	DeployedAt time.Time `json:"deployed_at,omitempty"`
}

// State is the persisted deployment record.
type State struct {
	Relay *RelayRecord         `json:"relay,omitempty"`
	Nodes map[string]NodeRecord `json:"nodes,omitempty"`
}

// Store persists State as one 0600 JSON file. A missing file is an empty
// state; an unreadable or unparsable one is an error, never silently empty.
type Store struct {
	path string
	mu   sync.Mutex
	st   State
}

// OpenStore loads the record at path.
func OpenStore(path string) (*Store, error) {
	s := &Store{path: path, st: State{Nodes: map[string]NodeRecord{}}}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取部署记录 %s：%w", path, err)
	}
	if err := json.Unmarshal(data, &s.st); err != nil {
		return nil, fmt.Errorf("部署记录 %s 无法解析：%w", path, err)
	}
	if s.st.Nodes == nil {
		s.st.Nodes = map[string]NodeRecord{}
	}
	return s, nil
}

// Snapshot returns a copy of the state.
func (s *Store) Snapshot() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := State{Relay: s.st.Relay, Nodes: make(map[string]NodeRecord, len(s.st.Nodes))}
	if s.st.Relay != nil {
		cp := *s.st.Relay
		out.Relay = &cp
	}
	for k, v := range s.st.Nodes {
		out.Nodes[k] = v
	}
	return out
}

// PutRelay records the relay and persists.
func (s *Store) PutRelay(relay RelayRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := relay
	s.st.Relay = &cp
	return s.persistLocked()
}

// PutNode records one deployed node and persists.
func (s *Store) PutNode(node NodeRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.st.Nodes[node.ID] = node
	return s.persistLocked()
}

func (s *Store) persistLocked() error {
	if s.path == "" {
		return nil
	}
	data, err := json.MarshalIndent(s.st, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".pier-deploy-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, 0o600); err != nil {
		return err
	}
	return os.Rename(name, s.path)
}
