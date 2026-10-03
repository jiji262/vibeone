package realtime

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// quarantineGroup 是隔离区的淘汰单位:一次 schema 隔离产生的整组文件,
// 或一个历史坏尾 .corrupt 文件(它自己就是一组)。
type quarantineGroup struct {
	name     string
	bytes    int64
	modified time.Time
	files    []string
}

// quarantineUsage 不带 Locked 后缀是有意的:包级统计路径(下一个任务)不持锁也会调它,
// 它只读目录、不改状态。分组与计量一律按磁盘上实际存在的文件计算,不读 manifest 内容——
// 中途失败的组,其 manifest 会列出没能挪进来的文件,manifest 记账并不可靠。
func (wal *segmentWAL) quarantineUsage() (int64, []quarantineGroup, error) {
	entries, err := wal.fsReadSubdir(quarantineDirName)
	if err != nil {
		return 0, nil, err
	}
	byName := map[string]*quarantineGroup{}
	var total int64
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		// entry.Info() 在 secure 分支下会按 os.NewFile 赋的展示名重新 lstat,
		// 那是相对 usage 根的路径而非进程 CWD,直接调必定 ENOENT——必须走
		// wal.fileInfo,它按 secure/非 secure 分别用 fd 相对路径或绝对路径打开。
		info, infoErr := wal.fileInfo(filepath.Join(wal.root, quarantineDirName, entry.Name()))
		name := quarantineGroupName(entry.Name())
		group := byName[name]
		if group == nil {
			group = &quarantineGroup{name: name}
			byName[name] = group
		}
		group.files = append(group.files, entry.Name())
		if infoErr != nil {
			// 隔离区按设计是可见、可由用户直接删除的目录:条目可能在 ReadDir 之后被删掉,
			// 也可能是悬空符号链接或权限受限而打不开。读不到元数据只影响它自己的计量,
			// 让它把整个 spool 的打开判成失败是本末倒置。但它仍然要进组——被跳过的条目
			// 既不计入用量、也永远轮不到淘汰,会变成隔离区里删不掉的常驻残留。
			// 按 0 字节计量,mtime 留零值让这一组排在最前,先被淘汰清掉。
			continue
		}
		group.bytes += info.Size()
		if info.ModTime().After(group.modified) {
			group.modified = info.ModTime()
		}
		total += info.Size()
	}
	groups := make([]quarantineGroup, 0, len(byName))
	for _, group := range byName {
		groups = append(groups, *group)
	}
	sort.Slice(groups, func(a, b int) bool { return groups[a].modified.Before(groups[b].modified) })
	return total, groups, nil
}

// quarantineGroupName 把一组文件折回组名:schema 隔离用 "schema-<uuid>" 前缀,
// 历史坏尾文件没有组名,各自成组。
func quarantineGroupName(fileName string) string {
	if index := strings.Index(fileName, "--"); index > 0 {
		return fileName[:index]
	}
	if index := strings.Index(fileName, ".manifest"); index > 0 {
		return fileName[:index]
	}
	return fileName
}

// evictQuarantineLocked 把隔离区压回上限内,按最旧优先整组删除;keep 是本次刚产生的组,
// 永不删除——刚挪走就删等于没有「只挪不删」。
func (wal *segmentWAL) evictQuarantineLocked(keep string) error {
	return wal.evictQuarantineForLocked(keep, 0)
}

