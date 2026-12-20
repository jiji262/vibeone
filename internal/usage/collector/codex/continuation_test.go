package codex

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"

	"cursor/internal/usage/usagetest"
)

const (
	resumedSession = "01990000-0000-7000-8000-000000000001"
	firstLog       = "rollout-2026-12-09T10-00-00-" + resumedSession + ".jsonl"
	secondLog      = "rollout-2026-12-09T11-00-00-" + resumedSession + "_01990000-0000-7000-8000-00000000000a.jsonl"
	thirdLog       = "rollout-2026-12-09T12-00-00-" + resumedSession + "_01990000-0000-7000-8000-00000000000b.jsonl"
)

// 一轮的开头和模型的输出。真的调用都先有模型输出,再有计数。
const (
	turnLine = `{"timestamp":"2026-12-09T10:00:00Z","type":"turn_context","payload":{"model":"gpt-5.6"}}` + "\n" +
		`{"timestamp":"2026-12-09T10:00:00Z","type":"response_item","payload":{"type":"message","role":"user"}}`
	answerLine = `{"timestamp":"2026-12-09T10:00:00Z","type":"response_item","payload":{"type":"reasoning"}}`
)

// shownLine 是界面计数:last 是最近一次调用的总数,total 是累计值。没有新调用时 Codex 也会把它原样再显示一遍。
func shownLine(at string, last, total int) string {
	return fmt.Sprintf(`{"timestamp":"2026-12-09T%sZ","type":"event_msg","payload":{"type":"token_count","info":{`+
		`"last_token_usage":{"input_tokens":%d,"output_tokens":10,"total_tokens":%d},"total_token_usage":{"total_tokens":%d}}}}`,
		at, last-10, last, total)
}

// callLines 是一次调用的真实写法:先有模型输出,再有落盘记录,最后是界面计数。total 是这次之后的累计值。
func callLines(at string, total int) string {
	return strings.Join([]string{answerLine, durableLine(at, 100, 40, 10, 5, total), uiMirrorLine(at, 100, 40, 10, 5, total)}, "\n")
}

// resumedLog 拼一份日志,累计值从 total 接着往上加。
func resumedLog(total int, calls ...string) string {
	lines := []string{baseMeta(resumedSession), turnLine}
	for _, at := range calls {
		total += 110
		lines = append(lines, callLines(at, total))
	}
	return strings.Join(lines, "\n") + "\n"
}

// codexHomeWith 把给定内容写成 CODEX_HOME 下的日志,键是相对路径。
func codexHomeWith(t *testing.T, logs map[string]string) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	for name, content := range logs {
		writeRolloutFile(t, filepath.Join(home, name), content)
	}
	return home
}

func startTimes(batches []usage.IngestBatch) []string {
	var result []string
	for _, batch := range batches {
		for _, request := range batch.Requests {
			result = append(result, request.StartedAt.Format("15:04:05"))
		}
	}
	sort.Strings(result)
	return result
}

func requireStartTimes(t *testing.T, batches []usage.IngestBatch, want ...string) {
	t.Helper()
	if got := startTimes(batches); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("calls at %v, want %v", got, want)
	}
}

// 续写的会话有好几个文件,编号相同而内容接着往下写:每个文件都要读,各记各的读取位置,都归到同一个会话。
func TestEveryFileOfAResumedSessionIsRead(t *testing.T) {
	home := codexHomeWith(t, map[string]string{
		"sessions/" + firstLog:  resumedLog(0, "2026-12-09T10:00:01Z", "2026-12-09T10:00:02Z", "2026-12-09T10:00:03Z"),
		"sessions/" + secondLog: resumedLog(330, "2026-12-09T11:00:01Z"),
		"sessions/" + thirdLog:  resumedLog(440, "2026-12-09T12:00:01Z", "2026-12-09T12:00:02Z"),
	})
	collector := New()
	batches, _ := discoverAndScan(t, collector, usage.DefaultSettings(), nil)
	requireStartTimes(t, batches, "10:00:01", "10:00:02", "10:00:03", "11:00:01", "12:00:01", "12:00:02")

	cursors := make(map[string]base.Cursor)
	for _, batch := range batches {
		for _, request := range batch.Requests {
			if request.SessionID != usage.CanonicalSessionID(usage.SourceCodex, resumedSession) {
				t.Fatalf("call landed in session %s", request.SessionID)
			}
		}
		cursors[batch.Checkpoint.Scope] = *batch.Checkpoint
	}
	if len(cursors) != 3 {
		t.Fatalf("read positions = %d, want one per file", len(cursors))
	}
	appendFile(t, filepath.Join(home, "sessions", secondLog), durableLine("2026-12-09T11:00:05Z", 1, 0, 1, 0, 442)+"\n")
	batches, _ = discoverAndScan(t, collector, usage.DefaultSettings(), cursors)
	requireStartTimes(t, batches, "11:00:05")
}

// 归档会把文件原样挪走,挪的过程中同一段会有两份,只能读一份。
func TestCopiesOfOneContinuationFileAreReadOnce(t *testing.T) {
	codexHomeWith(t, map[string]string{
		"sessions/" + firstLog:           resumedLog(0, "2026-12-09T10:00:01Z"),
		"sessions/" + secondLog:          resumedLog(110, "2026-12-09T11:00:01Z"),
		"archived_sessions/" + secondLog: resumedLog(110, "2026-12-09T11:00:01Z", "2026-12-09T11:00:02Z"),
	})
	batches, selected := discoverAndScan(t, New(), usage.DefaultSettings(), nil)
	requireStartTimes(t, batches, "10:00:01", "11:00:01", "11:00:02")
	if len(selected) != 2 {
		t.Fatalf("files read = %d, want the first file and one copy of the second", len(selected))
	}
}

