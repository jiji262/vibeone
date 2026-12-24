package client

import (
	"context"
	"errors"
	"fmt"
	goruntime "runtime"
	"strings"
	"time"

	"cursor/internal/certs"
	"cursor/internal/cursor"
	"cursor/internal/logger"
)

// dedupeFingerprints 合并 legacy 与 orphan 指纹并去重，保持顺序（legacy 优先）。
//
// 同一张证书可能同时落进 LegacyShared（按 SHA1 匹配旧共享 CA 表）与 Orphans
// （按 CN 匹配 ListOurCACerts）：只要某张待轮换的旧共享 CA 恰好与
// certs.CASubjectCommonName 同名，两条判定就会同时命中。不去重就会在变更集里
// 出现两次，第二次 delete-certificate/-delstore 对着已经删掉的指纹执行，报
// 「item not found」失败，把一次纯清理成功的操作冒泡成「移除失败」。
func dedupeFingerprints(legacy, orphans []string) []string {
	seen := make(map[string]struct{}, len(legacy)+len(orphans))
	out := make([]string, 0, len(legacy)+len(orphans))
	for _, group := range [][]string{legacy, orphans} {
		for _, fingerprint := range group {
			if _, ok := seen[fingerprint]; ok {
				continue
			}
			seen[fingerprint] = struct{}{}
			out = append(out, fingerprint)
		}
	}
	return out
}

// collectCursorCAStatus 采集证书状态。只读，不改动任何系统状态。
func (s *ProxyService) collectCursorCAStatus(ctx context.Context) CursorCAStatus {
	status := CursorCAStatus{
		Platform:  goruntime.GOOS,
		Supported: trustOps.PlatformSupportsCAInstall(),
	}
	if !status.Supported {
		return status.withDerivedState()
	}

	fingerprint, err := certs.FingerprintSHA256(s.caCertPEM)
	if err != nil {
		status.ProbeFailed = true
		status.LastError = fmt.Sprintf("计算当前 CA 指纹失败: %v", err)
		return status.withDerivedState()
	}
	status.Fingerprint = fingerprint
	status.NotAfter = certs.NotAfterRFC3339(s.caCertPEM)

	currentSHA1, err := certs.FingerprintSHA1(s.caCertPEM)
	if err != nil {
		status.ProbeFailed = true
		status.LastError = fmt.Sprintf("计算当前 CA SHA-1 失败: %v", err)
		return status.withDerivedState()
	}

	commonName, err := certs.SubjectCommonName(s.caCertPEM)
	if err != nil {
		status.ProbeFailed = true
		status.LastError = fmt.Sprintf("读取当前 CA 名称失败: %v", err)
		return status.withDerivedState()
	}
	installed, err := trustOps.ListOurCACerts(ctx, commonName)
	if err != nil {
		status.ProbeFailed = true
		status.LastError = fmt.Sprintf("枚举信任库失败: %v", err)
		return status.withDerivedState()
	}
	for _, item := range installed {
		if strings.EqualFold(item.FingerprintSHA1, currentSHA1) {
			status.Trusted = true
			continue
		}
		status.Orphans = append(status.Orphans, item.FingerprintSHA1)
	}
	status.LegacyShared = trustOps.InstalledLegacySharedCAs(ctx)
	return status.withDerivedState()
}

// GetCursorCAStatus 是给 bridge 的只读入口，带 3 秒 TTL 缓存。
//
// 禁止把它挂进 GetState / emitState：那是 10 秒心跳，
// 等于每 10 秒 fork 一个 security / certutil 子进程。
//
// 只服务展示：启动门禁走 lifecycle_start.go 对 collectCursorCAStatus 的直调，
// 不经过这个入口，所以这里返回略旧的值不影响任何判定。
//
// 用 certMu.TryLock() 而不是 Lock()：EnsureCursorCATrust / RemoveCursorCATrust
// 可能阻塞在系统授权框上（用户不作为可无限久）。状态查询绝不能继承那个阻塞时长——
// 否则前端一次证书状态轮询会挂到用户处理完对话框为止。
func (s *ProxyService) GetCursorCAStatus() CursorCAStatus {
	if cached, ok := s.freshCachedCAStatus(); ok {
		return cached
	}

	if !s.certMu.TryLock() {
		// 有安装/移除正在跑：不等锁，把已有缓存（哪怕过期）交出去；
		// 完全没缓存过就退化成一个不误导的占位态——不设 ProbeFailed，
		// 那会让 UI 显示「无法检测证书状态」，与「操作正在进行」是两回事。
		s.caStatusMu.Lock()
		defer s.caStatusMu.Unlock()
		if s.caStatusCache != nil {
			return *s.caStatusCache
		}
		return CursorCAStatus{
			Platform:  goruntime.GOOS,
			Supported: trustOps.PlatformSupportsCAInstall(),
			LastError: "证书操作进行中，状态稍后刷新",
		}.withDerivedState()
	}
	status := s.collectCursorCAStatus(context.Background())
	s.certMu.Unlock()

	s.caStatusMu.Lock()
	s.caStatusCache = &status
	s.caStatusAt = time.Now()
	s.caStatusMu.Unlock()
	return status
}

