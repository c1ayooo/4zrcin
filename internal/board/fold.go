package board

// fold.go —— 续轮只给变化（工单 11，产品自有文件）。
//
// 指挥官是跨轮次的长会话：每轮输入里新增的内容会被本会话之后每次请求重复带上
// （实测 board 占每轮输入的 52%，相邻两轮 91% 的行逐字相同）。会话没丢记忆的
// 普通续轮，board 只给相对上一轮新增或有变化的行，逐字相同的行折叠进
// Unchanged.Rows；其余轮次（新会话、计划内换会话、压缩后、重启后）给完整 board。
//
// 「相同」= 这一行的提示词投影 JSON 去掉实时字段与时钟派生字段后，与上一轮提示词
// 里同一键的那一行逐字相同，用哈希比较；折叠行把哈希向后带，只要一直没变就一直
// 是「已给过」。缺席的含义由 Unchanged.Note 这句固定规则随数据带走。折叠只发生
// 在提示词副本上：GET /api/board、控制台、执行者的投影与决策摘要（Digest）都不
// 经过这里。

import (
	"bytes"
	"encoding/json"
	"hash/fnv"
)

// PromptUnchanged 是提示词副本上折叠行的载体。Note 是那句固定规则；Rows 是
// 列表名 → 折叠行（键、标题、非零实时字段），行内键按 encoding/json 字典序。
type PromptUnchanged struct {
	Note string                       `json:"note"`
	Rows map[string][]json.RawMessage `json:"rows"`
}

// unchangedNote 是随数据走的固定规则：折叠行是什么、本轮列表是什么、缺席是什么。
const unchangedNote = "上一轮已逐字给过的行折叠在 unchanged.rows（行只带键、标题与实时字段）；本轮 board 的列表只列新增或有变化的行。某个列表在本轮 board 和这里的 rows 里都没有的行，就是已经离开该列表（换状态或滚出有界窗口）。"

// Shown 是折叠的比较基线：committed 是上一个正常结束轮次的「列表名 → 键 → 稳定
// 部分哈希」，staging 是本轮 Fold 记下的同一张表，正常结束才提交。归指挥官的
// 运行器所有，只在轮次 goroutine 上访问。零值可用：没有基线就不折叠。
type Shown struct {
	committed map[string]map[string]uint64
	staging   map[string]map[string]uint64
}

// Reset 清空已提交与暂存（计划内换会话、harness 压缩时调用）：新会话没见过旧
// 基线里的行，不清就是把没给过当成给过。之后的下一轮给完整 board 并重新建立
// 基线；它若在压缩分支里晚于同一轮的 Commit 被调用，也只是把刚提交的那份清掉，
// 所以两处的先后顺序不敏感。
func (s *Shown) Reset() {
	if s == nil {
		return
	}
	s.committed, s.staging = nil, nil
}

// Commit 在上一轮正常结束时把暂存变已提交；暂存为空（本轮没走过 Fold，或刚被
// Reset 清掉）则不动已提交基线。
func (s *Shown) Commit() {
	if s == nil {
		return
	}
	if len(s.staging) == 0 {
		return
	}
	s.committed = s.staging
	s.staging = nil
}

// Rollback 丢弃本轮暂存：提示词可能根本没到模型手里，下一轮仍按上一个确实看到
// 的 board 比较。
func (s *Shown) Rollback() {
	if s == nil {
		return
	}
	s.staging = nil
}

// foldList 是折叠契约的一行：列表的 JSON 名、键字段、实时字段（JSON 名）。
// 实时字段不进稳定性比较，但会带进折叠行；不在表里的列表一律全文。
type foldList struct {
	name string
	key  string
	live []string
}

// clockDerivedField 是时钟派生的字段名：前提标注里的 age_seconds（现在减去观察
// 时间）。它出现在哪一层都不参与「相同」的比较，也不进折叠行——每轮都变的量进
// 比较，带前提标注的待派发行就永远折叠不了；进折叠行又等于每轮重发。需要年龄时
// 按事实的观察时间自己算。
const clockDerivedField = "age_seconds"