// 续写文件开头会把前一个文件的最后一次数字再显示一遍,有时不止一遍。那时模型还没有输出,不是新的调用。
func TestContinuationSkipsTheRepeatedLastFigures(t *testing.T) {
	const noFigures = `{"timestamp":"2026-12-09T11:00:00Z","type":"event_msg","payload":{"type":"token_count","info":null}}`
	meta, repeated, call := baseMeta(resumedSession), shownLine("11:00:00", 110, 330), callLines("2026-12-09T11:00:01Z", 440)
	for name, scenario := range map[string]struct {
		lines []string
		calls int
	}{
		"several calls before":   {[]string{meta, turnLine, repeated, repeated, call}, 1},
		"one call before":        {[]string{meta, turnLine, shownLine("11:00:00", 110, 110), call}, 1},
		"empty count first":      {[]string{meta, turnLine, noFigures, repeated, call}, 1},
		"earlier answer carried": {[]string{meta, answerLine, turnLine, repeated, call}, 1},
		"aborted at once":        {[]string{meta, turnLine, repeated}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			codexHomeWith(t, map[string]string{
				"sessions/" + firstLog:  resumedLog(0, "2026-12-09T10:00:01Z"),
				"sessions/" + secondLog: strings.Join(scenario.lines, "\n") + "\n",
			})
			batches, _ := discoverAndScan(t, New(), usage.DefaultSettings(), nil)
			requireStartTimes(t, batches, []string{"10:00:01", "11:00:01"}[:1+scenario.calls]...)
		})
	}
}

// 旧版 Codex 只有界面计数、没有落盘记录。模型输出过就是真的调用:输出是哪一种、累计值从头算起还是接着往上加都一样。
func TestContinuationCountsCallsWithoutDurableRecords(t *testing.T) {
	for _, output := range []string{`{"type":"reasoning"}`, `{"type":"message","role":"assistant"}`, `{"type":"custom_tool_call"}`} {
		for _, total := range []int{0, 330} {
			answer := `{"timestamp":"2026-12-09T11:00:00Z","type":"response_item","payload":` + output + `}`
			codexHomeWith(t, map[string]string{
				"sessions/" + firstLog: resumedLog(0, "2026-12-09T10:00:01Z"),
				"sessions/" + secondLog: strings.Join([]string{baseMeta(resumedSession), turnLine, answer,
					shownLine("11:00:01", 110, total+110), shownLine("11:00:02", 110, total+220)}, "\n") + "\n",
			})
			batches, _ := discoverAndScan(t, New(), usage.DefaultSettings(), nil)
			requireStartTimes(t, batches, "10:00:01", "11:00:01", "11:00:02")
		}
	}
}

// 普通文件的第一条计数照常算调用:上面的规则只给续写文件用,更早的 Codex 不一定写下模型输出。
func TestOrdinaryFileKeepsItsFirstCount(t *testing.T) {
	codexHomeWith(t, map[string]string{
		"sessions/" + firstLog: baseMeta(resumedSession) + "\n" + turnLine + "\n" + shownLine("10:00:01", 110, 330) + "\n",
	})
	batches, _ := discoverAndScan(t, New(), usage.DefaultSettings(), nil)
	requireStartTimes(t, batches, "10:00:01")
}

// 分叉出去的会话要对照父会话找重放的部分。父会话有几个文件时固定用最完整的那个,不随遍历顺序变。
func TestForksCompareAgainstTheMostCompleteFile(t *testing.T) {
	file := func(records int) physicalFile {
		return physicalFile{index: fileIndex{Header: sessionHeader{SessionID: resumedSession}, ParsedRecords: records}}
	}
	for _, files := range [][]physicalFile{{file(3), file(9), file(5)}, {file(9), file(5), file(3)}, {file(5), file(3), file(9)}} {
		if got := indexSelectedSessions(files)[resumedSession].ParsedRecords; got != 9 {
			t.Fatalf("parent file has %d records, want 9", got)
		}
	}
}

// 保留原文时每个文件的原文各成一条流:追加后要接上自己那条,不是会话第一个文件的那条。
func TestContinuationAppendsToItsOwnRawStream(t *testing.T) {
	usagetest.WithRawEvidence(t)
	home := codexHomeWith(t, map[string]string{"sessions/" + secondLog: resumedLog(330, "2026-12-09T11:00:01Z")})
	planner := &recordingAppendPlanner{}
	collector := NewPersistent(nil, planner.prepare)
	pages, _ := scanAllPages(t, collector, usage.CollectorCheckpoint{})
	planner.active, _, _ = capturedRawManifest(t, pages)
	appendFile(t, filepath.Join(home, "sessions", secondLog), durableLine("2026-12-09T11:00:05Z", 1, 0, 1, 0, 442)+"\n")
	pages, _ = scanAllPages(t, collector, checkpointFromPages(t, pages))
	if manifest, _, _ := capturedRawManifest(t, pages); manifest.Generation != 1 {
		t.Fatalf("append started raw generation %d, want the first one continued", manifest.Generation)
	}
}

func TestContinuationSegmentComesFromTheFileName(t *testing.T) {
	for name, want := range map[string]string{
		firstLog:                               "",
		secondLog:                              "01990000-0000-7000-8000-00000000000a",
		"rollout-test.jsonl":                   "",
		"rollout_" + resumedSession + ".jsonl": "",
	} {
		if got := continuationSegment(filepath.Join("sessions", name), resumedSession); got != want {
			t.Errorf("segment of %s = %q, want %q", name, got, want)
		}
	}
	if got := continuationSegment("sessions/rollout_x.jsonl", ""); got != "" {
		t.Errorf("segment without a session id = %q", got)
	}
}
