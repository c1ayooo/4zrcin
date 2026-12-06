package aop

// Hub 配置服务的两个只读调用（docs/upstream-backlog.md 第 5 项的另一半）：
// GetConfig 回报宿主眼里的生效配置（provider、模型、base_url、key 是否已配，
// 不含 key 本身），TestConnection 测外部依赖通不通（名字、是否通过、延迟、
// 错误详情）。两者都走 ConfigService 的 Connect JSON；形状以
// cyber-harness proto/types/config.proto 为准，本文件不做第二次手写投影——
// GetConfig 的视图按 protojson 原样转发，字段名跟随引擎。
//
// 本文件与 connect.go 同一包、同一 Client；connect.go 已有的内容不动。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"google.golang.org/protobuf/encoding/protojson"

	types "github.com/chainreactors/cyber/core/types"
)

// ConnectionCheck is one external-dependency check from TestConnection. The
// wire names follow the 4zrcin API style (snake_case), not the proto JSON —
// this struct is the console's own projection of the check list.
type ConnectionCheck struct {
	Name      string `json:"name"`
	OK        bool   `json:"ok"`
	LatencyMS int64  `json:"latency_ms"`
	Detail    string `json:"detail,omitempty"`
	Error     string `json:"error,omitempty"`
}

// GetConfig returns the Hub's own configuration view as proto JSON. The
// engine's field spellings are the contract (camelCase protojson); the key
// itself never appears — the view only says whether one is configured.
func (c *Client) GetConfig(ctx context.Context) (json.RawMessage, error) {
	var response types.GetConfigResponse
	if err := c.ConnectJSON(ctx, connectConfigService, "GetConfig", &types.GetConfigRequest{}, &response); err != nil {
		return nil, err
	}
	view := response.GetConfig()
	if view == nil {
		return nil, errors.New("aop: GetConfig 未返回配置视图")
	}
	encoded, err := protojson.Marshal(view)
	if err != nil {
		return nil, fmt.Errorf("aop: GetConfig 回复无法编码：%w", err)
	}
	return encoded, nil
}

// TestConnection probes the host's external dependencies. An empty section
// with no config tests what is currently in effect (the stored configuration);
// an explicit section narrows the probe; a config document tests a candidate
// without saving it.
func (c *Client) TestConnection(ctx context.Context, section string, config map[string]any) ([]ConnectionCheck, error) {
	request := &types.TestConnectionRequest{Section: section}
	if config != nil {
		document, err := json.Marshal(map[string]any{"config": config})
		if err != nil {
			return nil, fmt.Errorf("aop: TestConnection 请求无法编码：%w", err)
		}
		request.Config = &types.DistributeConfig{}
		if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(document, request.Config); err != nil {
			return nil, fmt.Errorf("aop: TestConnection 的 config 不符合 cyber.config.DistributeConfig：%w", err)
		}
	}
	var response types.TestConnectionResponse
	if err := c.ConnectJSON(ctx, connectConfigService, "TestConnection", request, &response); err != nil {
		return nil, err
	}
	checks := make([]ConnectionCheck, 0, len(response.GetChecks()))
	for _, check := range response.GetChecks() {
		checks = append(checks, ConnectionCheck{
			Name:      check.GetName(),
			OK:        check.GetOk(),
			LatencyMS: check.GetLatencyMs(),
			Detail:    check.GetDetail(),
			Error:     check.GetError(),
		})
	}
	return checks, nil
}
