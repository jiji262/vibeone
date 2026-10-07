function asText(value) {
  return typeof value === "string" ? value : "";
}

// 把 ProxyState 中 config.yaml 的健康字段整理成横幅需要的形状;字段缺失视为健康(旧后端不下发)。
// archivedPath:显式保存覆盖了无法加载的原文时留下的副本路径,保留到应用重启。
export function configHealthFromState(state) {
  const source = state && typeof state === "object" ? state : {};
  return {
    degraded: source.configDegraded === true,
    error: asText(source.configError),
    backupPath: asText(source.configBackupPath),
    archivedPath: asText(source.configArchivedPath),
  };
}

// 降级 → 恢复这一跳:界面上是降级期间沿用的配置(启动期为默认配置),与磁盘上刚修好的那份不同。
export function configRecovered(previous, next) {
  return previous?.degraded === true && next?.degraded !== true;
}

// createRecoveryReload 管「待重载」标记:mark 置标记并在后台发起一次完整重载,成功后清标记;
// settle 在有标记时等重载完成,失败则抛错并保留标记,下次 settle 重试。
export function createRecoveryReload(reload) {
  let pending = false;
  let inflight = null;
  function settle() {
    if (!pending) {
      return Promise.resolve();
    }
    inflight ??= reload()
      .then(() => {
        pending = false;
      })
      .finally(() => {
        inflight = null;
      });
    return inflight;
  }
  return {
    get pending() {
      return pending;
    },
    mark() {
      pending = true;
      void settle().catch(() => {});
    },
    settle,
  };
}
