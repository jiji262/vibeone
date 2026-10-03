// transcript_backfill.go 把历史会话补投影成 Cursor 的 agent-transcripts。
//
// 背景：回填原先同步挂在 NewService 上，每次启动都对全部会话「解码 context.json +
// 重写 transcript + 目录 F_FULLFSYNC」。真机 2391 个会话 / 1.5GB 要 26s，主窗口一直
// 等它；Host.Start 重建时还要持 runMu 再跑一遍。现在由 backend.Host 在服务起来后
// 后台跑一次，并且把重复工作都去掉：
//   - 指纹索引：一次判定的全部输入文件（state/context/transcript 的 size+mtime、目录
//     是否存在）都没变，上次的结果就仍然成立，零 IO 跳过；投影代码的变化靠索引版本号；
//   - 投影与现有字节相同就不写：不换 inode，不做 F_FULLFSYNC；
//   - 读、投影、写都在会话锁内，与实时写入可线性化，旧快照不会覆盖新 transcript；
//   - 本进程实时写过的会话交给实时路径维护，回填不再替它补最新一轮的状态行。
package forwarder

import (
	"context"
	"encoding/json"
	"log"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	// transcriptBackfillIndexName 放在 history 根目录；history 维护会清理根目录的
	// 遗留 .json，必须在 isRootLegacyHistoryArtifact 里显式保留。
	transcriptBackfillIndexName = ".cursor-transcript-backfill.json"
	// transcriptBackfillIndexVersion 在索引格式或 transcript 投影输出变化时都要 bump：
	// 指纹只覆盖输入文件，不覆盖投影代码，不 bump 的话未变化的历史会话拿不到新输出。
	// TestTranscriptProjectionChangeRequiresIndexVersionBump 把两者钉在一起。
	transcriptBackfillIndexVersion = 1
)

// liveCursorTranscripts 记录本进程实时路径写过的 transcript 路径。
// 回填会替最新一轮补状态行（includeLatestStatus）；若这一轮刚由实时路径写完、Cursor
// 还没追加自己的 turn_ended，两行就会叠在同一轮末尾。这些会话一律交给实时路径。
var liveCursorTranscripts sync.Map

// backfillBeforeWriteHook 仅供测试在「判定之后、写入之前」插入并发的实时写入，
// 验证读-判-写整段都在会话锁内。生产代码中恒为 nil。
var backfillBeforeWriteHook func(conversationID string)

// TranscriptBackfillReport 汇总一次回填，供日志诊断。
type TranscriptBackfillReport struct {
	Conversations int // 扫描到的会话数
	Skipped       int // 未读 context 即跳过：指纹未变，或本进程实时写过
	Unchanged     int // 重新判定后无需写入：无 transcript 目录，或投影与现有字节相同
	Written       int // 实际写入 transcript
	Failed        int
}

type backfillOutcome int

const (
	backfillFailed backfillOutcome = iota
	backfillSkipped
	backfillUnchanged
	backfillWritten
)

func (report *TranscriptBackfillReport) add(outcome backfillOutcome) {
	switch outcome {
	case backfillSkipped:
		report.Skipped++
	case backfillUnchanged:
		report.Unchanged++
	case backfillWritten:
		report.Written++
	default:
		report.Failed++
	}
}

type backfillStamp struct {
	Size    int64 `json:"size"`
	ModTime int64 `json:"mtime_ns"`
}

// backfillIndexEntry 是一次回填判定的全部输入指纹：都没变，判定结果就仍然成立。
type backfillIndexEntry struct {
	State         backfillStamp `json:"state"`
	Context       backfillStamp `json:"context"`
	Folder        string        `json:"folder,omitempty"`
	FolderPresent bool          `json:"folder_present,omitempty"`
	Transcript    backfillStamp `json:"transcript"`
}

type backfillIndexFile struct {
	Version       int                           `json:"version"`
	Conversations map[string]backfillIndexEntry `json:"conversations"`
}

// BackfillCursorTranscripts 为历史会话补齐 Cursor transcript。ctx 取消时在会话边界停下，
// 已判定的结果照样写进索引，返回取消原因。
func BackfillCursorTranscripts(ctx context.Context, historyRoot string) (TranscriptBackfillReport, error) {
	var report TranscriptBackfillReport
	root := strings.TrimSpace(historyRoot)
	if root == "" {
		return report, nil
	}
	if err := ctx.Err(); err != nil {
		return report, err
	}
	// 不带 context 缓存：每个会话只读一次，灌进缓存只会挤掉实时热点、推高内存。
	store := &ConversationFileStore{root: root}
	ids, err := store.ListConversationIDs()
	if err != nil {
		return report, err
	}
	report.Conversations = len(ids)
	previous := loadBackfillIndex(root)
	next := make(map[string]backfillIndexEntry, len(ids))
	var stopErr error
	for position, id := range ids {
		if stopErr = ctx.Err(); stopErr != nil {
			carryOverBackfillEntries(next, previous, ids[position:])
			break
		}
		report.add(store.backfillConversation(id, previous, next))
	}
	if err := saveBackfillIndex(root, previous, next); err != nil {
		log.Printf("forwarder transcript backfill index save failed err=%v", err)
	}
	return report, stopErr
}

