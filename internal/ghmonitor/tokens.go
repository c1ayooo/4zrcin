package ghmonitor

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/c1ayooo/4zops/github"
)

// TokenView is the only token shape that leaves the service. It carries a
// mask and the pool's health, never the original value.
type TokenView struct {
	Label    string    `json:"label"`
	Masked   string    `json:"masked"`
	State    string    `json:"state"`
	LastUsed time.Time `json:"last_used"`
}

type tokenFile struct {
	Tokens []github.Token `json:"tokens"`
}

func tokensPath(dataDir string) string {
	return filepath.Join(dataDir, GitHubDir, "tokens.json")
}

// LoadTokens reads the credential file. A missing file is an empty token set;
// a corrupt one is an error, never a silently emptied pool. The values stay
// inside the service and are only ever returned masked.
func LoadTokens(dataDir string) ([]github.Token, error) {
	data, err := os.ReadFile(tokensPath(dataDir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取 GitHub 令牌文件失败：%w", err)
	}
	var file tokenFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("GitHub 令牌文件不是合法 JSON：%w", err)
	}
	seen := map[string]struct{}{}
	out := make([]github.Token, 0, len(file.Tokens))
	for _, tok := range file.Tokens {
		label := strings.TrimSpace(tok.Label)
		value := strings.TrimSpace(tok.Value)
		if label == "" || strings.ContainsAny(label, "\n\r\x00") {
			return nil, errors.New("GitHub 令牌文件含空标签或带换行的标签")
		}
		if value == "" {
			return nil, errors.New("GitHub 令牌文件含空令牌")
		}
		if _, ok := seen[label]; ok {
			return nil, errors.New("GitHub 令牌文件含重复标签")
		}
		seen[label] = struct{}{}
		out = append(out, github.Token{Label: label, Value: value})
	}
	return out, nil
}

// SaveTokens writes the token file through a 0600 temp file and rename.
func SaveTokens(dataDir string, tokens []github.Token) error {
	data, err := json.MarshalIndent(tokenFile{Tokens: tokens}, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化 GitHub 令牌失败：%w", err)
	}
	return writeFileAtomic(tokensPath(dataDir), append(data, '\n'), 0o600)
}

// AddTokens appends validated tokens and rebuilds the live pool. A duplicate
// label is rejected instead of replacing an existing token silently.
func (s *Service) AddTokens(add []github.Token) ([]TokenView, error) {
	if len(add) == 0 {
		return s.TokenViews(), nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := make([]github.Token, len(s.tokens))
	copy(next, s.tokens)
	for _, tok := range add {
		label := strings.TrimSpace(tok.Label)
		value := strings.TrimSpace(tok.Value)
		if label == "" || strings.ContainsAny(label, "\n\r\x00") {
			return nil, errors.New("令牌标签不能为空或含换行")
		}
		if value == "" {
			return nil, errors.New("令牌不能为空")
		}
		for _, old := range next {
			if old.Label == label {
				return nil, fmt.Errorf("令牌标签 %s 已存在", label)
			}
		}
		next = append(next, github.Token{Label: label, Value: value})
	}
	if err := SaveTokens(s.dataDir, next); err != nil {
		return nil, err
	}
	s.tokens = next
	s.pool = github.NewPool(next)
	return s.tokenViewsLocked(), nil
}

// RemoveTokens deletes every listed label. Unknown labels are ignored: the
// operator may be cleaning up a token that was already removed elsewhere.
func (s *Service) RemoveTokens(labels []string) ([]TokenView, error) {
	if len(labels) == 0 {
		return s.TokenViews(), nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	drop := map[string]struct{}{}
	for _, label := range labels {
		if label = strings.TrimSpace(label); label != "" {
			drop[label] = struct{}{}
		}
	}
	next := make([]github.Token, 0, len(s.tokens))
	for _, tok := range s.tokens {
		if _, ok := drop[tok.Label]; !ok {
			next = append(next, tok)
		}
	}
	if err := SaveTokens(s.dataDir, next); err != nil {
		return nil, err
	}
	s.tokens = next
	s.pool = github.NewPool(next)
	return s.tokenViewsLocked(), nil
}

// TokenViews reports the in-memory pool's health. Tokens loaded at boot and
// tokens saved during this process all follow the same mask path.
func (s *Service) TokenViews() []TokenView {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.tokenViewsLocked()
}

func (s *Service) tokenViewsLocked() []TokenView {
	status := s.pool.Status()
	out := make([]TokenView, 0, len(status))
	for _, st := range status {
		// The console renders active/cooling/invalid; 4zops names the same
		// states ready/cooldown/invalid at the pool boundary.
		state := st.State
		switch state {
		case github.TokenReady:
			state = "active"
		case github.TokenCooldown:
			state = "cooling"
		}
		out = append(out, TokenView{
			Label: st.Label, Masked: st.Masked, State: state, LastUsed: st.LastUsed,
		})
	}
	return out
}
