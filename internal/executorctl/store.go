package executorctl

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/c1ayooo/4zops/ops"
)

// Store is the executor fleet ledger. One JSON file under the instance data
// directory, serialised writes with atomic rename so a crash never leaves a
// half-written ledger. Credentials are sealed before they reach it.
type Store struct {
	path   string
	sealer ops.Sealer
	mu     sync.Mutex
}

func NewStore(path string, sealer ops.Sealer) *Store {
	return &Store{path: path, sealer: sealer}
}

type file struct {
	Records []Record `json:"records"`
}

func (s *Store) load() (file, error) {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return file{Records: []Record{}}, nil
		}
		return file{}, err
	}
	var f file
	if err := json.Unmarshal(raw, &f); err != nil {
		return file{}, fmt.Errorf("执行器台账损坏：%w", err)
	}
	if f.Records == nil {
		f.Records = []Record{}
	}
	return f, nil
}

func (s *Store) save(f file) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".executors-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, s.path)
}

func seal(s ops.Sealer, id string, c Credential) ([]byte, error) {
	if s == nil {
		return nil, errors.New("凭据封存器未就绪")
	}
	return s.Seal(id, ops.Credential{Password: c.Password, PrivateKey: c.PrivateKey, Passphrase: c.Passphrase})
}

func open(s ops.Sealer, id string, sealed []byte) (Credential, error) {
	if s == nil {
		return Credential{}, errors.New("凭据封存器未就绪")
	}
	c, err := s.Open(id, sealed)
	if err != nil {
		return Credential{}, err
	}
	return Credential{Password: c.Password, PrivateKey: c.PrivateKey, Passphrase: c.Passphrase}, nil
}

func (s *Store) sealerReady() bool {
	type ready interface{ Ready() bool }
	if r, ok := s.sealer.(ready); ok {
		return r.Ready()
	}
	return s.sealer != nil
}

// Add validates and seals a new executor. Command-access executors carry no
// credential and need no sealer; SSH ones do.
func (s *Store) Add(spec Spec, cred Credential) (Spec, error) {
	if err := spec.Validate(); err != nil {
		return Spec{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	spec.CreatedAt = now
	spec.UpdatedAt = now
	if spec.Status == "" {
		spec.Status = StatusPending
	}
	if spec.NodeID == "" {
		spec.NodeID = NodeIDFor(spec.ID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return Spec{}, err
	}
	for _, r := range f.Records {
		if r.Spec.ID == spec.ID {
			return Spec{}, fmt.Errorf("执行器 %s 已存在", spec.ID)
		}
	}
	rec := Record{Spec: spec}
	if spec.Access == AccessSSH {
		if !s.sealerReady() {
			return Spec{}, errors.New("SSH 接入需要可用的凭据封存器")
		}
		rec.Sealed, err = seal(s.sealer, spec.ID, cred)
		if err != nil {
			return Spec{}, err
		}
	}
	f.Records = append(f.Records, rec)
	if err := s.save(f); err != nil {
		return Spec{}, err
	}
	return spec, nil
}

// List returns specs only — sealed credentials never leave the store.
func (s *Store) List() ([]Spec, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return nil, err
	}
	specs := make([]Spec, 0, len(f.Records))
	for _, r := range f.Records {
		specs = append(specs, WithNodeID(r.Spec))
	}
	sort.Slice(specs, func(i, j int) bool { return specs[i].CreatedAt < specs[j].CreatedAt })
	return specs, nil
}

// Get returns one spec and, for SSH executors, the opened credential. It is
// used only by the deploy path; the API list/detail never calls it.
func (s *Store) Get(id string) (Spec, Credential, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return Spec{}, Credential{}, err
	}
	for _, r := range f.Records {
		if r.Spec.ID == id {
			cred := Credential{}
			if r.Spec.Access == AccessSSH {
				cred, err = open(s.sealer, id, r.Sealed)
				if err != nil {
					return Spec{}, Credential{}, err
				}
			}
			return WithNodeID(r.Spec), cred, nil
		}
	}
	return Spec{}, Credential{}, fmt.Errorf("执行器 %s 不存在", id)
}

// UpdateNote writes back deployment status and the last note, without touching
// the credential.
func (s *Store) UpdateNote(id string, status Status, note string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return err
	}
	for i := range f.Records {
		if f.Records[i].Spec.ID == id {
			f.Records[i].Spec.Status = status
			f.Records[i].Spec.LastNote = note
			f.Records[i].Spec.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			return s.save(f)
		}
	}
	return fmt.Errorf("执行器 %s 不存在", id)
}

// Remove deletes one executor and its sealed credential together.
func (s *Store) Remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return err
	}
	kept := f.Records[:0]
	found := false
	for _, r := range f.Records {
		if r.Spec.ID == id {
			found = true
			continue
		}
		kept = append(kept, r)
	}
	if !found {
		return fmt.Errorf("执行器 %s 不存在", id)
	}
	f.Records = kept
	return s.save(f)
}
