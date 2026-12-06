package settings

// 观测导出（docs/upstream-backlog.md 第 6 项）的实例设置。
//
// harness 的 otelext.OptionsFromEnv 从宿主子进程的环境里读 OTLP 配置
// （OTEL_EXPORTER_OTLP_ENDPOINT 及各信号端点、OTEL_EXPORTER_OTLP_PROTOCOL、
// OTEL_SERVICE_NAME、采样与 header 等标准 OTEL_* 键），设置页保存的键值对经
// host.Config.Env 注入这条通道。观测端点不是凭据：它原样回显在 View 里。
//
// 只放行 OTEL_ 开头的键：宿主环境被每个会话继承，放行任意键等于把控制面环境
// 抄给执行者。上游另有两个自有键（CYBER_OTEL_PROJECT、
// CYBER_OTEL_CAPTURE_CONTENT），它们不开头的规则同样不放行——这套白名单的
// 边界是「操作员想配置 OTel 导出」，不是「任意遥测开关」。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// OtelEnvIn reads the otel_env key out of a raw PUT body. carried=false keeps
// the stored pairs; an explicit null is rejected because it reads like a save
// and would silently unexport every signal.
func OtelEnvIn(body []byte) (env map[string]string, carried bool, err error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, false, err
	}
	value, ok := raw["otel_env"]
	if !ok {
		return nil, false, nil
	}
	if strings.TrimSpace(string(value)) == "null" {
		return nil, true, fmt.Errorf("otel_env 不能是 null：要修改就给一个 OTEL_ 键值对象，要清空给 {}")
	}
	if err := json.Unmarshal(value, &env); err != nil {
		return nil, true, fmt.Errorf("otel_env 不是键值对象：%w", err)
	}
	return env, true, nil
}

// OtelEnvDiffers reports whether the incoming pairs differ from the stored
// ones. A save that changes nothing must not restart the host.
func OtelEnvDiffers(stored, incoming map[string]string) bool {
	if len(stored) != len(incoming) {
		return true
	}
	for key, value := range incoming {
		if current, ok := stored[key]; !ok || current != value {
			return true
		}
	}
	return false
}

// otelKeyPattern 的形状规则：OTEL_ 前缀加 A-Z、数字、下划线（OTel 规范的键
// 全部是这种大写下划线形式）。等号、空白和控制字符进不了 cmd.Env 的一条
// K=V。
func validOtelKey(key string) bool {
	if !strings.HasPrefix(key, "OTEL_") || len(key) == len("OTEL_") {
		return false
	}
	for _, r := range key {
		switch {
		case r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_':
		default:
			return false
		}
	}
	return true
}

func validOtelValue(value string) bool {
	if strings.TrimSpace(value) == "" {
		return false
	}
	return !strings.ContainsAny(value, "\n\r\x00")
}

// ValidateOtelEnv rejects key/value pairs the child environment cannot carry.
func ValidateOtelEnv(env map[string]string) error {
	for key, value := range env {
		if !validOtelKey(key) {
			return fmt.Errorf("只接受 OTEL_ 开头的键（A-Z、数字、下划线），收到 %q", key)
		}
		if !validOtelValue(value) {
			return fmt.Errorf("%s 的值不能为空，也不能包含换行：%q", key, value)
		}
	}
	return nil
}

// SetOtelEnv replaces the stored OTLP environment. nil keeps the stored pairs
// (a save that did not carry the section); an empty map is the explicit
// "remove every pair". Persisted to settings.json only: the harness file is the
// model configuration and gains nothing here.
func (s *Store) SetOtelEnv(env map[string]string) error {
	if env != nil {
		if err := ValidateOtelEnv(env); err != nil {
			return err
		}
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.mu.RLock()
	f := s.f
	s.mu.RUnlock()
	if env == nil {
		env = f.OtelEnv
	}
	f.OtelEnv = env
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

// OtelEnv returns a copy of the stored pairs.
func (s *Store) OtelEnv() map[string]string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return copyOtelEnv(s.f.OtelEnv)
}

// OtelEnvList renders the pairs as sorted K=V entries for host.Config.Env.
// Sorted because the host compares its environment byte-wise to decide whether
// a save needs a restart; an unstable order turns a no-op save into a restart.
func (s *Store) OtelEnvList() []string {
	env := s.OtelEnv()
	keys := make([]string, 0, len(env))
	for key := range env {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		out = append(out, key+"="+env[key])
	}
	return out
}

func copyOtelEnv(env map[string]string) map[string]string {
	out := make(map[string]string, len(env))
	for key, value := range env {
		out[key] = value
	}
	return out
}
