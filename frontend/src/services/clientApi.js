import {
  ActivateLicense,
  DeactivateLicense,
  DisconnectCursorAccount,
  DiscoverProviderModels,
  GetClientUIStatus,
  GetCursorAccountStatus,
  GetLicenseStatus,
  GetModelAdapterTestResults,
  GetState,
  LoadUserConfig,
  OpenLicenseRenewalPage,
  RefreshLicense,
  ReleaseLicenseDevice,
  SaveUserConfig,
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
} from "@bindings/cursor/internal/bridge/windowservice.js";

const API_LOG_PREFIX = "[clientApi]";

function logSuccess(name, payload, result) {
  console.log(`${API_LOG_PREFIX} ${name} response`, {
    payload,
    result,
  });
}

function logError(name, payload, error) {
  console.error(`${API_LOG_PREFIX} ${name} error`, {
    payload,
    error,
  });
}

function withApiLogging(name, payload, runner) {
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

export function getProxyState() {
  return withApiLogging("GetState", undefined, () => GetState());
}

export function getClientUIStatus() {
  return withApiLogging("GetClientUIStatus", undefined, () => GetClientUIStatus());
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
