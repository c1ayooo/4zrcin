package opsprobe

// One-time task tickets shared by the request/response runner and the SSH
// terminal bridge. The file is 0600 in the case directory; the node executor
// deletes it before using the credential.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// WriteTicket writes one JSON ticket and returns its path plus a cleanup
// function. The caller keeps cleanup deferred until the node has accepted the
// ticket; a node that consumed it already makes cleanup a no-op.
func WriteTicket(caseRoot string, task any) (string, func(), error) {
	dir := filepath.Join(caseRoot, ".ops", "tasks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", func() {}, fmt.Errorf("创建任务目录失败：%w", err)
	}
	file, err := os.CreateTemp(dir, "task-*.json")
	if err != nil {
		return "", func() {}, fmt.Errorf("写入任务票据失败：%w", err)
	}
	path := file.Name()
	cleanup := func() { _ = os.Remove(path) }
	raw, err := json.Marshal(task)
	if err != nil {
		_ = file.Close()
		cleanup()
		return "", func() {}, fmt.Errorf("任务无法编码：%w", err)
	}
	if _, err := file.Write(raw); err != nil {
		_ = file.Close()
		cleanup()
		return "", func() {}, fmt.Errorf("写入任务票据失败：%w", err)
	}
	if err := file.Close(); err != nil {
		cleanup()
		return "", func() {}, fmt.Errorf("写入任务票据失败：%w", err)
	}
	return path, cleanup, nil
}
