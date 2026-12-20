package store

import (
	"bytes"
	"compress/flate"
	"fmt"
	"io"
	"strings"
	"sync"
)

// packedTextV1 是压缩文本的首字节,后面是带预置字典的 deflate 流;没有这个标记的就是原文。
const packedTextV1 = 0x01

// packedTextDictionary 让几百字节的 JSON 也压得动。它参与解码,改动后已落盘的行就读不回来:
// 要换字典必须配一个新的首字节标记。
const packedTextDictionary = `{"version":1,"parserVersion":"","snapshotDigest":"sha256:","winnerDigest":"","rawRootId":"sha256:",` +
	`"rawGeneration":0,"rawHashState":"","rawLineCount":0,"fileId":"","headGuard":"","session":{"project":"","workingDir":"/Users/",` +
	`"device":{"id":""},"terminal":{"id":""},"messageCount":0,"userMessageCount":0,"startedAt":"2026-01-01T00:00:00.000Z",` +
	`"endedAt":"2026-01-01T00:00:00.000Z","activeSeconds":0,"waiting":false,"turnStart":"0001-01-01T00:00:00Z","turnEnd":"0001-01-01T00:00:00Z",` +
	`"lastModel":"claude-","primaryModel":"claude-","models":["claude-"],"tokenUsage":{"inputNonCached":0,"inputCacheRead":0,` +
	`"inputCacheWrite5m":0,"inputCacheWrite1h":0,"outputNonReasoning":0},"hadRequest":true,"lineCount":0}}` +
	`{"version":1,"nativeId":"","headSha256":"","parsedRecords":0,"rawTokenSeen":0,"firstMetaSeen":true,` +
	`"prevTotal":{"input_tokens":0,"cached_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":0,"reasoning_output_tokens":0,"total_tokens":0},` +
	`"prevUiTotal":{"input_tokens":0,"cached_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":0,"reasoning_output_tokens":0,"total_tokens":0},` +
	`"prevRecordTotal":{"input_tokens":0,"cached_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":0,"reasoning_output_tokens":0,"total_tokens":0},` +
	`"totals":{"inputNonCached":0,"inputCacheRead":0,"outputNonReasoning":0,"outputReasoning":0},"usageRecords":0,"startedAtMs":1,"endedAtMs":1,` +
	`"messageCount":0,"userMessages":0,"completedActiveMs":0,"turnStartMs":0,"turnEndMs":0,"waitingResponse":false,"turnGroups":0,` +
	`"currentModel":"gpt-","models":["gpt-"],"duplicateCount":0,"skippedTokenCount":0,"fileId":"","changeToken":"","headGuard":"",` +
	`"rawHashState":"","rawRootId":"","rawGeneration":0,"rawLineCount":0,"rawOwnerId":""}` +
	`{"metricsVersion":4,"bucket":{"Source":"codex","Model":"gpt-","Project":"","Terminal":"","Timezone":"Asia/Shanghai","Version":"v3",` +
	`"StartAt":"2026-01-01T00:30:00Z","TokenUsage":{"InputNonCached":0,"InputCacheRead":0,"CacheWrite":0,"InputCacheWrite5m":0,"InputCacheWrite1h":0,` +
	`"InputCacheWriteUnknown":0,"OutputNonReasoning":0,"OutputReasoning":0},"TokenCoverage":{"InputNonCached":{"KnownFacts":1},"InputCacheRead":{"KnownFacts":1},` +
	`"CacheWrite":{"UnknownFacts":1},"InputCacheWrite5m":{"KnownFacts":1},"InputCacheWrite1h":{"KnownFacts":1},"InputCacheWriteUnknown":{"UnknownFacts":1},` +
	`"OutputNonReasoning":{"KnownFacts":1},"OutputReasoning":{"UnknownFacts":1}},"CostMicroUSD":0,"KnownCostMicroUSD":0,"CostCoverage":{"KnownFacts":1}},` +
	`"kpis":{"sessions":0,"requests":0,"attempts":0,"activeSeconds":0,"totalSeconds":0,"tokenUsage":{},"totalMessages":0,"userMessages":0,"errors":0,"retries":0,"p95LatencyMillis":0},` +
	`"priceCoverage":{"pricedAttempts":0,"totalAttempts":0,"pricedTokens":0,"totalTokens":0,"approximateAttempts":0,"approximateCostMicroUsd":0},"knownCostMicroUsd":0}`

// deflate 的内部状态有一兆多,逐行新建会让上万行的重建多花几秒,故复用。
var (
	packWriters = sync.Pool{New: func() any {
		writer, err := flate.NewWriterDict(io.Discard, flate.BestCompression, []byte(packedTextDictionary))
		if err != nil {
			panic(err) // 只有压缩级别非法才会出错,而它是常量。
		}
		return writer
	}}
	packReaders = sync.Pool{New: func() any {
		return flate.NewReaderDict(strings.NewReader(""), []byte(packedTextDictionary))
	}}
)

// packText 压缩一段文本;压不小就原样存。
func packText(text string) []byte {
	var packed bytes.Buffer
	packed.WriteByte(packedTextV1)
	writer := packWriters.Get().(*flate.Writer)
	defer packWriters.Put(writer)
	writer.Reset(&packed)
	_, writeErr := io.WriteString(writer, text)
	if closeErr := writer.Close(); writeErr != nil || closeErr != nil {
		panic(fmt.Sprint("deflate into memory failed: ", writeErr, closeErr)) // 内存缓冲不会写失败。
	}
	if packed.Len() >= len(text) && !strings.HasPrefix(text, string(rune(packedTextV1))) {
		return []byte(text)
	}
	return packed.Bytes()
}

func unpackText(stored []byte) (string, error) {
	if len(stored) == 0 || stored[0] != packedTextV1 {
		return string(stored), nil
	}
	reader := packReaders.Get().(io.ReadCloser)
	defer packReaders.Put(reader)
	if err := reader.(flate.Resetter).Reset(bytes.NewReader(stored[1:]), []byte(packedTextDictionary)); err != nil {
		return "", fmt.Errorf("reset packed text reader: %w", err)
	}
	var text strings.Builder
	if _, err := io.Copy(&text, reader); err != nil {
		return "", fmt.Errorf("unpack stored text: %w", err)
	}
	return text.String(), nil
}
