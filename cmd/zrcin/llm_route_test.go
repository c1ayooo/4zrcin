package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/api"
	"github.com/c1ayooo/4zrcin/internal/host"
	"github.com/c1ayooo/4zrcin/internal/llmroute"
	"github.com/c1ayooo/4zrcin/internal/settings"
)

// 切换管理器 + 假 pusher + 假时钟。生产适配器（真宿主端点）的确认语义由
// internal/host 的 PushRuntimeConfigWatch 测试覆盖；这里证明管理器的决策：
// 何时推、被拒怎么办、何时落盘、何时休眠、从不重启。

type fakePush struct {
	Model settings.Model
	// Window > 0 marks a key-only push (quiet-window confirmation); 0 marks a
	// vendor change (binding confirmation).
	Window time.Duration
}

type fakeRoutePusher struct {
	mu         sync.Mutex
	pushes     []fakePush
	queue      []error           // consumed per push; nil entries succeed
	nodeErrors map[string]string // served by AgentErrors (the tick's late-rejection poll)
	staged     []string          // served by Stage: the key the store held each time it ran
	store      *settings.Store
}

func (f *fakeRoutePusher) Push(_ context.Context, m settings.Model, window time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pushes = append(f.pushes, fakePush{Model: m, Window: window})
	if len(f.queue) > 0 {
		err := f.queue[0]
		f.queue = f.queue[1:]
		return err
	}
	return nil
}

func (f *fakeRoutePusher) Stage() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := ""
	if f.store != nil {
		key = f.store.Effective().APIKey
	}
	f.staged = append(f.staged, key)
	return nil
}

func (f *fakeRoutePusher) AgentErrors(_ context.Context) (map[string]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]string{}
	for k, v := range f.nodeErrors {
		out[k] = v
	}
	return out, nil
}

func (f *fakeRoutePusher) recorded() []fakePush {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakePush(nil), f.pushes...)
}

func (f *fakeRoutePusher) stagedKeys() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.staged...)
}

func routeTestChain() settings.Route {
	return settings.Route{
		Connections: []settings.Connection{
			{ID: "conn-a", Label: "A 家", BaseURL: "https://a.example.com/v1", Provider: "openai", Model: "model-a"},
			{ID: "conn-b", Label: "B 家", BaseURL: "https://b.example.com/v1", Provider: "anthropic", Model: "model-b"},
		},
		Keys: []settings.Key{
			{ID: "a1", ConnectionID: "conn-a", Label: "A1", APIKey: "sk-a1"},
			{ID: "a2", ConnectionID: "conn-a", Label: "A2", APIKey: "sk-a2"},
			{ID: "b1", ConnectionID: "conn-b", Label: "B1", APIKey: "sk-b1"},
		},
	}
}