// freshCachedCAStatus 返回仍在 3 秒 TTL 内的缓存值。
func (s *ProxyService) freshCachedCAStatus() (CursorCAStatus, bool) {
	s.caStatusMu.Lock()
	defer s.caStatusMu.Unlock()
	if time.Since(s.caStatusAt) < 3*time.Second && s.caStatusCache != nil {
		return *s.caStatusCache, true
	}
	return CursorCAStatus{}, false
}

// invalidateCAStatusCache 使 GetCursorCAStatus 的缓存失效。
func (s *ProxyService) invalidateCAStatusCache() {
	s.caStatusMu.Lock()
	s.caStatusCache = nil
	s.caStatusMu.Unlock()
}

// EnsureCursorCATrust 是「持久信任」单元，只由用户显式点击驱动。
//
// 四步复合操作，缺一不可：落盘 → 一个变更集（清 legacy + 清孤儿 + 强制安装）→
// 补写代理设置 → 重新探测。清理与安装合成一个变更集，是为了让 Windows 用一次
// UAC 授权把三件事做完（Windows 不能在启动时静默弹 UAC，见 spec §2.1）。
func (s *ProxyService) EnsureCursorCATrust(ctx context.Context) (CursorCAStatus, error) {
	s.certMu.Lock()
	defer s.certMu.Unlock()
	// 无论成功/失败/哪个分支返回，本机证书状态都可能已变化：
	// 让下一次 GetCursorCAStatus 强制重新探测，而不是命中 3 秒内的旧缓存。
	// caStatusCache 由独立的 caStatusMu 保护，不与 certMu 混用。
	defer s.invalidateCAStatusCache()
	if s.quitting.Load() {
		return s.collectCursorCAStatus(ctx), fmt.Errorf("应用正在退出，已取消证书操作")
	}

	s.caFileMu.Lock()
	caCertPath, err := trustOps.EnsureCACertFile(s.caCertPEM, s.caFilePath)
	if err == nil {
		s.caFilePath = caCertPath
	}
	s.caFileMu.Unlock()
	if err != nil {
		return s.collectCursorCAStatus(ctx), fmt.Errorf("ensure ca cert file: %w", err)
	}

	before := s.collectCursorCAStatus(ctx)
	// 清残留与安装打包成一个变更集下发：编排层不该知道某个平台能不能批量。
	// 自己循环调用 Remove 再调用 Install，在 Windows 上是 N+1 次 UAC，
	// 而用户在第 N 次点取消时信任库已被削掉一半、新证书还没装上。
	change := cursor.TrustChangeSet{
		RemoveFingerprints: dedupeFingerprints(before.LegacyShared, before.Orphans),
		InstallCertPEM:     s.caCertPEM,
		InstallCertPath:    caCertPath,
	}

	if s.quitting.Load() {
		return s.collectCursorCAStatus(ctx), fmt.Errorf("应用正在退出，已取消证书操作")
	}
	if err := trustOps.ApplyTrustChanges(ctx, change); err != nil {
		return s.collectCursorCAStatus(ctx), err
	}
	status := s.collectCursorCAStatus(ctx)
	if status.ProbeFailed {
		return status, fmt.Errorf("安装后验证证书状态失败: %s", status.LastError)
	}
	if !status.Trusted {
		return status, fmt.Errorf("安装后未检测到当前证书，请重新安装。")
	}
	if err := s.applyProxySettingsAfterInstall(); err != nil {
		status.LastError = err.Error()
	}
	return status, nil
}

