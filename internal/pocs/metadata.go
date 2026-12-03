package pocs

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

const maxTemplateBytes = 2 << 20

type textList []string

func (values *textList) UnmarshalYAML(node *yaml.Node) error {
	var nodes []*yaml.Node
	switch node.Kind {
	case yaml.ScalarNode:
		nodes = []*yaml.Node{node}
	case yaml.SequenceNode:
		nodes = node.Content
	default:
		return fmt.Errorf("第 %d 行需要字符串或字符串列表", node.Line)
	}
	for _, item := range nodes {
		if item.Kind != yaml.ScalarNode || item.ShortTag() != "!!str" {
			return fmt.Errorf("第 %d 行需要字符串", item.Line)
		}
		for _, piece := range strings.Split(item.Value, ",") {
			if piece = strings.TrimSpace(piece); piece != "" {
				*values = append(*values, piece)
			}
		}
	}
	return nil
}

func parseFile(path string) (Poc, error) {
	f, err := os.Open(path)
	if err != nil {
		return Poc{}, err
	}
	defer f.Close()
	return parseMetadata(filepath.Base(path), f)
}

func parseMetadata(name string, r io.Reader) (Poc, error) {
	body, err := io.ReadAll(io.LimitReader(r, maxTemplateBytes+1))
	if err != nil {
		return Poc{}, err
	}
	if len(body) > maxTemplateBytes {
		return Poc{}, errors.New("单个 YAML 文件超过 2 MiB")
	}
	var fields struct {
		ID   yaml.Node `yaml:"id"`
		Info struct {
			Name     string   `yaml:"name"`
			Severity string   `yaml:"severity"`
			Tags     textList `yaml:"tags"`
			Author   textList `yaml:"author"`
		} `yaml:"info"`
	}
	dec := yaml.NewDecoder(bytes.NewReader(body))
	if err := dec.Decode(&fields); err != nil {
		if errors.Is(err, io.EOF) {
			return Poc{}, errors.New("YAML 文件为空")
		}
		return Poc{}, fmt.Errorf("YAML 解析失败：%w", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err == nil {
		return Poc{}, errors.New("一个文件只能包含一个 YAML 文档")
	} else if !errors.Is(err, io.EOF) {
		return Poc{}, fmt.Errorf("YAML 解析失败：%w", err)
	}
	if fields.ID.Kind != 0 && fields.ID.ShortTag() != "!!str" {
		return Poc{}, errors.New("id 必须是字符串")
	}
	return Poc{
		ID: fields.ID.Value, Name: strings.TrimSpace(fields.Info.Name),
		Severity: strings.TrimSpace(fields.Info.Severity), Tags: strings.Join(fields.Info.Tags, ","),
		Author: strings.Join(fields.Info.Author, ", "), File: name, Size: int64(len(body)),
	}, nil
}
