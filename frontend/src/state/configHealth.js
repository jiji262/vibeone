// 把 ProxyState 中 config.yaml 的健康字段整理成横幅需要的形状;字段缺失视为健康(旧后端不下发)。
export function configHealthFromState(state) {
  const source = state && typeof state === "object" ? state : {};
  return {
    degraded: source.configDegraded === true,
    error: typeof source.configError === "string" ? source.configError : "",
    backupPath: typeof source.configBackupPath === "string" ? source.configBackupPath : "",
  };
}
