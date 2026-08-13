package runtime

import (
	"context"
	"strings"
	"testing"

	"cursor/internal/usage/store"
)

func collectIncrementalFields(t *testing.T, mediaType, body string) map[string]int {
	t.Helper()
	counts := make(map[string]int)
	err := streamIncrementalDocuments(context.Background(), mediaType, strings.NewReader(body),
		func(document store.SearchIndexDocument) error {
			counts[document.Field]++
			return nil
		})
	if err != nil {
		t.Fatalf("streamIncrementalDocuments: %v", err)
	}
	return counts
}

// 真机实测:search_origin_documents 里 raw_json 占 1179 MB / 340762 条,是 96% 的
// 搜索语料,而 prompt+response+tool 合计只有 47 MB;连同它的 FTS 索引约占整个
// usage.db 的 73%。原因是每行 JSONL 先被抽成语义字段,然后整行原文又原封不动地
// 再存一份进 FTS —— 同一份内容索引两次。这既撑爆磁盘,也是 WAL churn 的来源
// (实测 1.36 GB WAL 合并回主库后主库零增长,全是页面重写)。
// 已经抽出语义字段的行不必再存全文。
func TestRecognizedJSONLinesDoNotDuplicateRawJSON(t *testing.T) {
	line := `{"type":"user","message":{"role":"user","content":"帮我看下这个报错"}}`
	counts := collectIncrementalFields(t, "application/x-ndjson", line+"\n")

	if counts[store.SearchFieldRawJSON] != 0 {
		t.Fatalf("raw_json documents = %d, want 0: 语义字段已覆盖该行, 再存全文是纯重复",
			counts[store.SearchFieldRawJSON])
	}
	semantic := counts[store.SearchFieldPrompt] + counts[store.SearchFieldResponse] + counts[store.SearchFieldTool]
	if semantic == 0 {
		t.Fatal("fixture produced no semantic fields; 换一条能被抽取的样本")
	}
}

// 反向保证:抽不出任何语义字段的行仍必须整行入索引,否则未知形态的内容会彻底搜不到。
func TestUnrecognizedJSONLinesStillIndexRawJSON(t *testing.T) {
	line := `{"seq":17,"flags":[1,2,3]}`
	counts := collectIncrementalFields(t, "application/x-ndjson", line+"\n")

	if counts[store.SearchFieldRawJSON] == 0 {
		t.Fatal("raw_json documents = 0; 没有语义字段时必须保留全文, 否则该行永远搜不到")
	}
}

// 单条 application/json 走另一个分支,同一条规则必须成立。
func TestSingletonJSONFollowsTheSameRawJSONRule(t *testing.T) {
	recognized := collectIncrementalFields(t, "application/json",
		`{"type":"user","message":{"role":"user","content":"帮我看下这个报错"}}`)
	if recognized[store.SearchFieldRawJSON] != 0 {
		t.Fatalf("singleton raw_json = %d, want 0", recognized[store.SearchFieldRawJSON])
	}
	unrecognized := collectIncrementalFields(t, "application/json", `{"seq":17}`)
	if unrecognized[store.SearchFieldRawJSON] == 0 {
		t.Fatal("singleton without semantic fields must keep raw_json")
	}
}