func (store *ConversationFileStore) backfillConversation(conversationID string, previous, next map[string]backfillIndexEntry) backfillOutcome {
	if entry, ok := previous[conversationID]; ok && store.currentBackfillEntry(conversationID, entry.Folder) == entry {
		next[conversationID] = entry
		return backfillSkipped
	}
	entry, outcome, err := store.backfillConversationLocked(conversationID)
	if err != nil {
		log.Printf("forwarder transcript backfill failed conversation_id=%s err=%v", conversationID, err)
		return backfillFailed
	}
	if outcome == backfillUnchanged || outcome == backfillWritten {
		next[conversationID] = entry
	}
	return outcome
}

// backfillConversationLocked 在会话锁内完成读取、投影、写入与指纹采集。
// 实时写入同样在这把锁内写 transcript，两者因此可线性化。
func (store *ConversationFileStore) backfillConversationLocked(conversationID string) (backfillIndexEntry, backfillOutcome, error) {
	id, err := validateConversationID(conversationID)
	if err != nil {
		return backfillIndexEntry{}, backfillFailed, err
	}
	release, err := acquireConversationLock(store.lockPath(id))
	if err != nil {
		return backfillIndexEntry{}, backfillFailed, err
	}
	defer release()
	conversation, err := store.readConversationLocked(id)
	if err != nil {
		return backfillIndexEntry{}, backfillFailed, err
	}
	if conversation == nil {
		// 列目录之后会话被删了：没有东西可补，也不记指纹。
		return backfillIndexEntry{}, backfillSkipped, nil
	}
	folder := conversation.AgentTranscriptsFolder
	outcome := backfillUnchanged
	if folder != "" && isDirectory(folder) {
		outcome, err = store.writeBackfilledTranscriptLocked(id, conversation, folder)
		if err != nil || outcome == backfillSkipped {
			return backfillIndexEntry{}, outcome, err
		}
	}
	return store.currentBackfillEntry(id, folder), outcome, nil
}

func (store *ConversationFileStore) writeBackfilledTranscriptLocked(conversationID string, conversation *ConversationFile, folder string) (backfillOutcome, error) {
	path, err := cursorTranscriptPath(folder, conversationID)
	if err != nil {
		return backfillFailed, err
	}
	if _, live := liveCursorTranscripts.Load(path); live {
		return backfillSkipped, nil
	}
	if hook := backfillBeforeWriteHook; hook != nil {
		hook(conversationID)
	}
	written, err := store.syncCursorTranscriptWithLatestStatus(conversationID, conversation, folder, true)
	if err != nil {
		return backfillFailed, err
	}
	if written {
		return backfillWritten, nil
	}
	return backfillUnchanged, nil
}

func (store *ConversationFileStore) currentBackfillEntry(conversationID string, folder string) backfillIndexEntry {
	entry := backfillIndexEntry{
		State:   statBackfillStamp(store.statePath(conversationID)),
		Context: statBackfillStamp(store.contextPath(conversationID)),
		Folder:  folder,
	}
	if folder == "" {
		return entry
	}
	entry.FolderPresent = isDirectory(folder)
	if path, err := cursorTranscriptPath(folder, conversationID); err == nil {
		entry.Transcript = statBackfillStamp(path)
	}
	return entry
}

func statBackfillStamp(path string) backfillStamp {
	stamp, ok := statContextFile(path)
	if !ok {
		return backfillStamp{}
	}
	return backfillStamp{Size: stamp.size, ModTime: stamp.modTimeUnixNano}
}

func isDirectory(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func carryOverBackfillEntries(next, previous map[string]backfillIndexEntry, ids []string) {
	for _, id := range ids {
		if entry, ok := previous[id]; ok {
			next[id] = entry
		}
	}
}

// loadBackfillIndex 读不到或格式不认识都当作空索引：索引只是派生缓存，丢了只是多判定一遍。
func loadBackfillIndex(root string) map[string]backfillIndexEntry {
	body, err := os.ReadFile(filepath.Join(root, transcriptBackfillIndexName))
	if err != nil {
		return map[string]backfillIndexEntry{}
	}
	var index backfillIndexFile
	if json.Unmarshal(body, &index) != nil || index.Version != transcriptBackfillIndexVersion || index.Conversations == nil {
		return map[string]backfillIndexEntry{}
	}
	return index.Conversations
}

// saveBackfillIndex 只在内容变化时落盘：稳定状态下一次启动零写入。
func saveBackfillIndex(root string, previous, next map[string]backfillIndexEntry) error {
	if maps.Equal(previous, next) {
		return nil
	}
	_, err := writeJSONFileAtomicCompact(filepath.Join(root, transcriptBackfillIndexName), backfillIndexFile{
		Version: transcriptBackfillIndexVersion, Conversations: next,
	})
	return err
}
