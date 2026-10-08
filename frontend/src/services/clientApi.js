import {
  ActivateLicense,
  ApplyClientTakeover,
  DeactivateLicense,
  DetectClientDrift,
  DisconnectCursorAccount,
  DiscoverProviderModels,
  ExportConfig,
  GetClientUIStatus,
  GetCursorAccountStatus,
  GetCursorCAStatus,
  GetLicenseStatus,
  GetLaunchResidue,
  GetLocalAccountStatus,
  GetManagedFootprint,
  GetModelAdapterTestResults,
  GetNetworkProxySettings,
  GetRecentRequestSummaries,
  GetState,
  ImportClientProviderDraft,
  InstallCursorCA,
  ListClientStates,
  ListConfigRestorePoints,
  LoadUserConfig,
  OpenLicenseRenewalPage,
  PreviewClientRestore,
  RefreshLicense,
  ReleaseLicenseDevice,
  RemoveCursorCA,
  ResolveModelCapabilities,
  RestoreAllManaged,
  RestoreClientTakeover,
  RestoreClientTakeoverWithPolicy,
  RestoreConfigRestorePoint,
  SaveUserConfig,
  SetNetworkProxySettings,
  StartCursorAccountLogin,
  StartProxy,
  StopProxy,
  TestModelAdapter,
} from "@bindings/cursor/internal/bridge/proxyservice.js";
import { GetHomeMetricsSummary } from "@bindings/cursor/internal/bridge/metricsservice.js";
import {
  CheckForUpdates,
  GetAppVersion,
  InstallReadyUpdate,
  GetModelEditorContext,
  OpenConfigWindow,
  OpenHistoryWindow,
  OpenModelConfigWindow,
  OpenModelEditorWindow,
  ReportFrontendError,
} from "@bindings/cursor/internal/bridge/windowservice.js";

const API_LOG_PREFIX = "[clientApi]";

export function logSuccess(name, payload, result) {
  console.log(`${API_LOG_PREFIX} ${name} response`, {
    payload,
    result,
  });
}

export function logError(name, payload, error) {
  console.error(`${API_LOG_PREFIX} ${name} error`, {
    payload,
    error,
  });
}

export function withApiLogging(name, payload, runner) {
  return Promise.resolve()
    .then(() => runner())
    .then((result) => {
      logSuccess(name, payload, result);
      return result;
    })
    .catch((error) => {
      logError(name, payload, error);
      throw error;
    });
}

export function loadUserConfig() {
  return withApiLogging("LoadUserConfig", undefined, () => LoadUserConfig());
}

export function saveUserConfig(payload) {
  return withApiLogging("SaveUserConfig", payload, () => SaveUserConfig(payload));
}

export function getCursorAccountStatus() {
  return withApiLogging("GetCursorAccountStatus", undefined, () => GetCursorAccountStatus());
}

export function startCursorAccountLogin() {
  return withApiLogging("StartCursorAccountLogin", undefined, () => StartCursorAccountLogin());
}

export function disconnectCursorAccount() {
  return withApiLogging("DisconnectCursorAccount", undefined, () => DisconnectCursorAccount());
}

export function getCursorCAStatus() {
  return withApiLogging("GetCursorCAStatus", undefined, () => GetCursorCAStatus());
}

export function installCursorCA() {
  return withApiLogging("InstallCursorCA", undefined, () => InstallCursorCA());
}

export function removeCursorCA() {
  return withApiLogging("RemoveCursorCA", undefined, () => RemoveCursorCA());
}

export function getProxyState() {
  return withApiLogging("GetState", undefined, () => GetState());
}

// 纯计算：留空的上下文窗口 / 最大输出在 Cursor 路径上的生效值与来源，入参不含密钥。
export function resolveModelCapabilities(queries) {
  return withApiLogging("ResolveModelCapabilities", queries, () => ResolveModelCapabilities(queries));
}

export function getNetworkProxySettings() {
  return withApiLogging("GetNetworkProxySettings", undefined, () => GetNetworkProxySettings());
}

// console 只记模式:被拒绝的输入可能带账号密码,不原样写进日志。
export function setNetworkProxySettings(settings) {
  return withApiLogging("SetNetworkProxySettings", { mode: settings?.mode }, () => SetNetworkProxySettings(settings));
}

// 导出包不含凭据;保存框由 Go 侧弹出、直接写文件,这里只拿回写入路径。
export function exportConfig() {
  return withApiLogging("ExportConfig", undefined, () => ExportConfig());
}

export function listConfigRestorePoints() {
  return withApiLogging("ListConfigRestorePoints", undefined, () => ListConfigRestorePoints());
}

export function restoreConfigRestorePoint(id) {
  return withApiLogging("RestoreConfigRestorePoint", { id }, () => RestoreConfigRestorePoint(id));
}

export function getClientUIStatus() {
  return withApiLogging("GetClientUIStatus", undefined, () => GetClientUIStatus());
}

export function getRecentRequestSummaries(clientID) {
  // 摘要已在 Go 侧脱敏(不含正文、URL query 与密钥),可走常规日志。
  return withApiLogging("GetRecentRequestSummaries", { clientID }, () => GetRecentRequestSummaries(clientID));
}

export function getLocalAccountStatus() {
  // AccountState 不含任何 token 原文（契约保证），可走常规日志。
  return withApiLogging("GetLocalAccountStatus", undefined, () => GetLocalAccountStatus());
}

export function applyClientTakeover(clientID) {
  return withApiLogging("ApplyClientTakeover", { clientID }, () => ApplyClientTakeover(clientID));
}

export function restoreClientTakeover(clientID) {
  return withApiLogging("RestoreClientTakeover", { clientID }, () => RestoreClientTakeover(clientID));
}