// routeTestStore is a store whose harness file names a1, so the running
// connection is a chain key from the start.
func routeTestStore(t *testing.T) (*settings.Store, settings.Route) {
	t.Helper()
	dir := t.TempDir()
	harness := filepath.Join(dir, "cyber.yaml")
	body := `llm:
    active_profile: main
    providers:
        - id: main
          provider: openai
          base_url: https://a.example.com/v1
          api_key: sk-a1
          model: model-a
`
	if err := os.WriteFile(harness, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := settings.LoadAt(filepath.Join(dir, "settings.json"), harness)
	if err != nil {
		t.Fatal(err)
	}
	route := routeTestChain()
	if err := st.SetRoute(route); err != nil {
		t.Fatal(err)
	}
	proj, err := route.Project("a1")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Save(settings.File{Model: proj}); err != nil {
		t.Fatal(err)
	}
	return st, route
}

// setup saves the chain and mirrors a1 into the harness file, so the manager
// adopts a1 as the running connection at construction — the boot shape of a
// real deployment whose route file survived a restart.
func routeTestSetup(t *testing.T, results []error, opts ...func(*routeManager)) (*routeManager, *settings.Store, *fakeRoutePusher, *time.Time) {
	t.Helper()
	st, _ := routeTestStore(t)
	now := time.Unix(1_800_000_000, 0)
	fake := &fakeRoutePusher{queue: results, store: st}
	cfg := hubConfig{LocalHost: &host.Host{}}
	mgr := newRouteManager(context.Background(), st, cfg, fake, classifyRouteError, nil, nil, func() time.Time { return now })
	for _, opt := range opts {
		opt(mgr)
	}
	<-mgr.waitIdle()
	return mgr, st, fake, &now
}

// classifyRouteError mirrors the hub wiring: one needle table, internal/api.
func classifyRouteError(text string) llmroute.Failure {
	class := llmroute.FailureConnection
	switch api.ClassifyProviderErrorText(text).String() {
	case "auth":
		return llmroute.FailureAuth
	case "quota":
		return llmroute.FailureQuota
	case "rate":
		return llmroute.FailureRate
	}
	return class
}

// quotaRejection 是节点对候选的探测结论（宿主把它存成 ConfigError 原样带出）。
func quotaRejection() error {
	return &host.NodeRejection{Text: "provider probe failed: API error (402): insufficient quota"}
}

// 超时类首次失败、后台切换逐个被拒直到耗尽：与凭据类一样欠一次暂停——同步
// 路径的超时耗尽会暂停，异步走完全链的耗尽不能因为类别不同就静默继续，让
// 项目在坏连接上一轮轮空转。
func TestRouteManagerTimeoutExhaustionPausesAsync(t *testing.T) {
	var pausedClass, pausedReason string
	mgr, _, fake, _ := routeTestSetup(t, []error{quotaRejection()}, func(m *routeManager) {
		m.onPause = func(class, reason string) { pausedClass, pausedReason = class, reason }
	})
	if !mgr.HandleFailure("a1", llmroute.FailureTimeout, "API error (408): timeout") {
		t.Fatal("HandleFailure not owned although b1 was selectable")
	}
	<-mgr.waitIdle()
	if pausedClass != "timeout" || pausedReason == "" {
		t.Fatalf("async exhaustion after a timeout did not pause: class=%q reason=%q", pausedClass, pausedReason)
	}
	pushes := fake.recorded()
	if len(pushes) != 2 || pushes[1].Model.APIKey != "sk-a1" {
		t.Fatalf("pushes = %+v, want b1 rejected then compensate a1", pushes)
	}
}

// 切换成功即清欠账：欠账只属于「由那次失败启动、最后耗尽」的走链。中途换成
// 功后链恢复健康，之后再来一次限流耗尽（按口径不暂停），不能按过期的凭据
// 类别把项目暂停掉。
func TestRouteManagerSuccessfulSwitchClearsTheOwedPause(t *testing.T) {
	var pausedClass string
	mgr, _, fake, _ := routeTestSetup(t, []error{nil, quotaRejection()}, func(m *routeManager) {
		m.onPause = func(class, reason string) { pausedClass = class }
	})
	if !mgr.HandleFailure("a1", llmroute.FailureQuota, "insufficient quota") {
		t.Fatal("HandleFailure not owned")
	}
	<-mgr.waitIdle()
	if mgr.CurrentKey() != "a2" {
		t.Fatalf("applied = %q, want the successful switch to a2", mgr.CurrentKey())
	}
	if !mgr.HandleFailure("a2", llmroute.FailureRate, "429") {
		t.Fatal("rate failure on the applied key stays owned")
	}
	<-mgr.waitIdle()
	if pausedClass != "" {
		t.Fatalf("stale credential debt paused the project on a rate exhaustion: %q", pausedClass)
	}
	if pushes := fake.recorded(); len(pushes) != 3 {
		t.Fatalf("pushes = %d, want a2, b1 rejected, compensate a2", len(pushes))
	}
}

// 链耗尽又不暂停的类别（限流/瞬时）：接管是真的（连接保持），「正在切换账号」
// 不是——裁决的理由句如实说耗尽，不许诺一个不会发生的切换。
func TestRoutedFailureExhaustedRateReportsTruthNotASwitchPromise(t *testing.T) {
	mgr, _, _, _ := routeTestSetup(t, []error{nil, nil})
	if !mgr.HandleFailure("a1", llmroute.FailureQuota, "insufficient quota") {
		t.Fatal("HandleFailure not owned")
	}
	<-mgr.waitIdle()
	if !mgr.HandleFailure("a2", llmroute.FailureRate, "429") {
		t.Fatal("rate failure stays owned")
	}
	<-mgr.waitIdle()
	if mgr.CurrentKey() != "b1" {
		t.Fatalf("applied = %q, want b1", mgr.CurrentKey())
	}
	handled, reason := mgr.handleRoutedFailure("b1", "rate", "429")
	if !handled {
		t.Fatal("a rate exhaustion stays handled: the class never pauses")
	}
	if reason == "" || strings.Contains(reason, "正在切换账号") {
		t.Fatalf("exhausted rate verdict = %q; must report the exhaustion, not a switch promise", reason)
	}
}

// 同家换号：拒绝窗口确认（无正面证据），成功后落盘并刷新生效连接。
func TestRouteManagerKeyOnlySwitch(t *testing.T) {
	mgr, st, fake, _ := routeTestSetup(t, nil)
	if handled := mgr.HandleFailure("a1", llmroute.FailureAuth, "API error (401): invalid key"); !handled {
		t.Fatal("HandleFailure not owned although candidates exist")
	}
	<-mgr.waitIdle()
	pushes := fake.recorded()
	if len(pushes) != 1 {
		t.Fatalf("pushes = %d, want 1", len(pushes))
	}
	if pushes[0].Window <= 0 {
		t.Fatalf("key-only switch must use the quiet-window confirmation, got window %v", pushes[0].Window)
	}
	if got := pushes[0].Model.APIKey; got != "sk-a2" {
		t.Fatalf("pushed key = %q, want sk-a2", got)
	}
	// The node accepted: the projection reaches the files, so a crash restart
	// comes up on the key the node took.
	if got := st.Effective().APIKey; got != "sk-a2" {
		t.Fatalf("effective key after switch = %q", got)
	}
	if mgr.CurrentKey() != "a2" {
		t.Fatalf("applied = %q, want a2", mgr.CurrentKey())
	}
	if !mgr.tracker.Open("a1") {
		t.Fatal("the failed key is not cooling")
	}
}

// 被拒：候选被拒后记冷却、继续走下一个；换家走绑定确认（window 0）。
func TestRouteManagerRejectionFallsToNextCandidate(t *testing.T) {
	mgr, st, fake, _ := routeTestSetup(t, []error{quotaRejection()})
	if !mgr.HandleFailure("a1", llmroute.FailureQuota, "insufficient quota") {
		t.Fatal("HandleFailure not owned")
	}
	<-mgr.waitIdle()
	pushes := fake.recorded()
	if len(pushes) != 2 {
		t.Fatalf("pushes = %d, want 2 (rejected a2, then b1)", len(pushes))
	}
	if pushes[0].Model.APIKey != "sk-a2" || pushes[0].Window <= 0 {
		t.Fatalf("first push = %+v, want a2 via quiet window", pushes[0])
	}
	if pushes[1].Model.APIKey != "sk-b1" || pushes[1].Window != 0 {
		t.Fatalf("second push = %+v, want b1 via binding confirmation", pushes[1])
	}
	if mgr.CurrentKey() != "b1" {
		t.Fatalf("applied = %q, want b1", mgr.CurrentKey())
	}
	if !mgr.tracker.Open("a2") {
		t.Fatal("the rejected candidate is not cooling")
	}
	if got := st.Effective().APIKey; got != "sk-b1" {
		t.Fatalf("effective key = %q, want sk-b1", got)
	}
}

// 全部候选被拒：不落盘任何被拒投影，把仍在运行的连接补偿推回宿主。
func TestRouteManagerAllRejectedCompensatesRunning(t *testing.T) {
	mgr, st, fake, _ := routeTestSetup(t, []error{quotaRejection(), quotaRejection()})
	if !mgr.HandleFailure("a1", llmroute.FailureQuota, "insufficient quota") {
		t.Fatal("HandleFailure not owned")
	}
	<-mgr.waitIdle()
	pushes := fake.recorded()
	if len(pushes) != 3 {
		t.Fatalf("pushes = %d, want 3 (a2, b1 rejected; compensate a1)", len(pushes))
	}
	if got := pushes[2].Model.APIKey; got != "sk-a1" {
		t.Fatalf("compensation push = %q, want the running sk-a1", got)
	}
	if mgr.CurrentKey() != "a1" {
		t.Fatalf("applied = %q, want a1 (still running)", mgr.CurrentKey())
	}
	if got := st.Effective().APIKey; got != "sk-a1" {
		t.Fatalf("a rejected projection reached disk: %q", got)
	}
	// 熔断态下再来的凭据类失败交回外壳暂停（今天的单号行为）。
	if mgr.HandleFailure("a1", llmroute.FailureQuota, "insufficient quota") {
		t.Fatal("exhausted auth failure must hand the pause back to the shell")
	}
	if !mgr.HandleFailure("a1", llmroute.FailureRate, "429") {
		t.Fatal("exhausted rate failure never pauses and stays owned")
	}
}

// 同步路径还有候选、但巡检走完全链才耗尽：暂停回调此时补上（凭据类才欠）。
func TestRouteManagerAsyncExhaustionInvokesPause(t *testing.T) {
	var pausedClass, pausedReason string
	mgr, _, fake, _ := routeTestSetup(t, []error{quotaRejection(), quotaRejection()}, func(m *routeManager) {
		m.onPause = func(class, reason string) { pausedClass, pausedReason = class, reason }
	})
	if !mgr.HandleFailure("a1", llmroute.FailureQuota, "insufficient quota") {
		t.Fatal("HandleFailure not owned although candidates existed")
	}
	<-mgr.waitIdle()
	if pausedClass == "" {
		t.Fatal("async exhaustion did not invoke the pause callback")
	}
	// S3 乙-2：触发欠账的是 quota 失败，暂停回调必须带真实类别——恒报 auth
	// 会把额度耗尽渲染成「认证被拒」，操作员修错方向。
	if pausedClass != "quota" || pausedReason == "" {
		t.Fatalf("pause args = %q %q, want the real credential class (quota)", pausedClass, pausedReason)
	}
	// 补偿推送仍在运行的连接（与同步用例同一语义）。
	pushes := fake.recorded()
	if len(pushes) != 3 || pushes[2].Model.APIKey != "sk-a1" {
		t.Fatalf("compensation push missing: %+v", pushes)
	}
}

// 宿主不可达：不记账、目标保留待应用，下一拍重试成功。
func TestRouteManagerUnreachableParksThenRetries(t *testing.T) {
	mgr, _, fake, _ := routeTestSetup(t, []error{errors.New("本机宿主不在线")})
	if !mgr.HandleFailure("a1", llmroute.FailureAuth, "401") {
		t.Fatal("HandleFailure not owned")
	}
	<-mgr.waitIdle()
	if got := mgr.CurrentKey(); got != "a1" {
		t.Fatalf("an unreachable push must not move the applied key, got %q", got)
	}
	if mgr.tracker.Open("a2") {
		t.Fatal("an unreachable host is not the key's fault; no cooldown may be recorded")
	}
	status := mgr.Status()
	if status.PendingKey != "a2" {
		t.Fatalf("pending = %q, want a2", status.PendingKey)
	}
	// 下一拍：宿主恢复，重试成功。
	mgr.RouteUpdated()
	<-mgr.waitIdle()
	<-mgr.waitIdle()
	if mgr.CurrentKey() != "a2" {
		t.Fatalf("retry did not land; applied = %q", mgr.CurrentKey())
	}
	if len(fake.recorded()) != 2 {
		t.Fatalf("pushes = %d, want the retry", len(fake.recorded()))
	}
}

// harness 侧被手改：路由休眠，不推送、失败交回外壳。
func TestRouteManagerDormantOnExternalEdit(t *testing.T) {
	mgr, st, fake, _ := routeTestSetup(t, nil)
	// 操作员在 harness 侧改了连接：写一个不在链上的 Key。
	harness := st.Path()
	body := `llm:
    active_profile: main
    providers:
        - id: main
          provider: openai
          base_url: https://a.example.com/v1
          api_key: sk-external
          model: model-a
`
	if err := os.WriteFile(harness, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr.RouteUpdated()
	<-mgr.waitIdle()
	if status := mgr.Status(); status.Dormant == "" {
		t.Fatal("the route did not go dormant after an external edit")
	}
	if len(fake.recorded()) != 0 {
		t.Fatalf("a dormant route pushed %d times", len(fake.recorded()))
	}
	if mgr.HandleFailure("a1", llmroute.FailureAuth, "401") {
		t.Fatal("a dormant route must hand failures back to today's behaviour")
	}
}

// 休眠路由的重新采用是一次显式接管；宿主暂不可达时这个意图必须保留——
// 下一拍继续重试，而不是重新休眠、把待应用的切换丢掉。
func TestRouteManagerReadoptRetriesAfterUnreachableHost(t *testing.T) {
	mgr, st, fake, _ := routeTestSetup(t, []error{errors.New("本机宿主不在线")})
	// 操作员在 harness 侧把连接换成了链外的 Key：路由休眠。
	body := `llm:
    active_profile: main
    providers:
        - id: main
          provider: openai
          base_url: https://a.example.com/v1
          api_key: sk-external
          model: model-a
`
	if err := os.WriteFile(st.Path(), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr.RouteUpdated()
	<-mgr.waitIdle()
	if mgr.Status().Dormant == "" {
		t.Fatal("setup: route should be dormant")
	}
	mgr.Readopt()
	<-mgr.waitIdle()
	status := mgr.Status()
	if status.Dormant != "" {
		t.Fatalf("an unreachable host re-dormant the takeover: %q", status.Dormant)
	}
	if status.PendingKey != "a1" {
		t.Fatalf("pending = %q, want the takeover target a1", status.PendingKey)
	}
	// 下一拍（宿主恢复）：待应用的接管目标被重试并落地。
	mgr.Trigger("retry")
	<-mgr.waitIdle()
	if got := mgr.CurrentKey(); got != "a1" {
		t.Fatalf("retry did not land; applied = %q", got)
	}
	status = mgr.Status()
	if status.Dormant != "" || status.PendingKey != "" {
		t.Fatalf("after retry dormant=%q pending=%q", status.Dormant, status.PendingKey)
	}
	if len(fake.recorded()) != 2 {
		t.Fatalf("pushes = %d, want the failed attempt and the retry", len(fake.recorded()))
	}
}

// 冷却结束：自动切回链首。
func TestRouteManagerCooldownExpirySwitchesBack(t *testing.T) {
	mgr, _, fake, now := routeTestSetup(t, nil)
	if !mgr.HandleFailure("a1", llmroute.FailureAuth, "401") {
		t.Fatal("HandleFailure not owned")
	}
	<-mgr.waitIdle()
	if mgr.CurrentKey() != "a2" {
		t.Fatalf("setup switch failed: applied = %q", mgr.CurrentKey())
	}
	*now = now.Add(61 * time.Second) // a1 的 1 分钟冷却结束
	mgr.RouteUpdated()
	<-mgr.waitIdle()
	pushes := fake.recorded()
	if len(pushes) != 2 || pushes[1].Model.APIKey != "sk-a1" {
		t.Fatalf("switch-back pushes = %+v", pushes)
	}
	if mgr.CurrentKey() != "a1" {
		t.Fatalf("applied = %q, want a1 after expiry", mgr.CurrentKey())
	}
}

// 前提不满足：可管理可保存，但绝不推送，失败交回今天的行为。
// 严格钉住：失败只冷却、不换号；凭据类交回外壳暂停；冷却结束自动切回。
func TestRouteManagerStrictPinStaysAndRecovers(t *testing.T) {
	var paused int
	mgr, st, fake, now := routeTestSetup(t, nil, func(m *routeManager) {
		m.onPause = func(class, reason string) { paused++ }
	})
	// 打开严格钉住并把手动指定放到 a1（当前生效号，无推送需要）。
	route, ok := st.Route()
	if !ok {
		t.Fatal("route lost")
	}
	route.Pinned = "a1"
	route.StrictPin = true
	if err := st.SetRoute(route); err != nil {
		t.Fatal(err)
	}
	mgr.RouteUpdated()
	<-mgr.waitIdle()

	// a1 被拒：交回外壳（handled=false → 凭据类会暂停），不推送、不换号。
	if mgr.HandleFailure("a1", llmroute.FailureAuth, "401") {
		t.Fatal("strict pin must hand the failure back to today's behaviour")
	}
	<-mgr.waitIdle()
	if len(fake.recorded()) != 0 {
		t.Fatalf("strict pin pushed %d times", len(fake.recorded()))
	}
	if mgr.CurrentKey() != "a1" {
		t.Fatalf("strict pin moved away: applied = %q", mgr.CurrentKey())
	}
	if paused != 0 {
		t.Fatal("strict pin must not invoke the async pause callback (the shell pauses synchronously)")
	}
	// 巡检：a1 冷却中，不得切去别的号。
	mgr.RouteUpdated()
	<-mgr.waitIdle()
	if mgr.CurrentKey() != "a1" {
		t.Fatalf("strict pin wandered during cooldown: %q", mgr.CurrentKey())
	}
	// 冷却结束：自动切回？applied 已是 a1，无需推送；验证 Select 仍指向 a1。
	*now = now.Add(61 * time.Second)
	mgr.RouteUpdated()
	<-mgr.waitIdle()
	route, _ = st.Route()
	if got, ok := mgr.tracker.Select(route); !ok || got != "a1" {
		t.Fatalf("after expiry Select = %q %v, want a1", got, ok)
	}
	// 对照：非严格时同样的失败会走候选（既有用例已证），此处只证严格语义。
	_ = st
}

func TestRouteManagerPreconditionBlocksPushes(t *testing.T) {
	dir := t.TempDir()
	st, err := settings.LoadAt(filepath.Join(dir, "settings.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetRoute(routeTestChain()); err != nil {
		t.Fatal(err)
	}
	fake := &fakeRoutePusher{}
	mgr := newRouteManager(context.Background(), st, hubConfig{}, fake, nil, nil, nil, nil)
	<-mgr.waitIdle()
	if mgr.Status().Precondition == "" {
		t.Fatal("missing local host must set the precondition")
	}
	if mgr.HandleFailure("a1", llmroute.FailureAuth, "401") {
		t.Fatal("with switching unavailable the shell keeps today's behaviour")
	}
	mgr.RouteUpdated()
	<-mgr.waitIdle()
	if len(fake.recorded()) != 0 {
		t.Fatalf("a preconditioned route pushed %d times", len(fake.recorded()))
	}
}

// 引擎自己报的 reload 错误不是对这把 Key 的判决：节点在探测窗口里恰好又处理
// 了别的下发时会报「provider state changed while checking configuration」，
// 控制器暂不可用是另一例。两者都与 Key 无关——给它冷却会冤枉一把好 Key，
// 还会顺着链切到别家。正确行为是不冷却、把切换记为待应用，下一次重算再推。
// 只有「provider probe failed」才是节点拿这把 Key 真去试过的结论。
func TestRouteManagerEngineSideReloadErrorDoesNotCoolTheKey(t *testing.T) {
	engineRace := errors.New("宿主报告配置错误：provider state changed while checking configuration")
	mgr, _, fake, _ := routeTestSetup(t, []error{engineRace})
	if !mgr.HandleFailure("a1", llmroute.FailureAuth, "401") {
		t.Fatal("HandleFailure not owned although candidates existed")
	}
	<-mgr.waitIdle()
	if mgr.tracker.Open("a2") {
		t.Fatal("an engine-side reload error cooled a good key")
	}
	if status := mgr.Status(); status.PendingKey != "a2" {
		t.Fatalf("the switch must be parked for retry: pending=%q last_error=%q", status.PendingKey, status.LastError)
	}
	if pushes := fake.recorded(); len(pushes) != 1 {
		t.Fatalf("an engine-side error must not walk the chain to another vendor: pushes = %+v", pushes)
	}
	// 重算时引擎恢复了：同一个目标落地。
	mgr.RouteUpdated()
	<-mgr.waitIdle()
	if mgr.CurrentKey() != "a2" {
		t.Fatalf("retry did not land: applied = %q", mgr.CurrentKey())
	}
}

// 换厂商路径的拒绝同样只认探测结论：类型化的探测失败照旧冷却并走下一个
// 候选；引擎侧文本（即使包在 NodeRejection 里）与没有节点错误的纯超时一样，
// 只记待应用，不冤枉候选。
func TestRouteManagerBindingPathRejectionClassification(t *testing.T) {
	probe := &host.NodeRejection{Text: "provider probe failed: API error (401): invalid api key"}
	mgr, _, fake, _ := routeTestSetup(t, []error{probe})
	if !mgr.HandleFailure("a1", llmroute.FailureAuth, "401") {
		t.Fatal("HandleFailure not owned")
	}
	<-mgr.waitIdle()
	pushes := fake.recorded()
	if len(pushes) != 2 || pushes[0].Model.APIKey != "sk-a2" || pushes[1].Model.APIKey != "sk-b1" {
		t.Fatalf("a typed probe rejection must walk the chain: %+v", pushes)
	}
	if !mgr.tracker.Open("a2") {
		t.Fatal("the probe-rejected candidate is not cooling")
	}
	if mgr.CurrentKey() != "b1" {
		t.Fatalf("applied = %q, want b1", mgr.CurrentKey())
	}

	race := &host.NodeRejection{Text: "provider controller is unavailable"}
	mgr, _, fake, _ = routeTestSetup(t, []error{race})
	if !mgr.HandleFailure("a1", llmroute.FailureAuth, "401") {
		t.Fatal("HandleFailure not owned")
	}
	<-mgr.waitIdle()
	if len(fake.recorded()) != 1 {
		t.Fatalf("an engine-side rejection must not walk the chain: %+v", fake.recorded())
	}
	if mgr.tracker.Open("a2") {
		t.Fatal("an engine-side rejection cooled a good key")
	}
	if status := mgr.Status(); status.PendingKey != "a2" {
		t.Fatalf("pending = %q, want a2 parked", status.PendingKey)
	}

	mgr, _, fake, _ = routeTestSetup(t, []error{errors.New("等待宿主应用模型配置超时（10s）：宿主当前绑定 openai/model-a")})
	if !mgr.HandleFailure("a1", llmroute.FailureAuth, "401") {
		t.Fatal("HandleFailure not owned")
	}
	<-mgr.waitIdle()
	if len(fake.recorded()) != 1 || mgr.tracker.Open("a2") || mgr.Status().PendingKey != "a2" {
		t.Fatalf("a timeout without a node error must park, not cool: pushes=%+v cooling=%v", fake.recorded(), mgr.tracker.Open("a2"))
	}
}

// 巡检的迟到拒绝按同一把尺子量：探测失败才对在用号记账并切换；引擎侧文本
// 不是判决，在用号继续用，下一拍照常重算。
func TestRouteManagerLateRejectionRequiresProbeEvidence(t *testing.T) {
	mgr, _, fake, _ := routeTestSetup(t, nil)
	if !mgr.HandleFailure("a1", llmroute.FailureAuth, "401") {
		t.Fatal("HandleFailure not owned")
	}
	<-mgr.waitIdle()
	if mgr.CurrentKey() != "a2" {
		t.Fatalf("setup switch failed: %q", mgr.CurrentKey())
	}
	tick := func() { mgr.Enqueue(func() { mgr.tickOnce() }) }
	fake.mu.Lock()
	fake.nodeErrors = map[string]string{"local": "provider state changed while checking configuration"}
	fake.mu.Unlock()
	tick()
	<-mgr.waitIdle()
	<-mgr.waitIdle()
	if mgr.tracker.Open("a2") {
		t.Fatal("an engine-side late error cooled the key in use")
	}
	if mgr.CurrentKey() != "a2" {
		t.Fatalf("an engine-side late error moved the applied key: %q", mgr.CurrentKey())
	}
	fake.mu.Lock()
	fake.nodeErrors = map[string]string{"local": "provider probe failed: API error (402): insufficient quota"}
	fake.mu.Unlock()
	tick()
	<-mgr.waitIdle()
	<-mgr.waitIdle()
	if !mgr.tracker.Open("a2") {
		t.Fatal("a late probe rejection must cool the key in use")
	}
	if mgr.CurrentKey() != "b1" {
		t.Fatalf("a late probe rejection must switch away: applied = %q", mgr.CurrentKey())
	}
}

// 暂存排在落盘之后。下次启动的配置是从落盘后的文档投影出来的：2026-12-15 之前暂存
// 发生在落盘前，崩溃重启读到的启动文档还是上一把 Key；落盘失败时磁盘上仍是旧连接，
// 此时什么都不暂存，下次启动与磁盘一致。
func TestRouteManagerStagesTheSwitchAfterSavingIt(t *testing.T) {
	mgr, st, fake, _ := routeTestSetup(t, nil)
	if handled := mgr.HandleFailure("a1", llmroute.FailureAuth, "API error (401): invalid key"); !handled {
		t.Fatal("HandleFailure not owned although candidates exist")
	}
	<-mgr.waitIdle()
	staged := fake.stagedKeys()
	if len(staged) != 1 || staged[0] != "sk-a2" {
		t.Fatalf("staged %d times, want exactly once and with sk-a2 already on disk: %v", len(staged), staged)
	}
	if got := st.Effective().APIKey; got != "sk-a2" {
		t.Fatalf("effective key = %q, want sk-a2", got)
	}
}

// 节点拒绝的候选不进下次启动的配置：a2 被拒后暂存的只有被接受的 b1。
func TestRouteManagerNeverStagesARejectedKey(t *testing.T) {
	mgr, _, fake, _ := routeTestSetup(t, []error{quotaRejection()})
	if handled := mgr.HandleFailure("a1", llmroute.FailureQuota, "insufficient quota"); !handled {
		t.Fatal("HandleFailure not owned")
	}
	<-mgr.waitIdle()
	staged := fake.stagedKeys()
	if len(staged) != 1 || staged[0] != "sk-b1" {
		t.Fatalf("staged = %v, want only b1, after it was saved", staged)
	}
	if mgr.CurrentKey() != "b1" {
		t.Fatalf("applied = %q, want b1", mgr.CurrentKey())
	}
}

// 生产适配器的暂存：宿主与 scan 的启动文档、固定的审计文档都从落盘后的设置重新投影，
// 里面是节点刚接受的那把 Key。
func TestRouteAdapterStagesDocumentsNamingTheSavedKey(t *testing.T) {
	st, route := routeTestStore(t)
	dir := filepath.Dir(st.Path())
	adapter := routePushAdapter{h: hubConfig{DataDir: dir, LocalHost: &host.Host{}}, st: st}
	a2, err := route.Project("a2")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Save(settings.File{Model: a2}); err != nil {
		t.Fatal(err)
	}
	if err := adapter.Stage(); err != nil {
		t.Fatal(err)
	}
	configDir := filepath.Join(dir, "host", "config")
	for _, prefix := range []string{"runtime-", "shared-"} {
		newest, body := newestDocument(t, configDir, prefix)
		if !strings.Contains(body, "api_key: sk-a2") {
			t.Fatalf("%s: the newest launch document %s does not name the saved key:\n%s", prefix, newest, body)
		}
	}
	if body, err := os.ReadFile(filepath.Join(configDir, "audit.yaml")); err != nil || !strings.Contains(string(body), "api_key: sk-a2") {
		t.Fatalf("the audit document does not name the saved key: %v\n%s", err, body)
	}
}

// newestDocument returns the most recently written document with the prefix and
// its content.
func newestDocument(t *testing.T, dir, prefix string) (string, string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var newest string
	var newestTime time.Time
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ".yaml") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			t.Fatal(err)
		}
		if newest == "" || info.ModTime().After(newestTime) {
			newest, newestTime = name, info.ModTime()
		}
	}
	if newest == "" {
		t.Fatalf("no %s document under %s", prefix, dir)
	}
	body, err := os.ReadFile(filepath.Join(dir, newest))
	if err != nil {
		t.Fatal(err)
	}
	return newest, string(body)
}
