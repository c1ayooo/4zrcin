// Package executorctl owns the executor fleet ledger: remote machines that run
// a scan node behind a 4zrouter (gost) tunnel. It is deliberately separate from
// internal/executor (the in-process run contract) and internal/node (the AOP
// registry): an executor here is a machine an operator onboards, not a live run
// role. The control plane dials it once over SSH to deploy; after deployment the
// node connects back through the Hub like any other scan node.
//
// Credentials never enter the ledger: they are sealed with the instance-key
// sealer and only opened in memory during a deploy. This file holds the pure
// model and the command builder; the SSH dial and the file store live beside it.
package executorctl

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// OS / Arch / RunMode / Access are closed sets. Invalid values are rejected at
// the API boundary, so the rest of the code never handles "some other mode".
type OS string
type Arch string
type RunMode string
type Access string
type Status string

const (
	OSLinux   OS = "linux"
	OSWindows OS = "windows"
	OSMacOS   OS = "macos"

	ArchAMD64 Arch = "x86_64"
	ArchARM64 Arch = "arm64"

	RunBackground RunMode = "background"
	RunForeground RunMode = "foreground"

	AccessSSH     Access = "ssh"
	AccessCommand Access = "command"
	// AccessLocal marks the built-in executor for the control-plane host itself.
	// It is never admitted through Validate: the entry is synthesised by the API
	// and cannot be registered, deployed or removed like a remote machine.
	AccessLocal Access = "local"

	// LocalID is the reserved id of that built-in entry.
	LocalID = "local"

	StatusPending  Status = "pending"  // 登记但尚未部署
	StatusDeployed Status = "deployed" // 部署命令已成功下发
	StatusOnline   Status = "online"   // 节点已连回 Hub（按 nodes 快照回填）
	StatusFailed   Status = "failed"   // 最近一次部署失败
)

// Credential is the secret half. It is never serialized by the store directly;
// the sealer encodes it explicitly. Same shape as ops.Credential so the
// instance's existing sealer can be reused without a second key.
type Credential struct {
	Password   string `json:"password,omitempty"`
	PrivateKey string `json:"private_key,omitempty"`
	Passphrase string `json:"passphrase,omitempty"`
}

func (c Credential) String() string   { return "executorctl.Credential{redacted}" }
func (c Credential) GoString() string { return "executorctl.Credential{redacted}" }

