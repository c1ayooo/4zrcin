package executorctl

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/c1ayooo/4zops/ops"
	"github.com/c1ayooo/4zrcin/internal/opsledger"
)

// 复现：执行器命令生成与台账必须稳定、凭据不落明文。
// 失败原因：手工拼命令时平台占位符、TLS/代理、后台符号容易随渲染漂移，导致
// 同一份配置两次预览不同；SSH 凭据一旦写进 JSON 就会随台账泄露。

func sshSpec(id string) Spec {
	return Spec{
		ID: id, Name: id, OS: OSLinux, Arch: ArchAMD64, RunMode: RunBackground,
		Access: AccessSSH, Host: "10.0.0.5", Port: 22, Username: "root", Status: StatusPending,
	}
}

func TestSpecValidate(t *testing.T) {
	if err := sshSpec("x").Validate(); err != nil {
		t.Fatalf("合法 SSH 规格被拒：%v", err)
	}
	bad := sshSpec("x")
	bad.OS = "solaris"
	if err := bad.Validate(); err == nil {
		t.Fatal("非法 OS 未被拒绝")
	}
	cmd := Spec{OS: OSLinux, Arch: ArchAMD64, RunMode: RunBackground, Access: AccessCommand}
	if err := cmd.Validate(); err != nil {
		t.Fatalf("合法命令接入被拒：%v", err)
	}
	noHost := sshSpec("x")
	noHost.Host = ""
	if err := noHost.Validate(); err == nil {
		t.Fatal("SSH 缺主机未被拒绝")
	}
}

// 复现：部署只下发接入命令时，目标机没有 cyber-scan 也会"成功"——后台符号
// 吞掉了 command not found，台账照样写 deployed（2026-12-12 实测首尔机器）。
// 现在命令先补 PATH（上传目录），再给进程 2 秒存活检查，死了就把 node.log
// 末尾当失败返回。中继在 Hub 侧，目标机不再下载 4zrouter。
func TestBuildDeployCommandUsesUploadedNodeAndChecksLiveness(t *testing.T) {
	in := DeployCommandInput{
		OS: OSLinux, Arch: ArchAMD64, RunMode: RunBackground,
		JoinCommand: "cyber-scan agent --token abc",
	}
	a, err := BuildDeployCommand(in)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := BuildDeployCommand(in)
	if a != b {
		t.Fatalf("同一输入两次命令不同：\n%s\n%s", a, b)
	}
	if !strings.HasPrefix(a, `export PATH="$HOME/.4z/bin:$PATH"; cyber-scan agent`) {
		t.Fatalf("未把上传目录放进 PATH：%s", a)
	}
	if !strings.Contains(a, `2>&1 & pid=$!; sleep 2; if kill -0 "$pid"`) {
		t.Fatalf("后台启动没有存活检查：%s", a)
	}
	if !strings.Contains(a, "tail -n 20 node.log") {
		t.Fatalf("启动失败没有回传日志：%s", a)
	}
	if strings.Contains(a, "4zrouter") || strings.Contains(a, "curl") || strings.Contains(a, "18080") {
		t.Fatalf("目标机不再安装中继：%s", a)
	}
	if got := TunnelMode(""); got != "direct" {
		t.Fatalf("TunnelMode(空) = %q", got)
	}
	if got := TunnelMode("relay.example.com:8443"); got != "relay" {
		t.Fatalf("TunnelMode(有地址) = %q", got)
	}
}

func TestBuildDeployCommandProxyAndForeground(t *testing.T) {
	in := DeployCommandInput{
		OS: OSLinux, Arch: ArchAMD64, RunMode: RunBackground,
		JoinCommand: "cyber-scan agent --token abc", Proxy: "http://10.0.0.1:8080",
	}
	out, err := BuildDeployCommand(in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `export HTTPS_PROXY="http://10.0.0.1:8080" HTTP_PROXY="http://10.0.0.1:8080"`) {
		t.Fatalf("出站代理未生效：%s", out)
	}
	in.RunMode = RunForeground
	fg, err := BuildDeployCommand(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(fg, "kill -0") || strings.Contains(fg, "node.log") {
		t.Fatalf("前台运行不该套后台存活检查：%s", fg)
	}
	in.OS = OSWindows
	in.RunMode = RunBackground
	win, err := BuildDeployCommand(in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(win, "Start-Process") {
		t.Fatalf("Windows 后台未用 Start-Process：%s", win)
	}
	if strings.Contains(win, "kill -0") || strings.Contains(win, "$HOME") {
		t.Fatalf("Windows 命令混入 POSIX 片段：%s", win)
	}
}

func TestBuildDeployCommandRejectsInvalidInput(t *testing.T) {
	base := DeployCommandInput{OS: OSLinux, Arch: ArchAMD64, RunMode: RunBackground, JoinCommand: "cyber-scan agent"}
	for name, mutate := range map[string]func(*DeployCommandInput){
		"os":    func(in *DeployCommandInput) { in.OS = "plan9" },
		"arch":  func(in *DeployCommandInput) { in.Arch = "mips" },
		"mode":  func(in *DeployCommandInput) { in.RunMode = "once" },
		"empty": func(in *DeployCommandInput) { in.JoinCommand = "  " },
	} {
		in := base
		mutate(&in)
		if _, err := BuildDeployCommand(in); err == nil {
			t.Fatalf("%s 非法输入未被拒绝", name)
		}
	}
}

// 复现：部署命令里的节点 id 每次随机生成且不落账，重部署会换 id，执行器
// 列表也就无从按节点快照回填在线（2026-12-12 实测首尔机器）。id 改为由执行器
// id 派生并写入台账：预览、首次部署、重部署同一个节点。
func TestStoreDerivesStableHexNodeID(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "executors.json"), opsledger.NewWebShellSealer([]byte("k")))
	spec, err := store.Add(sshSpec("seoul1"), Credential{Password: "p"})
	if err != nil {
		t.Fatal(err)
	}
	if spec.NodeID != NodeIDFor("seoul1") {
		t.Fatalf("节点 id 不是由执行器 id 派生：%q", spec.NodeID)
	}
	if len(spec.NodeID) != 32 || strings.Trim(spec.NodeID, "0123456789abcdef") != "" {
		t.Fatalf("节点 id 必须是 32 位十六进制（--evidence 要求）：%q", spec.NodeID)
	}
	got, _, err := store.Get("seoul1")
	if err != nil || got.NodeID != spec.NodeID {
		t.Fatalf("回读的节点 id 不稳定：%q %v", got.NodeID, err)
	}
}

