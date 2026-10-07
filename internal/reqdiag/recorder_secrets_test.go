package reqdiag

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

// memoryPayload 收下 sink 写出的全部字节,供断言 requests.log 内容。
type memoryPayload struct {
	mu   sync.Mutex
	text strings.Builder
}

func (memory *memoryPayload) writeLines(payload []byte, _ int) error {
	memory.mu.Lock()
	defer memory.mu.Unlock()
	memory.text.Write(payload)
	return nil
}

func (memory *memoryPayload) wait(t *testing.T) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		memory.mu.Lock()
		text := memory.text.String()
		memory.mu.Unlock()
		if text != "" {
			return text
		}
		if time.Now().After(deadline) {
			t.Fatal("sink 未写出")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// switchableSource 模拟配置里的秘密随用户操作变化。
type switchableSource struct {
	mu      sync.Mutex
	secrets []string
}

func (source *switchableSource) set(secrets ...string) {
	source.mu.Lock()
	defer source.mu.Unlock()
	source.secrets = secrets
}

func (source *switchableSource) get() []string {
	source.mu.Lock()
	defer source.mu.Unlock()
	return append([]string(nil), source.secrets...)
}

// 秘密只有输出时的秘密来源知道(Cursor 路径不带每请求秘密),且跨过 200 字截断边界:
// 记录时先截断会让输出时整串匹配不上,留下未脱敏的前缀。
func TestRecorderRedactsSourceSecretAcrossTruncationBoundary(t *testing.T) {
	const secret = "channel-secret-0123456789abcdef"
	recorder := NewRecorder()
	recorder.SetSecretSource(func() []string { return []string{secret} })
	out := &memoryPayload{}
	recorder.startSinkWith(SinkOptions{}, out)
	t.Cleanup(recorder.StopSink)
	item := failure(ClientCursor, ClassAuthInvalid)
	item.Error = strings.Repeat("a", maxErrorRunes-5) + secret + " tail"
	recorder.Record(item)
	got := recorder.Recent(ClientCursor)[0].Error
	if strings.Contains(got, "chann") || utf8.RuneCountInString(got) > maxErrorRunes+1 {
		t.Fatalf("界面摘要在截断边界处残留秘密前缀或未截断: %q", got)
	}
	if line := out.wait(t); strings.Contains(line, "chann") {
		t.Fatalf("requests.log 在截断边界处残留秘密前缀: %s", line)
	}
}

// 失败之后用户轮换或删除了 Key:界面读取最近失败时旧 Key 仍要遮住。
func TestRecorderKeepsMaskingRotatedSourceSecret(t *testing.T) {
	const old = "rotated-secret-0123456789"
	source := &switchableSource{}
	source.set(old)
	recorder := NewRecorder()
	recorder.SetSecretSource(source.get)
	out := &memoryPayload{}
	recorder.startSinkWith(SinkOptions{}, out)
	t.Cleanup(recorder.StopSink)
	item := failure(ClientCursor, ClassAuthInvalid)
	item.Error = "denied for " + old
	recorder.Record(item)
	if line := out.wait(t); strings.Contains(line, old) {
		t.Fatalf("requests.log 泄露秘密: %s", line)
	}
	source.set("replacement-secret-abcdefgh")
	if got := recorder.Recent(ClientCursor)[0].Error; got != "denied for "+redactedMark {
		t.Fatalf("轮换后的旧 Key 在界面上仍要遮住: %q", got)
	}
}

// 记住的旧秘密有上限,不随配置反复变化无限增长;当前秘密始终参与脱敏。
func TestRecorderRememberedSecretsAreBounded(t *testing.T) {
	recorder := NewRecorder()
	for index := 0; index < maxRememberedSecrets+20; index++ {
		secret := fmt.Sprintf("secret-number-%04d", index)
		recorder.SetSecretSource(func() []string { return []string{secret, "", "short"} })
		_ = recorder.outputRedactor()
	}
	if count := len(recorder.rememberedSecrets()); count > maxRememberedSecrets {
		t.Fatalf("记住的秘密超过上限: %d", count)
	}
	latest := fmt.Sprintf("secret-number-%04d", maxRememberedSecrets+19)
	if got := recorder.outputRedactor().Redact("x " + latest); got != "x "+redactedMark {
		t.Fatalf("当前秘密必须参与脱敏: %q", got)
	}
}