// evictQuarantineForLocked 在淘汰时额外为「本次即将写入的 reserve 字节」腾空间。
// reserve=0 是写入之后的常规淘汰;reserve>0 用在写入之前——只按当前占用淘汰的话,
// 隔离区一贴近上限就再也写不进新的隔离产物,等于「满了就再也进不去」。
//
// 上限未初始化(<=0)时直接返回 nil:一些既有测试手工构造 &segmentWAL{...} 零值字面量,
// 不会经过 openSegmentWAL/openSecureSegmentWAL 补默认值,零值上限会把隔离区整个删光。
func (wal *segmentWAL) evictQuarantineForLocked(keep string, reserve int64) error {
	if wal.quarantineLimit <= 0 || wal.quarantineGroupLimit <= 0 {
		return nil
	}
	total, groups, err := wal.quarantineUsage()
	if err != nil {
		return err
	}
	count := int64(len(groups))
	for _, group := range groups {
		if total+reserve <= wal.quarantineLimit && count <= wal.quarantineGroupLimit {
			return nil
		}
		if group.name == keep {
			continue
		}
		removed, err := wal.removeQuarantineGroupLocked(group)
		if err != nil {
			return err
		}
		if !removed {
			// 被拒的组可能已经删掉了前几个文件才撞上拒绝,内存里的 total/count 就此虚高。
			// 拿着虚高的账继续删,会把本该留下的更新的组也删掉,收尾还会报一条假的「仍超上限」。
			// 重新按磁盘计量,代价只在罕见的被拒路径上付。
			var current []quarantineGroup
			if total, current, err = wal.quarantineUsage(); err != nil {
				return err
			}
			count = int64(len(current))
			continue
		}
		total -= group.bytes
		count--
	}
	// 循环跑完仍超上限:保留组自己就超限,或除它以外已经没得删。spec §4.1 要求保留数据
	// 并写 warn 日志——realtime 不导入 logger,只把事实交给观察者,由 internal/app 落日志。
	if total+reserve > wal.quarantineLimit || count > wal.quarantineGroupLimit {
		notifyQuarantine(QuarantineEvent{Spool: wal.eventSpoolName(), Group: keep,
			Bytes: total, Kind: QuarantineKindRetained})
	}
	return nil
}

// removeQuarantineGroupLocked 删掉一整组,返回它是否真的删成了。
// 错误分级:文件已不在(用户自己清理过)按成功;权限被拒(EPERM/EACCES)是用户把隔离区
// 设成只读这类本地状态,不该让整个 spool 打不开——发 blocked 事件让调用方跳过这一组;
// 其余(EIO 等)是真故障,照旧冒泡。
func (wal *segmentWAL) removeQuarantineGroupLocked(group quarantineGroup) (bool, error) {
	for _, file := range group.files {
		err := wal.fsRemoveQuarantineEntry(filepath.Join(wal.root, quarantineDirName, file))
		switch {
		case err == nil || os.IsNotExist(err):
		case errors.Is(err, fs.ErrPermission):
			notifyQuarantine(QuarantineEvent{Spool: wal.eventSpoolName(), Group: group.name,
				Files: len(group.files), Bytes: group.bytes, Kind: QuarantineKindBlocked})
			return false, nil
		default:
			return false, err
		}
	}
	// 淘汰不携带 schema 归属(隔离组早已按文件名折叠,不再区分原始 schema)。
	notifyQuarantine(QuarantineEvent{Spool: wal.eventSpoolName(), Group: group.name,
		Files: len(group.files), Bytes: group.bytes, Kind: QuarantineKindEvicted})
	return true, nil
}

// reserveQuarantineBudget 在写入隔离产物之前为它腾出 required 字节:放不下就先淘汰一次。
// 腾不出来不是失败——隔离区超额是「保留数据 + 告警」的软状态,见下方注释。
// 上限未初始化(<=0)时直接跳过,与 evictQuarantineForLocked 的零值守卫对称。
func (wal *segmentWAL) reserveQuarantineBudget(required int64) error {
	if wal.quarantineLimit <= 0 {
		return nil
	}
	used, _, err := wal.quarantineUsage()
	if err != nil {
		return err
	}
	if used+required <= wal.quarantineLimit {
		return nil
	}
	// 淘汰之后仍放不下,结论与写入后的淘汰保持一致:隔离区超额保留、继续跑,
	// retained 告警由 evictQuarantineForLocked 发出。这里若返回容量错误,对 capture 就是
	// Irrecoverable —— 坏尾隔离跑在 fsTruncate 之前,坏尾清不掉,spool 从此永远打不开、
	// 重启也不自愈,正好与隔离功能「隔离掉坏数据让 spool 继续可用」相反。
	return wal.evictQuarantineForLocked("", required)
}
