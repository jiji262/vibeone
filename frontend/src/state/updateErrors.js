// 更新失败的可读原因。errorCode 闭集只在 Go 侧定义（internal/updater/error_codes.go），
// 这里只做映射；认不出或缺失 errorCode（旧载荷）时照旧只显示原始串。
const UPDATE_ERROR_REASONS = {
  manifest_unreachable: "连不上更新服务器，请检查网络或代理后重试。",
  manifest_not_found: "找不到发布信息（仓库未公开或还没有发布）。",
  manifest_invalid: "更新信息格式不正确，暂时无法更新。",
  no_platform_asset: "新版本没有提供适用于当前系统的安装包。",
  checksum_missing: "更新信息缺少安装包校验值，为安全起见已停止更新。",
  checksum_mismatch: "下载的安装包校验不通过，可能已损坏或被替换，已丢弃。",
  download_stalled: "下载长时间没有进展，已中止，请检查网络后重试。",
  download_failed: "安装包下载失败，请稍后重试。",
  disk_write_failed: "安装包写不进磁盘，请检查磁盘空间或临时目录权限。",
  install_spawn_failed: "没能启动安装程序，更新没有执行。",
};

const PREVIOUS_INSTALL_FAILED = "previous_install_failed";

function updateErrorReason(code, appVersion) {
  if (code === PREVIOUS_INSTALL_FAILED) {
    return `上次更新未能完成，当前仍是 v${appVersion || "..."}。安装日志见 logs/update.log。`;
  }
  // 构建目标含 safari13，不用 Object.hasOwn。
  return Object.prototype.hasOwnProperty.call(UPDATE_ERROR_REASONS, code) ? UPDATE_ERROR_REASONS[code] : "";
}

// describeUpdateError 返回更新失败弹窗的正文：可读原因在前，原始串作详情附后。
export function describeUpdateError({ code, error, appVersion } = {}) {
  const detail = String(error || "").trim();
  const reason = updateErrorReason(String(code || ""), appVersion);
  if (!reason) {
    return detail;
  }
  if (!detail) {
    return String(reason);
  }
  return [reason, "", `详情：${detail}`].join("\n");
}
