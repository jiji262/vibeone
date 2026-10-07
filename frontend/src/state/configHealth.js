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
