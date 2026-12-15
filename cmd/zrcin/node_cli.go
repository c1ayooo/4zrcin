package main

// 4z product code (no upstream counterpart): the node agent, `zrcin node`.
// It runs on a deployed node and keeps three things going: the scan process
// that joins the Hub, the long poll that brings the control plane's
// commands, and the heartbeat that says the node is there.

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/c1ayooo/4zrcin/internal/nodesync"
)

// JoinFile is what a node is given when it is deployed. The control plane
// writes it (pierdeploy); the node agent reads it and nothing else.
type JoinFile struct {
	// ServerURL is the Hub as this node reaches it, its access token in the
	// userinfo.
	ServerURL string `json:"server_url"`
	// APIURL is the console as this node reaches it.
	APIURL string `json:"api_url"`
	// NodeToken is the node's credential for the node face. It exists here
	// and in the control plane's hash; the file is 0600.
	NodeToken string `json:"node_token"`
	NodeID    string `json:"node_id"`
	NodeName  string `json:"node_name"`
	// Workspace is the control plane's cases root, at the same absolute path
	// here: the brief names case paths, so they have to resolve.
	Workspace string `json:"workspace"`
	// RulesDir is this node's copy of the rule library, handed to the scan as
	// CYBER_RULES_DIR. Empty places it under the agent's state directory.
	RulesDir string `json:"rules_dir,omitempty"`
}

func readJoin(path string) (JoinFile, error) {
	var j JoinFile
	data, err := os.ReadFile(path)
	if err != nil {
		return j, fmt.Errorf("读取接入文件 %s：%w", path, err)
	}
	if err := json.Unmarshal(data, &j); err != nil {
		return j, fmt.Errorf("接入文件 %s 无法解析：%w", path, err)
	}
	switch {
	case strings.TrimSpace(j.ServerURL) == "":
		return j, errors.New("接入文件缺少 server_url")
	case strings.TrimSpace(j.APIURL) == "":
		return j, errors.New("接入文件缺少 api_url")
	case strings.TrimSpace(j.NodeToken) == "":
		return j, errors.New("接入文件缺少 node_token")
	case strings.TrimSpace(j.NodeID) == "":
		return j, errors.New("接入文件缺少 node_id")
	case !filepath.IsAbs(j.Workspace) || filepath.Clean(j.Workspace) != j.Workspace:
		return j, fmt.Errorf("接入文件里的工作目录 %q 无效：需要规范化的绝对路径", j.Workspace)
	}
	if j.RulesDir != "" && (!filepath.IsAbs(j.RulesDir) || filepath.Clean(j.RulesDir) != j.RulesDir) {
		return j, fmt.Errorf("接入文件里的规则目录 %q 无效：需要规范化的绝对路径", j.RulesDir)
	}
	for _, s := range []string{j.NodeID, j.NodeName} {
		if strings.ContainsAny(s, " \t\n/\\'\"") {
			return j, fmt.Errorf("节点标识 %q 含有不能用的字符", s)
		}
	}
	return j, nil
}

// maybeNodeCLI takes over when the first arg is `node`. It runs the node
// agent until it is stopped and returns true.
func maybeNodeCLI(args []string) bool {
	if len(args) < 1 || args[0] != "node" {
		return false
	}
	if len(args) < 2 || args[1] != "run" {
		fmt.Fprintln(os.Stderr, "error=invalid_args zrcin node 的子命令只有 run")
		os.Exit(2)
	}
	fs := flag.NewFlagSet("node run", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	join := fs.String("join", "", "接入文件（部署时下发，0600）")
	scan := fs.String("scan", "", "cyber-scan 可执行文件（默认 zrcin 同目录，或环境变量 CYBER_SCAN_BIN）")
	if err := fs.Parse(args[2:]); err != nil {
		os.Exit(2)
	}
	if strings.TrimSpace(*join) == "" {
		fmt.Fprintln(os.Stderr, "error=invalid_args zrcin node run 需要 --join <接入文件>")
		os.Exit(2)
	}
	j, err := readJoin(*join)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error=invalid_join", err)
		os.Exit(2)
	}
	scanBin, err := resolveScan(*scan)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error=no_scan", err)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := runNode(ctx, j, scanBin, filepath.Dir(strings.TrimSpace(*join)), log.Printf); err != nil {
		log.Printf("node: 退出：%v", err)
		os.Exit(1)
	}
	return true
}

func resolveScan(flag string) (string, error) {
	if p := strings.TrimSpace(flag); p != "" {
		return p, lookExecutable(p)
	}
	if p := strings.TrimSpace(os.Getenv("CYBER_SCAN_BIN")); p != "" {
		return p, lookExecutable(p)
	}
	if exe, err := os.Executable(); err == nil {
		if beside := filepath.Join(filepath.Dir(exe), "cyber-scan"+exeSuffix()); executable(beside) {
			return beside, nil
		}
	}
	if p, err := exec.LookPath("cyber-scan"); err == nil {
		return p, nil
	}
	return "", errors.New("找不到 cyber-scan：放到 zrcin 同目录或 PATH，或用 --scan 指定")
}

func lookExecutable(p string) error {
	if !executable(p) {
		return fmt.Errorf("cyber-scan %s 不可执行", p)
	}
	return nil
}

func executable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
}

const (
	nodeHeartbeat = 20 * time.Second
	nodePollWait  = 25 * time.Second
	scanBackoff   = 5 * time.Second
)

