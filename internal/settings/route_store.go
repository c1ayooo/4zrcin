package settings

// 4z fork-owned. The store side of the account chain: the Route type itself is
// route.go; the kernel's settings.go carries only the File.Route and
// View.RouteManaged fields and two one-line calls (preserveProductSections,
// SecretValues), every accessor lives here.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/c1ayooo/4zrcin/internal/aop"
	"github.com/c1ayooo/4zrcin/internal/modelclient"
)

// Route returns the stored multi-account chain, if any.
func (s *Store) Route() (Route, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.f.Route == nil {
		return Route{}, false
	}
	return *s.f.Route, true
}

// RouteManaged reports whether the console's model half is governed by a
// multi-account route: two or more usable keys on the chain. With one usable
// key the settings form keeps editing it directly, so the legacy behaviour
// stays intact for single-account deployments.
func (s *Store) RouteManaged() bool {
	r, ok := s.Route()
	if !ok {
		return false
	}
	return len(r.UsableKeyIDs()) >= 2
}

// SetRoute validates and persists the account chain to settings.json (never
// the harness file). Secrets merge by key id: an empty APIKey on a known key
// keeps the stored secret, so the console never has to echo it. On the very
// first save the chain's first key may omit its secret and inherits the
// currently effective one — that is how the existing connection joins the
// route. No adoption happens afterwards: a brand-new key must carry a secret.
func (s *Store) SetRoute(in Route) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.mu.RLock()
	stored := s.f.Route
	s.mu.RUnlock()

	if stored == nil && len(in.Keys) > 0 {
		// Adoption: only on the first save, only for the first key of the
		// chain. The source is the effective connection (harness file + env),
		// not the legacy mirror: a deployment that only ever configured
		// cyber.yaml has an empty File.Model here.
		first := &in.Keys[0]
		if strings.TrimSpace(first.APIKey) == "" {
			first.APIKey = strings.TrimSpace(s.Effective().APIKey)
		}
	} else if stored != nil {
		// Merge write-only secrets by key id.
		for i := range in.Keys {
			if strings.TrimSpace(in.Keys[i].APIKey) != "" {
				continue
			}
			for j := range stored.Keys {
				if stored.Keys[j].ID == in.Keys[i].ID {
					in.Keys[i].APIKey = stored.Keys[j].APIKey
					break
				}
			}
		}
	}

	if err := in.Validate(); err != nil {
		return err
	}

	s.mu.RLock()
	f := s.f
	s.mu.RUnlock()
	f.Route = &in
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	s.mu.Lock()
	s.f = f
	s.mu.Unlock()
	return nil
}

// appendRouteSecrets adds the route's keys to a redaction list. Route keys are
// live credentials even while cooling: every one of them must be redacted from
// journals, logs and probe errors.
func (s *Store) appendRouteSecrets(values *[]string) {
	route, ok := s.Route()
	if !ok {
		return
	}
	for i := range route.Keys {
		if secret := strings.TrimSpace(route.Keys[i].APIKey); secret != "" {
			*values = append(*values, secret)
		}
	}
}

// ApplyViewPerField applies only the model fields the request carried
// (ModelFields from ModelFieldsIn); fields not carried keep the current
// effective values. api_key is special: even a carried empty value preserves
// the stored key (a save that clears the key would break the connection).
func ApplyViewPerField(cur Model, in View, carried ModelFields) Model {
	out := cur
	if carried.BaseURL {
		out.BaseURL = strings.TrimSpace(in.BaseURL)
	}
	if carried.Model {
		out.Model = strings.TrimSpace(in.Model)
	}
	if carried.Provider {
		out.Provider = strings.TrimSpace(in.Provider)
	}
	if carried.ContextWindow {
		out.ContextWindow = in.ContextWindow
	}
	if carried.MaxTokens {
		out.MaxTokens = in.MaxTokens
	}
	if k := strings.TrimSpace(in.APIKey); k != "" {
		out.APIKey = k
	} else if !carried.APIKey {
		out.APIKey = cur.APIKey
	}
	return out
}

// ModelFields reports which model fields a raw PUT body carried. The route
// guard needs it because a route-managed save must not touch the model half:
// with a multi-account chain in charge, a model-field save here cannot say
// which key it means.
type ModelFields struct {
	BaseURL, APIKey, Model, Provider, ContextWindow, MaxTokens bool
}