// stripClockDerived 就地去掉刚解码出来的行里任何深度的时钟派生字段。入参是
// 本轮 Decode 得到的新树，不与任何人共享。
func stripClockDerived(v any) {
	switch x := v.(type) {
	case map[string]any:
		delete(x, clockDerivedField)
		for _, item := range x {
			stripClockDerived(item)
		}
	case []any:
		for _, item := range x {
			stripClockDerived(item)
		}
	}
}

// stableHash 是一行「稳定部分」的哈希：整行 JSON 去掉实时字段与时钟派生字段后
// 按键的字典序重新编码。内容相同则哈希相同；编码失败返回 0，调用方把 0 当作
// 「这一行不折叠」。
func stableHash(obj map[string]any) uint64 {
	stripClockDerived(obj)
	raw, err := json.Marshal(obj)
	if err != nil {
		return 0
	}
	h := fnv.New64a()
	h.Write(raw)
	return h.Sum64()
}

// foldRows 处理一个可折叠列表：算每行的键与稳定部分哈希并记进暂存；baseline
// 非空且同键同哈希时给出折叠行（键 + 标题[类型里有标题的话] + 在场的实时字段），
// 否则照常全文。返回（保留的行、折叠行）。重复键说明这个列表的键不可靠，整表
// 退回全文且不进暂存；键为空的行没法跨轮对应，照常全文也从不进暂存。
func foldRows[T any](spec foldList, rows []T, baseline map[string]uint64, staging map[string]map[string]uint64) ([]T, []json.RawMessage) {
	if len(rows) == 0 {
		return rows, nil
	}
	list := make(map[string]uint64, len(rows))
	var folded []json.RawMessage
	// 新建切片：传入视图可能与控制台共享底层数组，不得就地重排。
	kept := make([]T, 0, len(rows))
	for i := range rows {
		raw, err := json.Marshal(rows[i])
		if err != nil {
			kept = append(kept, rows[i])
			continue
		}
		// 同一份行 JSON 解两遍：原始片段用来拼折叠行（实时字段保留原文，不被重新
		// 编码走样）；通用树用来算哈希，UseNumber 让数值保留原文。
		var parts map[string]json.RawMessage
		if err := json.Unmarshal(raw, &parts); err != nil {
			kept = append(kept, rows[i])
			continue
		}
		var key string
		if err := json.Unmarshal(parts[spec.key], &key); err != nil || key == "" {
			kept = append(kept, rows[i])
			continue
		}
		if _, dup := list[key]; dup {
			return rows, nil
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var tree any
		if err := dec.Decode(&tree); err != nil {
			kept = append(kept, rows[i])
			continue
		}
		obj, ok := tree.(map[string]any)
		if !ok {
			kept = append(kept, rows[i])
			continue
		}
		// 折叠行从原始片段里取：键、标题（在场的才带）、实时字段（在场的才带——
		// 带 omitempty 的类型缺席即零）。顶层的 marshal 键序即字典序。
		row := map[string]json.RawMessage{spec.key: parts[spec.key]}
		if title, ok := parts["title"]; ok {
			row["title"] = title
		}
		for _, f := range spec.live {
			if v, ok := parts[f]; ok {
				row[f] = v
			}
			delete(obj, f)
		}
		hash := stableHash(obj)
		if hash == 0 {
			kept = append(kept, rows[i])
			continue
		}
		list[key] = hash
		if baseline != nil && baseline[key] == hash {
			if fr, err := json.Marshal(row); err == nil {
				folded = append(folded, fr)
				continue
			}
		}
		kept = append(kept, rows[i])
	}
	staging[spec.name] = list
	return kept, folded
}

// Fold 是 CommanderRoundPrompt 里 board.ForPrompt 之后的一步：先把本轮每个可
// 折叠列表的行记进暂存（本轮正常结束由运行器提交）；ordinary 且有已提交基线时
// 返回折叠后的副本，否则原样返回。s == nil 原样返回：现有调用方与金标准不受
// 影响。PromptDigest 原样保留——它的 shown 在 ForPrompt 时按完整列表算过，
// 折叠行也算已展示。
func Fold(v View, s *Shown, ordinary bool) View {
	if s == nil {
		return v
	}
	fold := ordinary && len(s.committed) > 0
	staging := make(map[string]map[string]uint64, 10)
	base := func(name string) map[string]uint64 {
		if !fold {
			return nil
		}
		return s.committed[name]
	}
	open, openChanged := foldRows(foldList{"open_intents", "id", nil}, v.Open, base("open_intents"), staging)
	stopped, stoppedChanged := foldRows(foldList{"stopped_intents", "id", nil}, v.Stopped, base("stopped_intents"), staging)
	waiting, waitingChanged := foldRows(foldList{"waiting_intents", "id", nil}, v.Waiting, base("waiting_intents"), staging)
	running, runningChanged := foldRows(foldList{"running_intents", "id", []string{"pulse"}}, v.Running, base("running_intents"), staging)
	recent, recentChanged := foldRows(foldList{"recent_facts", "id", nil}, v.RecentFacts, base("recent_facts"), staging)
	frontier, frontierChanged := foldRows(foldList{"frontier", "id", []string{"heat"}}, v.Frontier, base("frontier"), staging)
	hot, hotChanged := foldRows(foldList{"hot_facts", "id", []string{"score", "consumers", "unconsumed"}}, v.HotFacts, base("hot_facts"), staging)
	flips, flipsChanged := foldRows(foldList{"premise_flips", "key", nil}, v.PremiseFlips, base("premise_flips"), staging)
	prov, provChanged := foldRows(foldList{"done_provenance", "intent_id", nil}, v.DoneProvenance, base("done_provenance"), staging)
	series, seriesChanged := foldRows(foldList{"progress_series", "at", nil}, v.ProgressSeries, base("progress_series"), staging)
	s.staging = staging
	if !fold {
		return v
	}
	if len(openChanged)+len(stoppedChanged)+len(waitingChanged)+len(runningChanged)+
		len(recentChanged)+len(frontierChanged)+len(hotChanged)+len(flipsChanged)+
		len(provChanged)+len(seriesChanged) == 0 {
		return v
	}
	// 结构体拷贝：只替换有折叠行的列表字段，传入的视图不受影响（控制台与执行者
	// 的投影共用它）。
	out := v
	rows := make(map[string][]json.RawMessage, 10)
	if len(openChanged) > 0 {
		out.Open = open
		rows["open_intents"] = openChanged
	}
	if len(stoppedChanged) > 0 {
		out.Stopped = stopped
		rows["stopped_intents"] = stoppedChanged
	}
	if len(waitingChanged) > 0 {
		out.Waiting = waiting
		rows["waiting_intents"] = waitingChanged
	}
	if len(runningChanged) > 0 {
		out.Running = running
		rows["running_intents"] = runningChanged
	}
	if len(recentChanged) > 0 {
		out.RecentFacts = recent
		rows["recent_facts"] = recentChanged
	}
	if len(frontierChanged) > 0 {
		out.Frontier = frontier
		rows["frontier"] = frontierChanged
	}
	if len(hotChanged) > 0 {
		out.HotFacts = hot
		rows["hot_facts"] = hotChanged
	}
	if len(flipsChanged) > 0 {
		out.PremiseFlips = flips
		rows["premise_flips"] = flipsChanged
	}
	if len(provChanged) > 0 {
		out.DoneProvenance = prov
		rows["done_provenance"] = provChanged
	}
	if len(seriesChanged) > 0 {
		out.ProgressSeries = series
		rows["progress_series"] = seriesChanged
	}
	out.Unchanged = &PromptUnchanged{Note: unchangedNote, Rows: rows}
	return out
}
