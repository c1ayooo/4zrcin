package rules

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// PendingFile is one generated file a remote node returned in Reply.pending.
// The path is relative to the library directory and must name a <kind>/gen/
// file; a source sidecar travels as its own entry.
type PendingFile struct {
	Path string
	Data []byte
}

// LandConflict names one pending path that was not landed.
type LandConflict struct {
	Path   string
	Reason string
}

// LandResult is what one pending landing changed.
type LandResult struct {
	Landed    []string
	Conflicts []LandConflict
}

type landGroup struct {
	rulePath string
	ruleData []byte
	sidePath string
	sideData []byte
	sideOnly bool
}

// LandGenerated writes a remote node's pending generated files into the
// instance library. The control plane stays the source of truth:
//
//   - a file the operator has changed or deleted since the snapshot taken at
//     sync time is a conflict and keeps the operator's version;
//   - a file another node already landed (its sidecar names a different node)
//     is a conflict, so two remote executioners cannot silently overwrite
//     each other;
//   - otherwise the remote bytes land, the sidecar's generated_by.node is set
//     to the returning node, and any tombstone for the path is cleared.
//
// Landed files invalidate the library and run the change callback once, which
// is the same path every console write uses to push the new snapshot to the
// other online nodes.
func (s *Store) LandGenerated(nodeID string, files []PendingFile, base map[string]string) (LandResult, error) {
	var result LandResult
	if s.Dir == "" {
		return result, ErrNotConfigured
	}
	byPath := map[string][]byte{}
	for _, file := range files {
		path, err := cleanGeneratedPath(file.Path)
		if err != nil {
			result.Conflicts = append(result.Conflicts, LandConflict{Path: file.Path, Reason: err.Error()})
			continue
		}
		if previous, exists := byPath[path]; exists && !bytes.Equal(previous, file.Data) {
			result.Conflicts = append(result.Conflicts, LandConflict{Path: path, Reason: "同一批回传里该路径出现两份不同内容"})
			continue
		}
		byPath[path] = file.Data
	}
	if len(byPath) == 0 {
		return result, nil
	}

	groups := map[string]*landGroup{}
	for path, data := range byPath {
		if strings.HasSuffix(path, sidecarSuffix) {
			if _, attached := byPath[strings.TrimSuffix(path, sidecarSuffix)]; attached {
				continue
			}
			groups[path] = &landGroup{sidePath: path, sideData: data, sideOnly: true}
			continue
		}
		group := &landGroup{rulePath: path, ruleData: data}
		if side, ok := byPath[path+sidecarSuffix]; ok {
			group.sidePath, group.sideData = path+sidecarSuffix, side
		}
		groups[path] = group
	}
	keys := make([]string, 0, len(groups))
	for key := range groups {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	for _, key := range keys {
		group := groups[key]
		if group.rulePath != "" {
			if reason := s.pendingRefusal(group.rulePath, nodeID, base); reason != "" {
				result.Conflicts = append(result.Conflicts, LandConflict{Path: group.rulePath, Reason: reason})
				if group.sidePath != "" {
					result.Conflicts = append(result.Conflicts, LandConflict{Path: group.sidePath, Reason: reason})
				}
				continue
			}
		}
		if group.sidePath != "" {
			if reason := s.pendingRefusal(group.sidePath, nodeID, base); reason != "" {
				result.Conflicts = append(result.Conflicts, LandConflict{Path: group.sidePath, Reason: reason})
				if group.rulePath != "" {
					result.Conflicts = append(result.Conflicts, LandConflict{Path: group.rulePath, Reason: "来源 sidecar 冲突：" + reason})
				}
				continue
			}
		}
		sideData := group.sideData
		sidePath := group.sidePath
		if sidePath != "" {
			updated, err := sidecarWithNode(sideData, nodeID)
			if err != nil {
				result.Conflicts = append(result.Conflicts,
					LandConflict{Path: sidePath, Reason: err.Error()},
					LandConflict{Path: group.rulePath, Reason: "来源 sidecar 无法解析"})
				continue
			}
			sideData = updated
		} else if group.rulePath != "" && nodeID != "" {
			// No sidecar came back: record who returned the rule so a second
			// node's rewrite of the same path is a visible conflict.
			if _, err := os.Stat(s.fullPath(group.rulePath + sidecarSuffix)); errors.Is(err, os.ErrNotExist) {
				sidePath = group.rulePath + sidecarSuffix
				sideData = sidecarBytes(map[string]any{"node": nodeID})
			}
		}
		if group.rulePath != "" {
			if err := s.landOne(group.rulePath, group.ruleData); err != nil {
				return result, err
			}
			result.Landed = append(result.Landed, group.rulePath)
		}
		if sidePath != "" {
			if err := s.landOne(sidePath, sideData); err != nil {
				return result, err
			}
			result.Landed = append(result.Landed, sidePath)
		}
	}
	if len(result.Landed) > 0 {
		s.invalidate()
		s.changed()
	}
	return result, nil
}

// pendingRefusal explains why a pending path may not overwrite the library.
// empty means it may.
func (s *Store) pendingRefusal(path, nodeID string, base map[string]string) string {
	current, exists, err := revisionOf(s.fullPath(path))
	if err != nil {
		return err.Error()
	}
	baseRevision, known := base[path]
	if exists {
		if !known || current != baseRevision {
			return "控制面版本在同步之后被修改过，以控制面为准"
		}
		// A generated rule another node returned stays that node's until an
		// operator acts; the same node may update its own entry again.
		if !strings.HasSuffix(path, sidecarSuffix) && nodeID != "" {
			if owner := s.sidecarNode(path); owner != "" && owner != nodeID {
				return "这条生成规则已由节点 " + owner + " 回传过"
			}
		}
		return ""
	}
	if known {
		return "控制面版本在同步之后被删除，以控制面为准"
	}
	return ""
}

// sidecarNode reads the generated_by.node of a path's source sidecar; empty
// when the sidecar is absent or carries no node.
func (s *Store) sidecarNode(path string) string {
	data, err := os.ReadFile(s.fullPath(path + sidecarSuffix))
	if err != nil {
		return ""
	}
	var sidecar struct {
		Node string `json:"node"`
	}
	if json.Unmarshal(data, &sidecar) != nil {
		return ""
	}
	return sidecar.Node
}

func pendingModTime(path string) (time.Time, error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	return info.ModTime(), nil
}

func (s *Store) landOne(path string, data []byte) error {
	full := s.fullPath(path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	prev, err := pendingModTime(full)
	if err != nil {
		return err
	}
	if err := writeFileAtomic(full, data); err != nil {
		return err
	}
	moveForward(full, prev)
	if err := s.clearTombstone(path); err != nil {
		return fmt.Errorf("已写入 %s，但清理删除墓碑失败：%w", path, err)
	}
	return nil
}

// sidecarWithNode forces generated_by.node to the returning node, keeping the
// other provenance fields the node sent.
func sidecarWithNode(data []byte, nodeID string) ([]byte, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return sidecarBytes(map[string]any{"node": nodeID}), nil
	}
	var value map[string]any
	if err := json.Unmarshal(data, &value); err != nil {
		return nil, fmt.Errorf("来源 sidecar 不是 JSON：%w", err)
	}
	if value == nil {
		value = map[string]any{}
	}
	if nodeID != "" {
		value["node"] = nodeID
	}
	return sidecarBytes(value), nil
}

func sidecarBytes(value map[string]any) []byte {
	data, _ := json.Marshal(value)
	return append(data, '\n')
}

// cleanGeneratedPath accepts one <kind>/gen/ path, including source sidecars.
// Operator paths are not a node's to land.
func cleanGeneratedPath(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" || !filepath.IsLocal(filepath.FromSlash(path)) {
		return "", errors.New("路径无效：必须是规则目录内的相对路径")
	}
	slash := filepath.ToSlash(filepath.FromSlash(path))
	cleaned := filepath.ToSlash(filepath.Clean(filepath.FromSlash(path)))
	if slash != cleaned {
		return "", errors.New("路径里有冗余的分隔符或 . 段")
	}
	if !generatedPath(cleaned) {
		return "", errors.New("只有 <种类>/gen/ 下的生成文件可以回传")
	}
	if _, ok := kindSpecOf(cleaned); !ok {
		return "", errors.New("路径必须以规则种类目录开头")
	}
	// The control plane is the validator: a node must not land a kind the
	// library does not take, even if that node's own command would refuse it.
	if err := perCallPath(cleaned); err != nil {
		return "", err
	}
	return cleaned, nil
}