func TestStoreSealsCredentialAndRoundTrips(t *testing.T) {
	sealer := opsledger.NewWebShellSealer([]byte("instance-secret"))
	store := NewStore(filepath.Join(t.TempDir(), "executors.json"), sealer)
	spec := sshSpec("e1")
	cred := Credential{Password: "s3cret"}
	if _, err := store.Add(spec, cred); err != nil {
		t.Fatal(err)
	}
	// 明文凭据不得写进文件。
	raw, err := os.ReadFile(store.path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "s3cret") {
		t.Fatal("台账里出现明文密码")
	}
	gotSpec, gotCred, err := store.Get("e1")
	if err != nil {
		t.Fatal(err)
	}
	if gotSpec.ID != "e1" || gotCred.Password != "s3cret" {
		t.Fatalf("回读失败：%+v %+v", gotSpec, gotCred)
	}
	list, _ := store.List()
	if len(list) != 1 {
		t.Fatalf("列表数量 %d", len(list))
	}
}

func TestStoreDuplicateAndRemove(t *testing.T) {
	sealer := opsledger.NewWebShellSealer([]byte("k"))
	store := NewStore(filepath.Join(t.TempDir(), "executors.json"), sealer)
	spec := Spec{OS: OSLinux, Arch: ArchAMD64, RunMode: RunForeground, Access: AccessCommand, ID: "c1", Name: "c1"}
	if _, err := store.Add(spec, Credential{}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Add(spec, Credential{}); err == nil {
		t.Fatal("重复 id 未被拒绝")
	}
	if err := store.UpdateNote("c1", StatusDeployed, "ok"); err != nil {
		t.Fatal(err)
	}
	got, _, _ := store.Get("c1")
	if got.Status != StatusDeployed || got.LastNote != "ok" {
		t.Fatalf("状态回写失败：%+v", got)
	}
	if err := store.Remove("c1"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Get("c1"); err == nil {
		t.Fatal("删除后仍能取到")
	}
}

func TestStoreWithoutSealerRefusesSSH(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "executors.json"), nil)
	if _, err := store.Add(sshSpec("x"), Credential{Password: "p"}); err == nil {
		t.Fatal("无封存器却接受了 SSH 凭据")
	}
}

// fakeDeployer 让 API 层可以测试部署编排而不真的拨号。
type fakeDeployer struct {
	called      int
	lastNodeBin string
	out         string
	err         error
}

func (f *fakeDeployer) Deploy(_ context.Context, _ Spec, _ Credential, req DeployRequest) (string, error) {
	f.called++
	f.lastNodeBin = req.NodeBin
	return f.out, f.err
}

func TestFakeDeployerContract(t *testing.T) {
	f := &fakeDeployer{out: "ok"}
	var d Deployer = f
	out, err := d.Deploy(context.Background(), Spec{}, Credential{}, DeployRequest{Command: "cmd", NodeBin: "/bin/cyber-scan"})
	if err != nil || out != "ok" || f.called != 1 || f.lastNodeBin != "/bin/cyber-scan" {
		t.Fatalf("部署器契约不符：%q %v %d %q", out, err, f.called, f.lastNodeBin)
	}
	f.err = errors.New("boom")
	if _, err := d.Deploy(context.Background(), Spec{}, Credential{}, DeployRequest{Command: "cmd"}); err == nil {
		t.Fatal("部署错误未透传")
	}
}

var _ ops.Sealer = opsledger.NewWebShellSealer(nil)
