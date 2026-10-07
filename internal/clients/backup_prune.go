package clients

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"

	"cursor/internal/appdata"
	"cursor/internal/logger"
)

const (
	// clientBackupKeepPerGroup 是每组(同一受管文件)保留的最近备份份数。
	clientBackupKeepPerGroup = 10
	// clientSnapshotArchiveKeep 是每个快照名保留的归档份数;归档只在异常路径产生,上限单独放宽。
	clientSnapshotArchiveKeep = 20
	// clientBackupPruneBatch 是单趟最多删除的份数:升级后首趟可能面对大量旧备份,分摊到后续调用。
	clientBackupPruneBatch = 64
	// backupSortKeyWidth 把十进制时间戳左补零到同宽,让字典序等于数值序。
	backupSortKeyWidth = 20
)

// backupGroup 是一组可互相替代的备份:match 命中时返回字典序即新旧序的排序键。
type backupGroup struct {
	pattern *regexp.Regexp
	keep    int
}

func (group backupGroup) match(name string) (string, bool) {
	found := group.pattern.FindStringSubmatch(name)
	if found == nil {
		return "", false
	}
	return fmt.Sprintf("%0*s", backupSortKeyWidth, found[1]), true
}

// tagBackupGroup 对应 backupFile 的 <tag>-<UnixNano>.bak。
func tagBackupGroup(tag string) backupGroup {
	return backupGroup{pattern: regexp.MustCompile(`^` + regexp.QuoteMeta(tag) + `-(\d{1,19})\.bak$`), keep: clientBackupKeepPerGroup}
}

// snapshotBackupGroup 对应 backupSnapshots 的 <stamp>-<index>-<basename>。按 (index, basename)
// 分组:Claude 桌面 App 两个根配置同名,只按 basename 会把两份不同文件的备份混成一组。
func snapshotBackupGroup(index int, basename string) backupGroup {
	pattern := fmt.Sprintf(`^(\d{8}-\d{6}\.\d{3})-%d-%s$`, index, regexp.QuoteMeta(basename))
	return backupGroup{pattern: regexp.MustCompile(pattern), keep: clientBackupKeepPerGroup}
}

// archiveBackupGroup 对应被挪走的旧快照;前缀与上面两种都不相交,备份清理永远碰不到它。
func archiveBackupGroup(snapshotName string) backupGroup {
	pattern := `^` + regexp.QuoteMeta(snapshotArchivePrefix+snapshotName) + `-(\d{1,19})$`
	return backupGroup{pattern: regexp.MustCompile(pattern), keep: clientSnapshotArchiveKeep}
}

// pruneClientBackups 只删 dir 里命中该组命名、且是普通文件的最旧条目。尽力而为:
// 任何失败只记日志,不阻断接管或恢复。
func pruneClientBackups(dir string, group backupGroup) {
	names, err := listRegularBackups(dir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			logger.Errorf("列出客户端备份目录失败 dir=%s err=%v", dir, err)
		}
		return
	}
	keys := map[string]string{}
	var members []string
	for _, name := range names {
		if key, ok := group.match(name); ok {
			keys[name] = key
			members = append(members, name)
		}
	}
	excess := min(len(members)-group.keep, clientBackupPruneBatch)
	if excess <= 0 {
		return
	}
	sort.Slice(members, func(left, right int) bool { return keys[members[left]] < keys[members[right]] })
	for _, name := range members[:excess] {
		if err := unlinkBackup(dir, name); err != nil && !errors.Is(err, os.ErrNotExist) {
			logger.Errorf("清理旧客户端备份失败 name=%s err=%v", name, err)
		}
	}
}

// listRegularBackups 只取 Name() 与目录项自带的类型位(Type()),绝不调 Info():
// secure 分支的 DirEntry 挂在展示名上,Info() 会按展示名重新 lstat 而必然失败。
func listRegularBackups(dir string) ([]string, error) {
	var (
		entries []os.DirEntry
		err     error
	)
	if relative, ok := usageRelativePath(dir); ok {
		entries, err = appdata.SecureReadDir(relative)
	} else {
		entries, err = os.ReadDir(dir)
	}
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.Type().IsRegular() {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}

// unlinkBackup 删除单个备份。usage 根下用 SecureUnlink:不钉 inode、不要求可写,
// 只读或 0000 权限的旧备份同样删得掉(SecureRemove 的 O_RDWR 会把它们误判为失败)。
func unlinkBackup(dir string, name string) error {
	if relative, ok := usageRelativePath(dir); ok {
		return appdata.SecureUnlink(filepath.Join(relative, name))
	}
	return os.Remove(filepath.Join(dir, name))
}
