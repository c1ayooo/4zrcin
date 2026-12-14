// Package ghmonitor is the instance-level GitHub intelligence service. It
// owns the saved queries, tokens, monitoring state and the lead journal. It is
// deliberately not a harness package: third-party GitHub content is stored as
// leads outside any engagement and never enters a project ledger.
package ghmonitor

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/c1ayooo/4zops/github"
)

const (
	// ConfigFileName sits at the instance root, next to the other instance knobs.
	ConfigFileName = "github-monitor.json"
	// GitHubDir is the instance-level data directory.
	GitHubDir = "github"

	defaultIntervalMinutes = 60
	minIntervalMinutes     = 5
	maxIntervalMinutes     = 1440
	maxQueries             = 20
	maxSyntaxBytes         = 256
	maxQueryLimit          = 100
)

// Config is the persisted instance configuration. Proxy is kept in the file
// for deployments that need an egress proxy; the console does not edit it.
type Config struct {
	Enabled         bool           `json:"enabled"`
	IntervalMinutes int            `json:"interval_minutes"`
	Proxy           string         `json:"proxy,omitempty"`
	Queries         []github.Query `json:"queries"`
}

// DefaultConfig is what a fresh instance starts with: monitoring is off, and
// there is no query to run until the operator adds one.
func DefaultConfig() Config {
	return Config{Enabled: false, IntervalMinutes: defaultIntervalMinutes, Queries: []github.Query{}}
}

func configPath(dataDir string) string {
	return filepath.Join(dataDir, ConfigFileName)
}

// LoadConfig reads the instance configuration. A missing file is a default;
// an unreadable or invalid file is an error the caller reports instead of
// silently replacing with defaults.
func LoadConfig(dataDir string) (Config, error) {
	data, err := os.ReadFile(configPath(dataDir))
	if errors.Is(err, os.ErrNotExist) {
		return DefaultConfig(), nil
	}
	if err != nil {
		return Config{}, fmt.Errorf("读取 GitHub 监控配置失败：%w", err)
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("GitHub 监控配置不是合法 JSON：%w", err)
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// SaveConfig writes the configuration through a 0600 temp file and rename.
func SaveConfig(dataDir string, cfg Config) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化 GitHub 监控配置失败：%w", err)
	}
	return writeFileAtomic(configPath(dataDir), append(data, '\n'), 0o600)
}

// Validate checks every field the console may save. The limits are structural
// (one query cannot pin 20 goroutines or hold an unbounded syntax blob), not
// a judgement about what to search for.
func (c Config) Validate() error {
	if c.IntervalMinutes < minIntervalMinutes || c.IntervalMinutes > maxIntervalMinutes {
		return fmt.Errorf("巡检间隔必须在 %d..%d 分钟之间", minIntervalMinutes, maxIntervalMinutes)
	}
	if len(c.Queries) > maxQueries {
		return fmt.Errorf("查询最多 %d 条", maxQueries)
	}
	seen := make(map[string]struct{}, len(c.Queries))
	for _, q := range c.Queries {
		if err := validateQuery(q, true); err != nil {
			return err
		}
		if _, ok := seen[q.ID]; ok {
			return fmt.Errorf("查询 ID 重复：%s", q.ID)
		}
		seen[q.ID] = struct{}{}
	}
	return nil
}

// validateQuery checks the fields shared by create, update and load. requireID
// is false only for a create before an ID has been minted.
func validateQuery(q github.Query, requireID bool) error {
	if requireID && strings.TrimSpace(q.ID) == "" {
		return errors.New("查询缺少 ID")
	}
	if strings.TrimSpace(q.Name) == "" {
		return errors.New("查询名称不能为空")
	}
	if strings.TrimSpace(q.Syntax) == "" || len(q.Syntax) > maxSyntaxBytes {
		return fmt.Errorf("查询语法不能为空且不能超过 %d 字节", maxSyntaxBytes)
	}
	if strings.ContainsAny(q.Syntax, "\n\r\x00") {
		return errors.New("查询语法不能有换行或 NUL")
	}
	switch q.Kind {
	case github.KindCode, github.KindRepos, github.KindCommits, github.KindIssues, github.KindUsers:
	default:
		return fmt.Errorf("未知的查询类型 %q", q.Kind)
	}
	if q.Limit < 1 || q.Limit > maxQueryLimit {
		return fmt.Errorf("结果上限必须在 1..%d 之间", maxQueryLimit)
	}
	return nil
}

// normalizeQuery trims the operator-facing text but keeps the search
// expression verbatim: GitHub treats spaces as syntax.
func normalizeQuery(q github.Query) github.Query {
	q.Name = strings.TrimSpace(q.Name)
	q.ID = strings.TrimSpace(q.ID)
	return q
}

func mkdirAll(path string, perm os.FileMode) error {
	return os.MkdirAll(path, perm)
}

// writeFileAtomic creates the parent and replaces the target in one rename.
// Existing files are not truncated in place, so a crash cannot leave a
// half-written credential or state file behind.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("创建数据目录失败：%w", err)
	}
	tmp, err := os.CreateTemp(dir, ".ghmonitor-*")
	if err != nil {
		return fmt.Errorf("创建临时文件失败：%w", err)
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("设置文件权限失败：%w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("写入文件失败：%w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("关闭临时文件失败：%w", err)
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("替换文件失败：%w", err)
	}
	return nil
}
