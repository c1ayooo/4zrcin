// Package nodesync keeps deployed nodes and moves case files between the
// control plane and a node that does not share its disk.
//
// A deployed node is issued a token when it is deployed; the registry keeps
// the token's hash and what the node reports about itself. The node face
// (/node/api/...) authenticates with that token and hands the node its
// commands, the cases it must materialise, and takes back what it wrote.
package nodesync

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Node is one deployed node's record. The token is not in it: only its hash,
// so a copy of the record file is not a credential.
type Node struct {
	// ID is the scan node id the node was told to join with; the Hub lists
	// it as scan_<ID>.
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Hash     string    `json:"token_hash"`
	Host     string    `json:"host,omitempty"`
	Project  string    `json:"project,omitempty"`
	Created  time.Time `json:"created_at"`
	LastSeen time.Time `json:"last_seen,omitempty"`

	// Reported by the node's heartbeat.
	Version       string `json:"version,omitempty"`
	Bin           string `json:"bin,omitempty"` // zrcin's path on the node
	OS            string `json:"os,omitempty"`
	Arch          string `json:"arch,omitempty"`
	Workspace     string `json:"workspace,omitempty"`
	ScanRunning   bool   `json:"scan_running"`
	RulesRevision string `json:"rules_revision,omitempty"`
}

// Registry is the deployed nodes of one instance, persisted as one file.
type Registry struct {
	path string
	mu   sync.Mutex
	byID map[string]*Node
}

// OpenRegistry loads the record at path. A missing file is an empty
// registry; an unreadable or unparsable one is an error, never an empty
// registry that would silently re-issue every node.
func OpenRegistry(path string) (*Registry, error) {
	r := &Registry{path: strings.TrimSpace(path), byID: map[string]*Node{}}
	if r.path == "" {
		return r, nil
	}
	data, err := os.ReadFile(r.path)
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取已部署节点记录 %s：%w", r.path, err)
	}
	var file struct {
		Nodes []*Node `json:"nodes"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("已部署节点记录 %s 无法解析：%w", r.path, err)
	}
	for _, n := range file.Nodes {
		if n.ID != "" {
			r.byID[n.ID] = n
		}
	}
	return r, nil
}

// Issue adds a node and returns it with the token that was minted for it.
// The token exists only in the return value; the registry keeps its hash.
func (r *Registry) Issue(name, host string) (*Node, string, error) {
	var id, token [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, "", err
	}
	if _, err := rand.Read(token[:]); err != nil {
		return nil, "", err
	}
	secret := hex.EncodeToString(token[:])
	r.mu.Lock()
	defer r.mu.Unlock()
	node := &Node{
		ID: hex.EncodeToString(id[:]), Name: strings.TrimSpace(name), Host: strings.TrimSpace(host),
		Hash: hashToken(secret), Created: time.Now().UTC(),
	}
	if node.Name == "" {
		node.Name = "node-" + node.ID[:6]
	}
	if _, dup := r.byID[node.ID]; dup {
		return nil, "", errors.New("节点 id 冲突，重试一次")
	}
	next := r.clone()
	next[node.ID] = node
	if err := r.save(next); err != nil {
		return nil, "", err
	}
	r.byID = next
	return node, secret, nil
}

// Lookup finds the node a token belongs to. The comparison is on the hash,
// so the registry never holds what it compares against.
func (r *Registry) Lookup(token string) (*Node, bool) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, false
	}
	want := hashToken(token)
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, n := range r.byID {
		if n.Hash == want {
			cp := *n
			return &cp, true
		}
	}
	return nil, false
}

// Reissue replaces the node's token with a new one and returns it. The old
// token stops opening the node face at once; the record keeps only the new
// hash. Redeploying a node uses it because the registry never stored the
// plaintext token.
func (r *Registry) Reissue(id string) (string, error) {
	id = strings.TrimSpace(id)
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", err
	}
	secret := hex.EncodeToString(token[:])
	r.mu.Lock()
	defer r.mu.Unlock()
	existing, ok := r.byID[id]
	if !ok {
		return "", fmt.Errorf("节点 %s 没有部署记录", id)
	}
	next := r.clone()
	cp := *existing
	cp.Hash = hashToken(secret)
	next[id] = &cp
	if err := r.save(next); err != nil {
		return "", err
	}
	r.byID = next
	return secret, nil
}

// Get returns a copy of the node's record.
func (r *Registry) Get(id string) (*Node, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	n, ok := r.byID[strings.TrimSpace(id)]
	if !ok {
		return nil, false
	}
	cp := *n
	return &cp, true
}

// List returns every node's record, oldest first.
func (r *Registry) List() []*Node {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*Node, 0, len(r.byID))
	for _, n := range r.byID {
		cp := *n
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.Before(out[j].Created) })
	return out
}

// Update applies mut to the node's record and persists it. A nil result from
// mut removes the node.
func (r *Registry) Update(id string, mut func(*Node) *Node) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	n, ok := r.byID[strings.TrimSpace(id)]
	if !ok {
		return fmt.Errorf("节点 %s 没有部署记录", id)
	}
	cp := *n
	nextNode := mut(&cp)
	next := r.clone()
	if nextNode == nil {
		delete(next, n.ID)
	} else {
		next[n.ID] = nextNode
	}
	if err := r.save(next); err != nil {
		return err
	}
	r.byID = next
	return nil
}

func (r *Registry) clone() map[string]*Node {
	next := make(map[string]*Node, len(r.byID)+1)
	for id, n := range r.byID {
		next[id] = n
	}
	return next
}

// save writes the whole record and renames it into place. Only the owner
// may read it: it says which nodes exist.
func (r *Registry) save(nodes map[string]*Node) error {
	if r.path == "" {
		return nil
	}
	list := make([]*Node, 0, len(nodes))
	for _, n := range nodes {
		list = append(list, n)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	data, err := json.MarshalIndent(struct {
		Nodes []*Node `json:"nodes"`
	}{list}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(r.path), 0o700); err != nil {
		return fmt.Errorf("保存已部署节点记录 %s：%w", r.path, err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(r.path), ".pier-nodes-*")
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
	return os.Rename(name, r.path)
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