// runNode is the node agent's main loop: the scan process, the command poll
// and the heartbeat run until ctx ends. It returns when they are all down.
func runNode(ctx context.Context, j JoinFile, scanBin, stateDir string, logf func(string, ...any)) error {
	if err := os.MkdirAll(j.Workspace, 0o755); err != nil {
		return fmt.Errorf("创建工作目录 %s：%w", j.Workspace, err)
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	if j.RulesDir == "" {
		j.RulesDir = filepath.Join(stateDir, "rules")
	}
	// The scan's own document; its provider comes from the Hub, so the file
	// starts empty, as the control plane's local scan does.
	if err := os.WriteFile(filepath.Join(stateDir, "node.yaml"), nil, 0o600); err != nil {
		return err
	}
	client := &nodesync.Client{Base: j.APIURL, Token: j.NodeToken}
	agent := nodesync.NewAgent(client, logf)
	agent.RulesDir = j.RulesDir

	scanDone := make(chan struct{})
	scanCtx, stopScan := context.WithCancel(ctx)
	go superviseScan(scanCtx, j, scanBin, stateDir, logf, scanDone)

	pollDone := make(chan struct{})
	go func() {
		defer close(pollDone)
		commandLoop(ctx, client, agent, logf)
	}()
	beatDone := make(chan struct{})
	go func() {
		defer close(beatDone)
		heartbeatLoop(ctx, client, j, scanCtx, logf)
	}()

	<-ctx.Done()
	stopScan()
	<-scanDone
	<-pollDone
	<-beatDone
	return nil
}

// superviseScan keeps the scan process up. It is started in the workspace,
// which is the root its file tools are confined to, and restarted when it
// exits, as the control plane does for its own.
func superviseScan(ctx context.Context, j JoinFile, scanBin, stateDir string, logf func(string, ...any), done chan<- struct{}) {
	defer close(done)
	args := []string{"agent", "--transport", "web", "--server-url", j.ServerURL,
		"--node-id", j.NodeID, "--node-name", j.NodeName, "--observe", "http", "--timeout", "0",
		"--config", filepath.Join(stateDir, "node.yaml")}
	for ctx.Err() == nil {
		cmd := exec.CommandContext(ctx, scanBin, args...)
		cmd.Dir = j.Workspace
		cmd.Env = append(os.Environ(), "CYBER_RULES_DIR="+j.RulesDir)
		cmd.Stdout, cmd.Stderr = nodeLogWriter{logf}, nodeLogWriter{logf}
		if err := cmd.Start(); err != nil {
			logf("node: scan 启动失败（%v），%s 后重试", err, scanBackoff)
		} else {
			logf("node: scan 已启动（节点 %s，工作目录 %s）", j.NodeID, j.Workspace)
			err := cmd.Wait()
			if ctx.Err() != nil {
				return
			}
			logf("node: scan 退出（%v），%s 后重启", err, scanBackoff)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(scanBackoff):
		}
	}
}

// commandLoop takes the control plane's commands and answers them until ctx
// ends. A refused or failed poll is logged and retried; the node does not
// stop because the console was unreachable for a moment.
func commandLoop(ctx context.Context, client *nodesync.Client, agent *nodesync.Agent, logf func(string, ...any)) {
	for ctx.Err() == nil {
		cmd, ok, err := client.Next(ctx, nodePollWait)
		if err != nil {
			if ctx.Err() == nil {
				logf("node: 取命令：%v", err)
				select {
				case <-ctx.Done():
					return
				case <-time.After(2 * time.Second):
				}
			}
			continue
		}
		if !ok {
			continue
		}
		ack := agent.Handle(ctx, cmd)
		if !ack.OK {
			logf("node: %s %s 没有完成：%s", cmd.Kind, filepath.Base(cmd.Case), ack.Error)
		}
		if err := client.Ack(ctx, ack); err != nil && ctx.Err() == nil {
			logf("node: 回执 %s：%v", cmd.Kind, err)
		}
	}
}

// heartbeatLoop tells the control plane the node is there and what it is.
func heartbeatLoop(ctx context.Context, client *nodesync.Client, j JoinFile, scanCtx context.Context, logf func(string, ...any)) {
	bin, _ := os.Executable()
	hb := nodesync.Heartbeat{
		Version: buildVersion, Bin: bin, OS: runtime.GOOS, Arch: runtime.GOARCH, Workspace: j.Workspace,
	}
	beat := func() {
		hb.ScanRunning = scanCtx.Err() == nil
		hb.RulesRevision = nodesync.RulesRevision(j.RulesDir)
		hctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		err := client.Heartbeat(hctx, hb)
		cancel()
		if err != nil && ctx.Err() == nil {
			logf("node: 心跳：%v", err)
		}
	}
	beat()
	t := time.NewTicker(nodeHeartbeat)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			beat()
		}
	}
}

// nodeLogWriter prefixes the scan's output, one line at a time.
type nodeLogWriter struct{ logf func(string, ...any) }

func (w nodeLogWriter) Write(p []byte) (int, error) {
	for _, line := range strings.Split(strings.TrimRight(string(p), "\n"), "\n") {
		if strings.TrimSpace(line) != "" {
			w.logf("scan: %s", line)
		}
	}
	return len(p), nil
}

// exeSuffix is what an executable is called on this platform.
func exeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}
