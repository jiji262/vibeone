// Command litellm-subset 从 LiteLLM 原版价格表过滤出 Anthropic / OpenAI 的 chat、responses 条目,
// 生成随二进制发布的内置副本。只读本地文件,不联网。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"strings"

	"cursor/internal/usage/pricing"
)

const (
	sampleSpecKey = "sample_spec"
	subsetMode    = 0o644
)

var keptProviders = map[string]bool{"anthropic": true, "openai": true}
var keptModes = map[string]bool{"chat": true, "responses": true}

type entryHeader struct {
	Provider string `json:"litellm_provider"`
	Mode     string `json:"mode"`
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		log.Fatal(err)
	}
}

func run(args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("litellm-subset", flag.ContinueOnError)
	input := flags.String("in", "", "LiteLLM model_prices_and_context_window.json 的本地路径")
	output := flags.String("out", "", "内置副本的输出路径")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *input == "" || *output == "" {
		return fmt.Errorf("-in 与 -out 都必须指定")
	}
	encoded, kept, err := buildSubset(*input)
	if err != nil {
		return err
	}
	if err := os.WriteFile(*output, encoded, subsetMode); err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, "kept=%d bytes=%d\n", kept, len(encoded))
	return err
}

// buildSubset 过滤并按 key 排序输出,再用与运行时相同的解析器和校验确认副本可用。
func buildSubset(path string) ([]byte, int, error) {
	raw, err := readLimited(path)
	if err != nil {
		return nil, 0, err
	}
	var entries map[string]json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, 0, fmt.Errorf("LiteLLM 价格表不是 JSON 对象: %w", err)
	}
	subset := make(map[string]json.RawMessage)
	for name, value := range entries {
		if keepEntry(name, value) {
			subset[name] = value
		}
	}
	encoded, err := json.MarshalIndent(subset, "", "  ")
	if err != nil {
		return nil, 0, err
	}
	encoded = append(encoded, '\n')
	_, report, err := pricing.ParseCommunityTable(encoded)
	if err != nil {
		return nil, 0, fmt.Errorf("生成的副本解析失败: %w", err)
	}
	if err := pricing.ValidateCommunityReport(report, 0); err != nil {
		return nil, 0, fmt.Errorf("生成的副本不可用: %w", err)
	}
	return encoded, len(subset), nil
}

func keepEntry(name string, value json.RawMessage) bool {
	if name == sampleSpecKey || strings.Contains(name, "/") {
		return false
	}
	var header entryHeader
	if json.Unmarshal(value, &header) != nil {
		return false
	}
	return keptProviders[header.Provider] && keptModes[header.Mode]
}

func readLimited(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	payload, err := io.ReadAll(io.LimitReader(file, pricing.MaxCommunityTableBytes+1))
	if err != nil {
		return nil, err
	}
	if len(payload) > pricing.MaxCommunityTableBytes {
		return nil, fmt.Errorf("%s 超过 %d 字节", path, pricing.MaxCommunityTableBytes)
	}
	return payload, nil
}