export function restoreClientTakeoverWithPolicy(clientID, policy) {
  return withApiLogging("RestoreClientTakeoverWithPolicy", { clientID, policy }, () => RestoreClientTakeoverWithPolicy(clientID, policy));
}

// previewClientRestore:停用接管前预演会保留下来的外部修改(只有键名,不含取值)。
export function previewClientRestore(clientID) {
  return withApiLogging("PreviewClientRestore", { clientID }, () => PreviewClientRestore(clientID));
}

export function detectClientDrift(clientID) {
  return withApiLogging("DetectClientDrift", { clientID }, () => DetectClientDrift(clientID));
}

// getClientTakeoverStates：桥接返回 ClientTakeoverState 数组，这里转 map[clientId]，
// UI 层按客户端取态而不感知数组形状（适配点内消化，契约变动只改本文件）。
export function getClientTakeoverStates() {
  return withApiLogging("ListClientStates", undefined, () => ListClientStates()).then((states) => {
    const byId = {};
    for (const state of Array.isArray(states) ? states : []) {
      if (state?.clientId) byId[state.clientId] = state;
    }
    return byId;
  });
}

export function importClientProviderDraft(clientID) {
  // 不走 withApiLogging：草稿含客户端现有密钥明文，console 只记录是否存在。
  return Promise.resolve()
    .then(() => ImportClientProviderDraft(clientID))
    .then((draft) => {
      logSuccess("ImportClientProviderDraft", { clientID }, { ...draft, apiKey: draft?.apiKey ? "***" : "" });
      return draft;
    })
    .catch((error) => {
      logError("ImportClientProviderDraft", { clientID }, error);
      throw error;
    });
}

// 托管清单只有状态与数据目录路径,不含任何配置取值或密钥,可走常规日志。
export function getManagedFootprint() {
  return withApiLogging("GetManagedFootprint", undefined, () => GetManagedFootprint());
}

export function getLaunchResidue() {
  return withApiLogging("GetLaunchResidue", undefined, () => GetLaunchResidue());
}

// restoreAllManaged:全部还原;disableBindings 为真即「卸载前清理」。
export function restoreAllManaged(options) {
  const payload = { disableBindings: Boolean(options?.disableBindings) };
  return withApiLogging("RestoreAllManaged", payload, () => RestoreAllManaged(payload));
}

export function getHomeMetricsSummary() {
  return withApiLogging("GetHomeMetricsSummary", undefined, () => GetHomeMetricsSummary());
}

export function startProxyService() {
  return withApiLogging("StartProxy", undefined, () => StartProxy());
}

export function stopProxyService() {
  return withApiLogging("StopProxy", undefined, () => StopProxy());
}

export function openLogsDirectory() {
  return withApiLogging("OpenHistoryWindow", undefined, () => OpenHistoryWindow());
}

export function openConfigWindow() {
  return withApiLogging("OpenConfigWindow", undefined, () => OpenConfigWindow());
}

export function getAppVersion() {
  return withApiLogging("GetAppVersion", undefined, () => GetAppVersion());
}

export function checkForUpdates() {
  return withApiLogging("CheckForUpdates", undefined, () => CheckForUpdates());
}

export function installReadyUpdate() {
  return withApiLogging("InstallReadyUpdate", undefined, () => InstallReadyUpdate());
}

export function openModelConfig() {
  return withApiLogging("OpenModelConfigWindow", undefined, () => OpenModelConfigWindow());
}

export function openModelEditor(index, adapterJSON) {
  return withApiLogging("OpenModelEditorWindow", { index, adapterJSON }, () =>
    OpenModelEditorWindow(index, adapterJSON),
  );
}

// 不走 withApiLogging:载荷就是错误本身,失败由 errorReport 吞掉,不再往 console 写一遍。
export function reportFrontendError(report) {
  return ReportFrontendError(report);
}

export function getModelEditorContext() {
  return withApiLogging("GetModelEditorContext", undefined, () => GetModelEditorContext());
}

export function testModelAdapter(adapter) {
  return TestModelAdapter(adapter).then(
    (result) => {
      logSuccess("TestModelAdapter", adapter, result);
      return result;
    },
    (error) => {
      logError("TestModelAdapter", adapter, error);
      throw error;
    },
  );
}

export function getModelAdapterTestResults() {
  return withApiLogging("GetModelAdapterTestResults", undefined, () =>
    GetModelAdapterTestResults(),
  );
}

export function discoverProviderModels(provider) {
  return withApiLogging("DiscoverProviderModels", {
    ...provider,
    apiKey: provider?.apiKey ? "***" : "",
    customHeadersJSON: provider?.customHeadersJSON ? "***" : "",
  }, () => DiscoverProviderModels(provider));
}

export function getLicenseStatus() {
  return withApiLogging("GetLicenseStatus", undefined, () => GetLicenseStatus());
}

export function activateLicense(code) {
  // 激活码本身不写进日志，避免明文外泄。
  return withApiLogging("ActivateLicense", { code: "***" }, () => ActivateLicense({ code }));
}

export function refreshLicense() {
  return withApiLogging("RefreshLicense", undefined, () => RefreshLicense());
}

export function deactivateLicense() {
  return withApiLogging("DeactivateLicense", undefined, () => DeactivateLicense());
}

export function releaseLicenseDevice(code, deviceId) {
  return withApiLogging("ReleaseLicenseDevice", { code: "***", deviceId }, () =>
    ReleaseLicenseDevice({ code, deviceId }),
  );
}

export function openLicenseRenewalPage() {
  return withApiLogging("OpenLicenseRenewalPage", undefined, () => OpenLicenseRenewalPage());
}