// Any reports whether the body carried at least one model field.
func (m ModelFields) Any() bool {
	return m.BaseURL || m.APIKey || m.Model || m.Provider || m.ContextWindow || m.MaxTokens
}

// ModelFieldsIn reads the model-field keys out of a raw PUT body. A JSON null
// for one of them is rejected: it reads like a save and would silently clear
// a field the operator never saw.
func ModelFieldsIn(body []byte) (ModelFields, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return ModelFields{}, err
	}
	out := ModelFields{}
	for name, carried := range map[string]*bool{
		"base_url": &out.BaseURL, "api_key": &out.APIKey, "model": &out.Model, "provider": &out.Provider,
		"context_window": &out.ContextWindow, "max_tokens": &out.MaxTokens,
	} {
		value, ok := raw[name]
		if !ok {
			continue
		}
		if strings.TrimSpace(string(value)) == "null" {
			return ModelFields{}, fmt.Errorf("模型字段不能为 null（%s）", name)
		}
		*carried = true
	}
	return out, nil
}

// Candidate is an unsaved connection the operator wants probed before saving
// (the console's check-then-save flow). Empty fields mean "not supplied";
// the caller resolves blanks from the stored record when there is one.
type Candidate struct {
	BaseURL  string
	APIKey   string
	Model    string
	Provider string
}

// CheckModelProbe is the direct in-process probe of an explicit connection —
// the check-then-save flow probes the operator's draft before anything is
// written. The probe's own key never reaches an error string the console
// displays (redactKey below); s.redactSecrets alone only knows stored secrets.
func (s *Store) CheckModelProbe(ctx context.Context, probe aop.LLMProbe) ModelProbe {
	c, err := modelclient.NewWithProvider(probe.BaseURL, probe.APIKey, probe.Model, probe.Provider)
	if err != nil {
		return ModelProbe{Error: redactKey(err.Error(), probe.APIKey), Source: "self"}
	}
	c.MaxTokens = 256
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	started := time.Now()
	result, err := c.Check(ctx)
	out := ModelProbe{Probed: true, MS: time.Since(started).Milliseconds(), Source: "self"}
	if err != nil {
		out.Error = redactKey(s.redactSecrets(err.Error()), probe.APIKey)
	} else {
		out.Available = true
		out.ReturnedModel = result.ReturnedModel
	}
	return out
}

// redactKey keeps one explicit secret (a candidate key the operator just typed,
// a route key pulled from the store for a probe) out of displayed text.
func redactKey(text string, secrets ...string) string {
	for _, secret := range secrets {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "***")
		}
	}
	return text
}

// CheckModelProbeOnline is CheckModelOnline for an explicit connection: the
// check-then-save flow probes the operator's draft (with the candidate key, or
// the stored key of an existing record) before anything is saved.
func (s *Store) CheckModelProbeOnline(ctx context.Context, baseURL, token string, probe aop.LLMProbe) (ModelProbe, error) {
	client := aop.New(baseURL, token)
	started := time.Now()
	result, err := client.ProbeLLM(ctx, probe)
	if err != nil {
		// The host answers a failed probe (a bad key, a missing model) with
		// invalid_argument and its own message. That is an answer, not a
		// transport failure: returning it keeps the caller from probing twice
		// and masks nothing.
		var connectErr *aop.ConnectError
		if errors.As(err, &connectErr) && strings.EqualFold(connectErr.Code, "invalid_argument") {
			return ModelProbe{
				Probed: true, Available: false, Source: "host",
				Error: redactKey(s.redactSecrets(connectErr.Message), probe.APIKey),
				MS:    time.Since(started).Milliseconds(),
			}, nil
		}
		return ModelProbe{}, err
	}
	out := ModelProbe{
		Probed: true, Available: result.OK, Source: "host",
		ReturnedModel: result.Model, MS: time.Since(started).Milliseconds(),
	}
	if result.LatencyMS > 0 {
		out.MS = result.LatencyMS
	}
	if result.Error != "" {
		out.Error = redactKey(s.redactSecrets(result.Error), probe.APIKey)
	}
	// A catalogue is metadata, not a second inference: a provider without one
	// (Supported=false) or a failing call does not invalidate the probe.
	if models, modelErr := client.ListModels(ctx, probe); modelErr == nil && models.Supported {
		out.Models = models.Models
	}
	return out, nil
}
