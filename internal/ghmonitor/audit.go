package ghmonitor

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/c1ayooo/4zops/github"
	"github.com/c1ayooo/4zops/github/audit"
	"github.com/c1ayooo/4zops/github/quarantine"
)

const (
	defaultAuditTimeout = 180 * time.Second
	auditCacheTTL       = 7 * 24 * time.Hour
)

type auditCacheFile struct {
	CreatedAt time.Time     `json:"created_at"`
	Verdict   audit.Verdict `json:"verdict"`
}

// AuditFinding audits one lead's source file and records the verdict on the
// lead. All third-party bytes go through quarantine first; only the fixed
// prompt in the audit package is handed to the model, never text copied from
// the file. Failure and timeout are dangerous verdicts, never "no findings".
func (s *Service) AuditFinding(ctx context.Context, id string) (audit.Verdict, error) {
	f, ok, err := s.Find(id)
	if err != nil {
		return failClosed("读取线索失败：" + err.Error()), nil
	}
	if !ok {
		return audit.Verdict{}, ErrFindingNotFound
	}
	verdict := s.auditLead(ctx, f.Finding)
	// Even a fetch failure or a dead auditor is a verdict on the lead. An early
	// return here used to leave fail-closed results only in the HTTP response.
	if err := s.SetAudit(id, string(verdict.Level), verdict.Summary, verdict.ReportDir); err != nil {
		return verdict, fmt.Errorf("审计结论写入线索失败：%w", err)
	}
	return verdict, nil
}

// auditLead always returns a verdict; a failure is dangerous by construction.
func (s *Service) auditLead(ctx context.Context, f github.Finding) audit.Verdict {
	tokens, err := LoadTokens(s.dataDir)
	if err != nil {
		return failClosed(err.Error())
	}
	if len(tokens) == 0 {
		return failClosed("未配置 GitHub 令牌，无法取回审计文件")
	}
	client, err := github.New(github.Config{Base: s.opts.Base, Pool: github.NewPool(tokens)})
	if err != nil {
		return failClosed(redactTokens(err.Error(), tokens))
	}
	body, ref, err := fetchAuditFile(ctx, client, f)
	if err != nil {
		if ctx.Err() != nil {
			return failClosed("审计超时或被取消，按 fail closed 处理")
		}
		return failClosed("GitHub 文件读取失败：" + redactTokens(err.Error(), tokens))
	}
	store := quarantine.New(filepath.Join(s.dataDir, GitHubDir, "quarantine"))
	entry, err := store.Put(body, quarantine.Meta{
		Repo: f.Repo, Path: f.Path, Ref: ref, URL: f.URL,
	})
	if err != nil {
		return failClosed("第三方文件隔离失败：" + redactTokens(err.Error(), tokens))
	}

	auditDir := filepath.Join(s.dataDir, GitHubDir, "audit")
	cachePath := filepath.Join(auditDir, entry.SHA+".json")
	verdict, cached := loadAuditCache(cachePath, time.Now())
	if !cached {
		runner := audit.Runner{
			Bin:     s.opts.Bin,
			Args:    append([]string(nil), s.opts.Args...),
			Timeout: s.auditTimeout(ctx),
			Dir:     auditDir,
		}
		verdict, _ = runner.Audit(ctx, entry.Dir, entry.Meta)
		if cacheable(verdict) {
			_ = saveAuditCache(cachePath, verdict)
		}
	}
	return verdict
}

// fetchAuditFile tries the recorded ref first and then the default branch.
// Code search items carry a blob SHA, which GitHub does not accept as ref;
// without the fallback every code lead fails closed before reaching the
// auditor. The ref actually used is recorded in the quarantine metadata.
func fetchAuditFile(ctx context.Context, client *github.Client, f github.Finding) ([]byte, string, error) {
	ref := strings.TrimSpace(f.Ref)
	if ref == "" {
		ref = strings.TrimSpace(f.SHA)
	}
	if ref != "" {
		body, err := client.File(ctx, f.Repo, f.Path, ref)
		if err == nil {
			return body, ref, nil
		}
		if ctx.Err() != nil {
			return nil, "", err
		}
	}
	body, err := client.File(ctx, f.Repo, f.Path, "")
	return body, "", err
}

func (s *Service) auditTimeout(ctx context.Context) time.Duration {
	timeout := s.opts.Timeout
	if timeout <= 0 {
		timeout = defaultAuditTimeout
	}
	if deadline, ok := ctx.Deadline(); ok {
		if left := time.Until(deadline); left > 0 && left < timeout {
			timeout = left
		}
	}
	return timeout
}

func failClosed(reason string) audit.Verdict {
	return audit.Verdict{Level: audit.LevelDangerous, Summary: reason}
}

func loadAuditCache(path string, now time.Time) (audit.Verdict, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return audit.Verdict{}, false
	}
	var cached auditCacheFile
	if err := json.Unmarshal(raw, &cached); err != nil {
		return audit.Verdict{}, false
	}
	if cached.CreatedAt.IsZero() || cached.Verdict.Level == "" {
		return audit.Verdict{}, false
	}
	age := now.Sub(cached.CreatedAt)
	if age < -time.Minute || age > auditCacheTTL {
		return audit.Verdict{}, false
	}
	if cached.Verdict.ReportDir != "" {
		info, err := os.Stat(filepath.Join(cached.Verdict.ReportDir, "findings.json"))
		if err != nil || info.IsDir() {
			return audit.Verdict{}, false
		}
	}
	return cached.Verdict, true
}

func saveAuditCache(path string, verdict audit.Verdict) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(auditCacheFile{CreatedAt: time.Now().UTC(), Verdict: verdict}, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(raw, '\n'), 0o600)
}

// cacheable keeps transient configuration failures out of the seven-day
// cache: only a verdict backed by a real report is reusable.
func cacheable(verdict audit.Verdict) bool {
	if verdict.ReportDir == "" {
		return false
	}
	info, err := os.Stat(filepath.Join(verdict.ReportDir, "findings.json"))
	return err == nil && !info.IsDir()
}

func redactTokens(text string, tokens []github.Token) string {
	for _, tok := range tokens {
		if value := strings.TrimSpace(tok.Value); value != "" {
			text = strings.ReplaceAll(text, value, "[REDACTED]")
		}
	}
	return text
}