// applyProxySettingsAfterInstall 在安装成功后补写 Cursor 代理设置。
//
// 没有这一步，首次使用的主路径实际不生效：启动时门禁判未信任 → 跳过写设置；
// 用户随后点「安装证书」成功 → 界面显示「转发中」，而 settings.json 里既没有
// http.proxy 也没有 NODE_EXTRA_CA_CERTS，Cursor 仍直连官方。
// 宣称接管而实际没接管，比什么都不显示更糟。
//
// 服务没在跑时不写：那会让 settings.json 指向一个没在监听的端口。
//
// 写入失败不回滚已安装的证书，通过本次返回值提示用户处理配置冲突。
//
// 锁序：本函数在 certMu 内调用，ApplyCursorProxySettings 只取 caFileMu
// （已核实它不碰 lifecycleMu），与 EnsureCursorCATrust 自己的 certMu → caFileMu
// 顺序一致，不构成新的锁序。
func (s *ProxyService) applyProxySettingsAfterInstall() error {
	if !trustOps.ProxyRunning(s) {
		logger.Infof("证书已安装，但服务未运行：跳过写 Grok Build 代理设置")
		return nil
	}
	if err := trustOps.ApplyProxySettings(s); err != nil {
		logger.Errorf("证书已安装，但注入 Grok Build 代理设置失败: %v", err)
		return err
	}
	// 与 syncCursorProxySettings 同一道门：设置写成功了才动登录缓存。
	if err := trustOps.InjectCursorAccount(s); err != nil {
		logger.Errorf("证书已安装，但注入 Grok Build 本地账号失败: %v", err)
	}
	// 停服不等 certMu：写到一半服务停了，停服那边的清理可能已经跑完，这里要自己撤掉，
	// 否则 Cursor 指着没人监听的端口、登录停在占位账号上。停服先停代理再清理，所以写完后查一次就够。
	if trustOps.ProxyRunning(s) {
		return nil
	}
	logger.Infof("证书已安装，但服务在此期间停止：撤掉刚写的 Grok Build 代理设置与登录缓存")
	if err := errors.Join(trustOps.ClearCursorSettings(s), trustOps.RestoreCursorAccount(s)); err != nil {
		logger.Errorf("撤掉 Grok Build 代理设置与登录缓存失败: %v", err)
		return err
	}
	return nil
}

// RemoveCursorCATrust 移除证书。顺序是硬要求：先清代理设置，再删信任。
//
// 反过来会留一个窗口：Cursor 仍指向 127.0.0.1:18080、MITM 仍在跑并用一张
// 不再被信任的根签叶证书 → 用户看到 TLS 报错，而不是「退回官方」。
func (s *ProxyService) RemoveCursorCATrust(ctx context.Context) (CursorCAStatus, error) {
	s.certMu.Lock()
	defer s.certMu.Unlock()
	// 同 EnsureCursorCATrust：移除前后状态必然不同，缓存必须失效。
	defer s.invalidateCAStatusCache()
	// 与 Ensure 对称，外部命令前后各查一次（spec §5）：用户点「移除证书」后
	// 授权框可能久久挂着，期间点退出会置位 quitting 并走完 teardown；
	// 不查就会在 teardown 之后继续清设置、删信任。
	if s.quitting.Load() {
		return s.collectCursorCAStatus(ctx), fmt.Errorf("应用正在退出，已取消证书操作")
	}

	if err := trustOps.ClearCursorSettings(s); err != nil {
		logger.Errorf("移除证书前清理 Grok Build 代理设置失败: %v", err)
	}
	// 「移除证书」承诺的是回到直连官方：登录缓存里若还留着我们注入的假 token，
	// 官方服务端必然拒绝，用户被迫重新登录一次。还原失败只记日志，不阻断移除。
	if err := trustOps.RestoreCursorAccount(s); err != nil {
		logger.Errorf("移除证书时还原 Grok Build 登录缓存失败: %v", err)
	}

	status := s.collectCursorCAStatus(ctx)
	targets := dedupeFingerprints(status.LegacyShared, status.Orphans)
	if current, err := certs.FingerprintSHA1(s.caCertPEM); err == nil {
		targets = append(targets, current)
	}

	if s.quitting.Load() {
		return s.collectCursorCAStatus(ctx), fmt.Errorf("应用正在退出，已取消证书操作")
	}
	// 走批量入口而不是逐个调用 RemoveCACertByFingerprint：Windows 上每个 certutil
	// 调用各弹一次 UAC，N 张残留就是 N 次；编排层不判断能不能合并，交给平台层
	// 自己决定（与 EnsureCursorCATrust 同一条道理）——Windows 上合并成一次提权，
	// darwin 上 ApplyTrustChanges 仍逐个执行（security 命令一次只接受一个证书文件）。
	err := trustOps.ApplyTrustChanges(ctx, cursor.TrustChangeSet{RemoveFingerprints: targets})
	// 不删 ~/.vibeone/data/ 下的 ca.crt / ca.key：那是应用自己的资产，
	// 删了下次启动会重新生成，反而产生新的孤儿。
	return s.collectCursorCAStatus(ctx), err
}
