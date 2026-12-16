package aopexec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/executor"
)

// 复现：会话环境里的 ZRCIN_BIN 是控制面自己的可执行文件路径。在已部署的远端节点上那个
// 路径不存在，执行者按提示词用 `$ZRCIN_BIN board` 读状态就失败。给了节点上的路径就用它。
func TestToolEnvNamesTheNodeZrcinWhenGiven(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".zrcin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".zrcin", "identity.json"),
		[]byte(`{"api_base":"http://relay:18095","project_id":"p1","intent_id":"in_1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	withBin := toolEnvFor(executor.Request{WorkDir: dir, ToolEnvBin: "/opt/zrcin/bin/zrcin"})
	if withBin["ZRCIN_BIN"] != "/opt/zrcin/bin/zrcin" {
		t.Fatalf("给了节点上的路径却没有用它：%q", withBin["ZRCIN_BIN"])
	}
	if !strings.HasPrefix(withBin["ZRCIN_AGENT"], "http://relay:18095/agent/p1/api") {
		t.Fatalf("控制面地址应当来自案例里的身份：%q", withBin["ZRCIN_AGENT"])
	}
	without := toolEnvFor(executor.Request{WorkDir: dir})
	own, _ := os.Executable()
	if !strings.HasSuffix(without["ZRCIN_BIN"], filepath.Base(own)) {
		t.Fatalf("没给路径时应当是本程序：%q", without["ZRCIN_BIN"])
	}
	// No identity in the case: no environment at all, whatever the bin says.
	if env := toolEnvFor(executor.Request{WorkDir: t.TempDir(), ToolEnvBin: "/opt/zrcin/bin/zrcin"}); env != nil {
		t.Fatalf("没有身份时不该造出环境：%+v", env)
	}
}
