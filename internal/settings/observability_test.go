package settings

import (
	"path/filepath"
	"strings"
	"testing"
)

// 只有 OTEL_ 开头的键能进宿主环境：宿主子进程继承这份环境，一个任意键等于把
// 控制面进程里的任意变量抄给每个会话。非 OTEL_ 键在保存前拒绝，不静默丢弃。
func TestValidateOtelEnvRejectsForeignKeys(t *testing.T) {
	err := ValidateOtelEnv(map[string]string{"CYBER_OTEL_PROJECT": "x"})
	if err == nil {
		t.Fatalf("CYBER_OTEL_PROJECT 被放行：只允许 OTEL_ 开头")
	}
	if err := ValidateOtelEnv(map[string]string{"OTEL_SERVICE_NAME": "zrcin"}); err != nil {
		t.Fatalf("OTEL_SERVICE_NAME 被拒绝：%v", err)
	}
}

// 空键、空值和带控制字符的值无法成为一条合法的环境变量：写进 cmd.Env 会截断
// 或注入后续条目，保存前拒绝而不是启动宿主时炸。
func TestValidateOtelEnvRejectsUnrepresentablePairs(t *testing.T) {
	cases := map[string]map[string]string{
		"空键":       {"": "v"},
		"空值":       {"OTEL_SERVICE_NAME": ""},
		"仅空白值":     {"OTEL_SERVICE_NAME": "   "},
		"键带等号":     {"OTEL_A=B": "v"},
		"键带空白":     {"OTEL_SERVICE NAME": "v"},
		"键非法字符":    {"OTEL-KEY": "v"},
		"值带换行":     {"OTEL_SERVICE_NAME": "a\nb"},
		"值带 NUL":   {"OTEL_SERVICE_NAME": "a\x00b"},
		"键小写不匹配规范": {"otel_service_name": "v"},
	}
	for name, env := range cases {
		if err := ValidateOtelEnv(env); err == nil {
			t.Fatalf("%s 被放行：%v", name, env)
		}
	}
}

// OTLP 的键值形式多样（endpoint 是 URL，propagator 是逗号清单，header 可以带
// =），验证只管形状，不猜语义。
func TestValidateOtelEnvAcceptsStandardShapes(t *testing.T) {
	env := map[string]string{
		"OTEL_EXPORTER_OTLP_ENDPOINT":         "http://collector.internal:4318",
		"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT":  "http://collector.internal:4318/v1/traces",
		"OTEL_EXPORTER_OTLP_PROTOCOL":         "http/protobuf",
		"OTEL_SERVICE_NAME":                   "zrcin",
		"OTEL_PROPAGATORS":                    "tracecontext,baggage",
		"OTEL_EXPORTER_OTLP_HEADERS":          "x-tenant=acme,x-scope=proj",
		"OTEL_EXPORTER_OTLP_TRACES_TIMEOUT":   "1500",
		"OTEL_EXPORTER_OTLP_METRICS_ENDPOINT": "https://collector.internal:4318/v1/metrics",
	}
	if err := ValidateOtelEnv(env); err != nil {
		t.Fatalf("标准形状被拒绝：%v", err)
	}
}

// SetOtelEnv 落盘到 settings.json，并且不碰模型与账号链：一次观测配置的保存
// 不能重写连接。
func TestSetOtelEnvPersistsWithoutTouchingModel(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	store, err := LoadAt(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save(File{Model: Model{BaseURL: "http://gw.test", APIKey: "sk-1", Model: "m-1"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetOtelEnv(map[string]string{"OTEL_SERVICE_NAME": "zrcin"}); err != nil {
		t.Fatal(err)
	}
	round, err := LoadAt(path, "")
	if err != nil {
		t.Fatal(err)
	}
	env := round.OtelEnv()
	if env["OTEL_SERVICE_NAME"] != "zrcin" || len(env) != 1 {
		t.Fatalf("otel_env = %v", env)
	}
	if got := round.Get().Model; got.BaseURL != "http://gw.test" || got.APIKey != "sk-1" || got.Model != "m-1" {
		t.Fatalf("model 被观测保存改写：%+v", got)
	}
}

// 未携带 otel_env 的保存路径（模型另存、路由更新、运行时设置）不得清空已存环境。
func TestSaveAndSetRuntimePreserveStoredOtelEnv(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	store, err := LoadAt(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetOtelEnv(map[string]string{"OTEL_SERVICE_NAME": "zrcin"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(File{Model: Model{BaseURL: "http://gw.test/v1", APIKey: "k", Model: "m"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetRuntime(Runtime{AuxiliaryConcurrency: 2}); err != nil {
		t.Fatal(err)
	}
	round, err := LoadAt(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if env := round.OtelEnv(); len(env) != 1 || env["OTEL_SERVICE_NAME"] != "zrcin" {
		t.Fatalf("otel_env 被 Save/SetRuntime 清空：%v", env)
	}
}

// SetOtelEnv 的 nil 不是「清空」：显式清空走空 map。两条路径都要有明确语义。
func TestSetOtelEnvNilKeepsEmptyClears(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	store, err := LoadAt(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetOtelEnv(map[string]string{"OTEL_SERVICE_NAME": "zrcin"}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetOtelEnv(nil); err != nil {
		t.Fatalf("nil 应当保留已存值：%v", err)
	}
	if env := store.OtelEnv(); len(env) != 1 {
		t.Fatalf("nil 清空了已存值：%v", env)
	}
	if err := store.SetOtelEnv(map[string]string{}); err != nil {
		t.Fatal(err)
	}
	if env := store.OtelEnv(); len(env) != 0 {
		t.Fatalf("空 map 应当清空：%v", env)
	}
}

// OtelEnvList 是传给宿主环境的 K=V 清单：键排序稳定，宿主的 Update 靠逐字节
// 对比判断是否需要重启，顺序不稳定会把一次无关保存变成宿主重启。
func TestOtelEnvListIsSortedAndStable(t *testing.T) {
	dir := t.TempDir()
	store, err := LoadAt(filepath.Join(dir, "settings.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetOtelEnv(map[string]string{
		"OTEL_SERVICE_NAME": "zrcin",
		"OTEL_PROPAGATORS":  "tracecontext",
	}); err != nil {
		t.Fatal(err)
	}
	first := store.OtelEnvList()
	second := store.OtelEnvList()
	if strings.Join(first, "\n") != strings.Join(second, "\n") {
		t.Fatalf("清单不稳定：%v vs %v", first, second)
	}
	want := []string{"OTEL_PROPAGATORS=tracecontext", "OTEL_SERVICE_NAME=zrcin"}
	if strings.Join(first, "\n") != strings.Join(want, "\n") {
		t.Fatalf("OtelEnvList = %v, want %v", first, want)
	}
}

// View 是控制台的读面：otel_env 原样可见（OTLP 端点不是凭据），空时省略。
func TestViewCarriesOtelEnv(t *testing.T) {
	dir := t.TempDir()
	store, err := LoadAt(filepath.Join(dir, "settings.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	if v := store.View(); len(v.OtelEnv) != 0 {
		t.Fatalf("空实例 View.OtelEnv = %v, want 缺省", v.OtelEnv)
	}
	if err := store.SetOtelEnv(map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": "http://c.test:4318"}); err != nil {
		t.Fatal(err)
	}
	v := store.View()
	if v.OtelEnv["OTEL_EXPORTER_OTLP_ENDPOINT"] != "http://c.test:4318" {
		t.Fatalf("View.OtelEnv = %v", v.OtelEnv)
	}
}