// Spec is the operator-visible, non-secret configuration of one executor.
type Spec struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	OS       OS      `json:"os"`
	Arch     Arch    `json:"arch"`
	RunMode  RunMode `json:"run_mode"`
	Access   Access  `json:"access"`
	Host     string  `json:"host,omitempty"`
	Port     int     `json:"port,omitempty"`
	Username string  `json:"username,omitempty"`
	Proxy    string  `json:"proxy,omitempty"`
	NodeID   string  `json:"node_id,omitempty"` // scan 节点 id，由执行器 id 派生（NodeIDFor）
	Status   Status  `json:"status"`
	// Local marks the synthesised control-plane host entry. It is a view flag,
	// not stored state: the ledger never contains a "local" record.
	Local     bool   `json:"local,omitempty"`
	LastNote  string `json:"last_note,omitempty"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// Record is the stored form: public spec plus a sealed credential block.
type Record struct {
	Spec   Spec   `json:"spec"`
	Sealed []byte `json:"sealed,omitempty"`
}

// Validate checks the closed sets and the fields each access mode needs. It is
// the single admission gate used by the API before anything is sealed or dialed.
func (s Spec) Validate() error {
	if s.ID == LocalID {
		return errors.New("local 是内置本机执行器，不能重复登记")
	}
	switch s.OS {
	case OSLinux, OSWindows, OSMacOS:
	default:
		return fmt.Errorf("不支持的操作系统 %q", s.OS)
	}
	switch s.Arch {
	case ArchAMD64, ArchARM64:
	default:
		return fmt.Errorf("不支持的处理器架构 %q", s.Arch)
	}
	switch s.RunMode {
	case RunBackground, RunForeground:
	default:
		return fmt.Errorf("不支持的运行方式 %q", s.RunMode)
	}
	switch s.Access {
	case AccessSSH:
		if strings.TrimSpace(s.Host) == "" {
			return errors.New("SSH 接入需要目标主机")
		}
		if s.Port < 1 || s.Port > 65535 {
			return errors.New("SSH 端口必须在 1-65535")
		}
		if strings.TrimSpace(s.Username) == "" {
			return errors.New("SSH 接入需要用户名")
		}
	case AccessCommand:
		// 命令接入在目标机手动执行，服务端不需要主机与凭据。
	default:
		return fmt.Errorf("不支持的接入方式 %q", s.Access)
	}
	return nil
}

// NodeIDFor derives the scan node id an executor reconnects with. Deriving it
// from the executor id keeps preview, first deploy and redeploy on the same hex
// id (--evidence requires hex), and gives the fleet list something stable to
// match the nodes snapshot against. Generating a fresh id per deploy instead
// created a new node every time and left the ledger with no id to match.
func NodeIDFor(executorID string) string {
	sum := sha256.Sum256([]byte("4zrcin-executor\x00" + executorID))
	return hex.EncodeToString(sum[:16])
}

// WithNodeID fills the derived id for records written before the id was part of
// the spec; it never rewrites the file.
func WithNodeID(spec Spec) Spec {
	if spec.NodeID == "" && spec.ID != "" && spec.ID != LocalID {
		spec.NodeID = NodeIDFor(spec.ID)
	}
	return spec
}

// DeployCommandInput carries the non-secret pieces needed to render a deploy
// command. joinCommand is the scan node's Hub-join command reused from the node
// registry; proxy is the target's own egress proxy, if any.
type DeployCommandInput struct {
	OS          OS
	Arch        Arch
	RunMode     RunMode
	Proxy       string
	JoinCommand string
}

// nodeBinDir is where a deploy uploads cyber-scan on the target. The command
// prepends it to PATH; when no upload happened (command access, non-Linux
// target) the directory simply does not exist and PATH keeps looking.
const nodeBinDir = "$HOME/.4z/bin"

// commandForOS returns the shell fragment that runs a command in background or
// foreground for the target OS. Only POSIX targets get the PATH prefix and the
// liveness check; Windows keeps the historical Start-Process line, where the
// operator already supplies a working node binary.
func commandForOS(os OS, run RunMode, command string) string {
	if os == OSWindows {
		if run == RunBackground {
			return `powershell -NoProfile -Command "Start-Process -WindowStyle Hidden -FilePath cmd -ArgumentList '/c ` + command + `'"`
		}
		return command
	}
	if run != RunBackground {
		return command
	}
	// A detached node must not be reported as deployed when it dies on start:
	// keep its pid, give it two seconds, and surface node.log when it is gone.
	return fmt.Sprintf(
		`%s > node.log 2>&1 & pid=$!; sleep 2; if kill -0 "$pid" 2>/dev/null; then echo "节点已启动（pid=$pid）"; else echo "节点在 2 秒内退出，node.log 末尾：" >&2; tail -n 20 node.log >&2; exit 1; fi`,
		command,
	)
}

// TunnelMode reports whether the control plane exposes the Hub's access port
// through a 4zrouter relay. "relay" means the join command names an address the
// target can reach; "direct" means only the control-plane host itself can use
// the loopback address inside it.
func TunnelMode(relayAddr string) string {
	if strings.TrimSpace(relayAddr) == "" {
		return "direct"
	}
	return "relay"
}

// BuildDeployCommand renders the single shell line a deploy runs on the target.
//
// The node is the active side: it dials the Hub, so the deploy opens no listener
// on the target. Reaching the Hub through the relay is the control plane's job
// (the Hub runs 4zrouter remote port forwarding); the target only needs the
// scan binary and, optionally, its own egress proxy.
//
// The command is deterministic for the same input (no timestamps), so the
// dialog preview and the SSH deploy never disagree.
func BuildDeployCommand(in DeployCommandInput) (string, error) {
	switch in.OS {
	case OSLinux, OSWindows, OSMacOS:
	default:
		return "", fmt.Errorf("不支持的操作系统 %q", in.OS)
	}
	switch in.Arch {
	case ArchAMD64, ArchARM64:
	default:
		return "", fmt.Errorf("不支持的处理器架构 %q", in.Arch)
	}
	switch in.RunMode {
	case RunBackground, RunForeground:
	default:
		return "", fmt.Errorf("不支持的运行方式 %q", in.RunMode)
	}
	if strings.TrimSpace(in.JoinCommand) == "" {
		return "", errors.New("缺少 scan 节点接入命令")
	}
	if in.OS == OSWindows {
		return commandForOS(in.OS, in.RunMode, in.JoinCommand), nil
	}
	prefix := fmt.Sprintf("export PATH=%q; ", nodeBinDir+":$PATH")
	if p := strings.TrimSpace(in.Proxy); p != "" {
		prefix += fmt.Sprintf("export HTTPS_PROXY=%q HTTP_PROXY=%q; ", p, p)
	}
	return commandForOS(in.OS, in.RunMode, prefix+in.JoinCommand), nil
}
