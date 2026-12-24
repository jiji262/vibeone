// 三条接入路径(Cursor / Claude Code / Codex)的步骤、「会改动什么」与完成判定。
// 指南页分路区与中继页「开始使用」清单共用这一份,文案只写今天代码成立的事。
// 与 uiClients.js 同规则:零依赖(不 import vue / appState / wails),可被 node --test 直接单测。
// 按平台分支的句子写成两条完整字面量,不拼碎片——每条字面量是一个 i18n 单元。
import { CLIENT_CLAUDE_CODE, CLIENT_CODEX, CLIENT_PROVIDER_TYPE } from "./clientBindings.js";
import { UI_CLIENT_CURSOR, UI_CLIENT_IDS } from "./uiClients.js";

export const ONBOARDING_TOOLS = [...UI_CLIENT_IDS];

const PROTOCOL_ANY = "any";

export const TOOL_PROTOCOL = {
  [UI_CLIENT_CURSOR]: PROTOCOL_ANY,
  [CLIENT_CLAUDE_CODE]: CLIENT_PROVIDER_TYPE[CLIENT_CLAUDE_CODE],
  [CLIENT_CODEX]: CLIENT_PROVIDER_TYPE[CLIENT_CODEX],
};

// 证书判定与 uiClients.cursorCaBlocksRelay 同口径:needs_attention 是「已信任 + 有残留」,链路仍通。
const CA_TRUSTED_STATES = new Set(["ok", "needs_attention"]);

const STEP_DONE = "done";
const STEP_TODO = "todo";

function listOf(value) {
  return Array.isArray(value) ? value : [];
}

function hasEnabledModel(provider) {
  return listOf(provider?.models).some((model) => model?.enabled === true);
}

// enabledModelCount:所有渠道里启用模型的总数。Providers 是权威状态,不依赖 ModelAdapters 这份派生投影。
export function enabledModelCount(providers) {
  return listOf(providers).reduce(
    (total, provider) => total + listOf(provider?.models).filter((model) => model?.enabled === true).length,
    0,
  );
}

// matchingProviderCount:有启用模型且协议匹配的渠道数;Cursor 两种协议都算。
export function matchingProviderCount(toolID, providers) {
  const protocol = TOOL_PROTOCOL[toolID];
  if (!protocol) return 0;
  return listOf(providers).filter(
    (provider) => hasEnabledModel(provider) && (protocol === PROTOCOL_ANY || provider?.type === protocol),
  ).length;
}

// 第一步「添加渠道」:已有匹配渠道时按钮改成「查看渠道」,不再打开新增抽屉。
function providerAction(hasProvider) {
  return hasProvider
    ? { label: "查看渠道", to: "/models" }
    : { label: "添加渠道", to: "/models?edit=-1" };
}

function cursorSteps(isWindows, hasProvider) {
  return [
    {
      key: "provider",
      title: "添加一个渠道",
      body: "在「模型」页填 Base URL 和 Key，拉回模型列表。OpenAI 兼容和 Anthropic 协议的渠道，Grok Build 都能用。",
      action: providerAction(hasProvider),
    },
    {
      key: "cert",
      title: "安装本机根证书",
      body: isWindows
        ? "在 Grok Build 页安装一张系统信任的本机根证书，安装时需要管理员授权。Windows 上这一步还是 Beta。停止服务不会移除它，要移除请到 Grok Build 页。"
        : "在 Grok Build 页安装一张系统信任的本机根证书，安装时需要管理员授权。停止服务不会移除它，要移除请到 Grok Build 页。",
      action: { label: "去安装", to: "/clients/cursor" },
    },
    {
      key: "restart",
      title: "完全退出并重开 Grok Build",
      body: isWindows
        ? "Grok Build 只在启动时读取代理和证书。关掉它的全部窗口，再重新打开。"
        : "Grok Build 只在启动时读取代理和证书。按 ⌘Q 退出，再重新打开；只关窗口不算。",
    },
    {
      key: "pick",
      title: "在模型下拉里选你的模型，发一条消息",
      body: "在 Grok Build 的模型下拉里选你在 VibeOne 启用的模型，发一条消息确认能用。",
    },
  ];
}

function claudeCodeSteps(hasProvider) {
  return [
    {
      key: "provider",
      title: "添加一个 Anthropic 协议的渠道",
      body: "Claude Code 只用 Anthropic 协议渠道。官方 API、AiHubMix、New API 等中转站或自建网关都可以。",
      action: providerAction(hasProvider),
    },
    {
      key: "apply",
      title: "核对档位，开始接管",
      body: "在 Claude Code 页确认 Haiku / Sonnet / Opus / Fable 四个档位各发往哪个模型，然后点「开始接管」。",
      action: { label: "去设置", to: `/clients/${CLIENT_CLAUDE_CODE}` },
    },
    {
      key: "terminal",
      title: "新开一个终端会话",
      body: "已经开着的 Claude Code 会话还在用旧配置，新开一个终端会话后生效。以后可以在托盘菜单里直接换渠道。",
    },
  ];
}

function codexSteps(hasProvider) {
  return [
    {
      key: "provider",
      title: "添加一个 OpenAI 兼容的渠道",
      body: "Codex 只用 OpenAI 兼容渠道。",
      action: providerAction(hasProvider),
    },
    {
      key: "apply",
      title: "开始接管",
      body: "在 Codex 页点「开始接管」。",
      action: { label: "去设置", to: `/clients/${CLIENT_CODEX}` },
    },
    {
      key: "terminal",
      title: "新开一个终端会话",
      body: "已经开着的 Codex 会话还在用旧配置，新开一个终端会话后生效。",
    },
  ];
}

// toolSteps:某个工具的接入步骤。hasProvider 是可选项,只影响第一步按钮去「新增」还是「查看」。
export function toolSteps(toolID, { isWindows = false, hasProvider = false } = {}) {
  if (toolID === UI_CLIENT_CURSOR) return cursorSteps(isWindows, hasProvider);
  if (toolID === CLIENT_CLAUDE_CODE) return claudeCodeSteps(hasProvider);
  if (toolID === CLIENT_CODEX) return codexSteps(hasProvider);
  return [];
}

// Cursor 的改动清单。末尾一条无标题,是「没改什么 / 停止服务后留下什么」的结语。
function cursorChanges(isWindows) {
  const changes = [
    {
      title: "本机根证书",
      body: isWindows
        ? "写入 Windows 的本机根证书存储，影响这台电脑的所有用户。系统信任，安装时需要管理员授权。"
        : "写入 macOS 的管理员信任设置。系统信任，安装时需要管理员授权。",
    },
    {
      title: "Grok Build 设置里的 5 个代理项",
      body: "遇到冲突会保留原设置并停止写入。停止服务时，只有代理仍指向本机中继，才会移除与写入值相符的项。",
    },
    {
      title: "Grok Build 的登录缓存",
      body: "中继期间 Grok Build 设置页会显示本机占位账号和 Ultra 字样，这不代表你获得了 Grok Build 的付费权益；Grok Build 的功能开关缓存也会换成本机的一份。停止服务后两者都恢复原样，完全退出并重开 Grok Build 后生效。",
    },
  ];
  if (!isWindows) {
    changes.push({
      title: "用户级环境变量 NODE_EXTRA_CA_CERTS",
      body: "本次登录后新启动的 Node 应用可能读取该变量。已有的其他证书路径会保留，停止服务时只清除仍指向 VibeOne 证书的值。",
    });
  }
  changes.push({ title: "", body: "不改 Grok Build 的程序文件，也不装插件。停止服务不会移除证书。" });
  return changes;
}

// OTel 导出覆盖与接管无关:usage 设置默认关闭(internal/usage/types.go DefaultSettings),
// 开着就对两份配置都写(runtime/overlay_control.go ApplyOTel);设置页「用量」的「实时用量统计」可关闭。
// 用户原来配置过的导出地址会被冻结成快照,采到的数据照原样 fan-out 过去(runtime/exporter_snapshot*.go)。
// 两段写入说明由改动清单与设置页开关的开启确认共用(otelWriteNotes),改一处两边同时生效。
const CLAUDE_OTEL_NOTE = "VibeOne 还会在 ~/.claude/settings.json 写入一组 OTel 导出设置，让 Claude Code 把用量指标和工具调用细节发到本机 127.0.0.1:18082。生效期间会暂时移除你在这个文件里自己设置的 OTEL_LOG_USER_PROMPTS 等记录内容的开关，撤下这段设置时恢复你原来的值；在别处（例如环境变量或项目设置）自己打开的不受影响，提示词原文会照你的设置被记录并转发。你没有自己配置过 OTel 导出地址时，这些数据不出本机；配置过的话，VibeOne 会把它们转发到你原来的地址。";
const CODEX_OTEL_NOTE = "VibeOne 还会写入一段 OTel 导出设置，让 Codex 把用量日志发到本机 127.0.0.1:18082；生效期间会关闭提示词原文记录（log_user_prompt = false，即使你原来开过），撤下这段设置时恢复你原来的值。配置过自己的 OTel 导出地址的话，VibeOne 会把收到的用量数据转发到你原来的地址。VibeOne 写入的设置不会让 Codex 记录提示词原文；如果你用其他方式（例如命令行 -c 参数）自己打开了 log_user_prompt，提示词原文会按你的设置被记录并转发。";
const OTEL_SWITCH_NOTE = "只有在「设置 › 用量」开启「实时用量统计」后才写入。";

// otelWriteNotes:「实时用量统计」会写进两份 CLI 配置的内容,设置页开启前逐段展示。
export function otelWriteNotes() {
  return [
    { title: "~/.claude/settings.json（Claude Code）", body: CLAUDE_OTEL_NOTE },
    { title: "~/.codex/config.toml（Codex）", body: CODEX_OTEL_NOTE },
  ];
}

function claudeCodeChanges() {
  return [
    {
      title: "~/.claude/settings.json",
      body: "接管会改写这个文件，把 Claude Code 的请求指向本机中继。停止服务、停用接管或退出 VibeOne 时，只有接管写入的几项（请求地址、密钥与模型别名）恢复成本次接管前的值，你在接管期间对这个文件的其它修改会保留。VibeOne 被强制退出时不会自动恢复，请重新打开 VibeOne，或手动停用接管。",
    },
    {
      // overlay/claude.go:metrics / logs / traces 三路 OTLP + OTEL_LOG_TOOL_DETAILS;OTEL_LOG_USER_PROMPTS /
      // OTEL_LOG_TOOL_CONTENT / OTEL_LOG_RAW_API_BODIES 不注入,且生效期间连用户自设的值一并删掉,restore 还原原值。
      title: "用量导出设置（与接管无关）",
      body: CLAUDE_OTEL_NOTE + OTEL_SWITCH_NOTE,
    },
  ];
}

function codexChanges() {
  return [
    {
      title: "~/.codex/config.toml",
      body: "接管只改写几项：model_provider、model 与推理强度指向本机中继，另写一张 [model_providers.custom]；你的 MCP 服务器、profiles、审批与沙箱策略、项目信任设置照常生效。你自己的 [model_providers.custom]、根级 profile，以及会改变请求或让接管失效的设置（web_search、service_tier、model_reasoning_summary、forced_login_method、[features]、[tools] 等）在接管期间暂时移走。用 --profile 指定的 profile 不受影响，可能绕开中继。文件写法不支持定向合并时（例如用内联表写 model_providers），仍整份换成一份最小配置。",
    },
    {
      title: "~/.codex/auth.json",
      body: "接管期间被换成占位 key，ChatGPT 登录暂时从 Codex 里消失。",
    },
    {
      // overlay/codex.go codexOverlayTable:三路 exporter + log_user_prompt = false(生效期间强制关闭,恢复时还原用户原值)。
      // 命令行 -c otel.log_user_prompt=true 等方式能盖过它(profile 是否支持 otel 未核实,不点名),所以只说「VibeOne 写入的设置不会」,不说「不含」。
      title: "~/.codex/config.toml 的 [otel] 段（与接管无关）",
      body: CODEX_OTEL_NOTE + OTEL_SWITCH_NOTE,
    },
    {
      title: "",
      body: "停止服务、停用接管或退出 VibeOne 时，config.toml 只把接管改写和暂时移走的几项恢复成本次接管前的值，你在接管期间对它的其它修改会保留；这几项在接管期间被改过的话，保留改过的值；文件写法不支持定向合并时整份恢复。auth.json 整份恢复成本次接管前的版本。VibeOne 被强制退出时不会自动恢复，请重新打开 VibeOne，或手动停用接管。",
    },
  ];
}

// toolChanges:「会改动什么」,C 系列修复落地前的如实版。
export function toolChanges(toolID, { isWindows = false } = {}) {
  if (toolID === UI_CLIENT_CURSOR) return cursorChanges(isWindows);
  if (toolID === CLIENT_CLAUDE_CODE) return claudeCodeChanges();
  if (toolID === CLIENT_CODEX) return codexChanges();
  return [];
}

function statusOf(done) {
  return done ? STEP_DONE : STEP_TODO;
}

function caTrusted(snapshot) {
  return CA_TRUSTED_STATES.has(String(snapshot?.caState || ""));
}

function takeoverEnabled(toolID, snapshot) {
  return snapshot?.clients?.[toolID]?.enabled === true;
}

// stepStatus:每一步 done / todo。Cursor 的重开与选模型无法探测(首条请求信号未上线),
// 只认用户在前端手动确认的 cursorConfirmed,不因证书已装自动打勾。
export function stepStatus(toolID, snapshot) {
  const provider = statusOf(matchingProviderCount(toolID, snapshot?.providers) > 0);
  if (toolID === UI_CLIENT_CURSOR) {
    const confirmed = statusOf(snapshot?.cursorConfirmed === true);
    return { provider, cert: statusOf(caTrusted(snapshot)), restart: confirmed, pick: confirmed };
  }
  if (toolID === CLIENT_CLAUDE_CODE || toolID === CLIENT_CODEX) {
    const applied = statusOf(takeoverEnabled(toolID, snapshot));
    return { provider, apply: applied, terminal: applied };
  }
  return {};
}

// toolConnected:「已接入」的唯一口径,中继页计数、清单与侧栏同读。
// Cursor 看链路:服务运行、未旁路、证书已信任(含有残留的 needs_attention),不等用户手动确认——
// 手动确认只管清单里「选模型」那一步打不打勾(见 stepStatus);CLI 以接管开关 + 服务运行为准。
export function toolConnected(toolID, snapshot) {
  const running = snapshot?.serviceRunning === true;
  if (toolID === UI_CLIENT_CURSOR) {
    return running && snapshot?.routingMode !== "upstream" && caTrusted(snapshot);
  }
  if (toolID === CLIENT_CLAUDE_CODE || toolID === CLIENT_CODEX) {
    return running && takeoverEnabled(toolID, snapshot);
  }
  return false;
}

// 清单偏好只存前端 localStorage,不进 config.yaml;storage 由调用方注入,保持零依赖。
export const CHECKLIST_STORAGE_KEY = "vibeone.startChecklist";

function normalizeChecklistPrefs(raw) {
  const source = raw && typeof raw === "object" ? raw : {};
  return {
    tool: ONBOARDING_TOOLS.includes(source.tool) ? source.tool : "",
    collapsed: source.collapsed === true,
    cursorConfirmed: source.cursorConfirmed === true,
  };
}

// readChecklistPrefs:存储不可用、JSON 损坏或字段非法时一律回落默认值。
export function readChecklistPrefs(storage) {
  try {
    const text = storage?.getItem?.(CHECKLIST_STORAGE_KEY);
    return normalizeChecklistPrefs(text ? JSON.parse(text) : null);
  } catch {
    return normalizeChecklistPrefs(null);
  }
}

// writeChecklistPrefs:写入归一化后的偏好并返回它。偏好是可丢的界面态,写失败(配额、隐私模式)不打断界面。
export function writeChecklistPrefs(storage, prefs) {
  const next = normalizeChecklistPrefs(prefs);
  try {
    storage?.setItem?.(CHECKLIST_STORAGE_KEY, JSON.stringify(next));
  } catch {
    // 忽略:下次读取回落默认值即可。
  }
  return next;
}

function caUnknown(snapshot) {
  return String(snapshot?.caState || "") === "";
}

function anyTakeoverEnabled(snapshot) {
  return [CLIENT_CLAUDE_CODE, CLIENT_CODEX].some((toolID) => takeoverEnabled(toolID, snapshot));
}

// checklistVisible:判定依次是——
// 1. 一个有启用模型的渠道都没有:显示,什么工具都用不了;
// 2. 有过中继流量:不显示。老用户早就用上了,只隐藏、不替他打勾;
// 3. 证书状态还没探测回来且没开任何 CLI 接管:先不显示,免得启动瞬间闪出清单又消失;
// 4. 其余看有没有任何工具按「配置」接通。不看服务此刻是否运行:否则老用户一停服务,清单就会重新冒出来。
export function checklistVisible(snapshot) {
  if (matchingProviderCount(UI_CLIENT_CURSOR, snapshot?.providers) === 0) return true;
  if (snapshot?.hasTraffic === true) return false;
  if (caUnknown(snapshot) && !anyTakeoverEnabled(snapshot)) return false;
  return !ONBOARDING_TOOLS.some((toolID) => checklistToolDone(toolID, snapshot));
}

// checklistToolDone:清单口径比 toolConnected 多一步。Cursor 的「重开」「选模型」探测不到,
// 证书装好不等于用上了,所以要等用户在清单里手动确认;确认只在证书可信时算数。
// 与服务是否运行无关:老用户停服后清单不该重新冒出来。
export function checklistToolDone(toolID, snapshot) {
  if (toolID === UI_CLIENT_CURSOR) return caTrusted(snapshot) && snapshot?.cursorConfirmed === true;
  return takeoverEnabled(toolID, snapshot);
}

// onboardingSnapshot:把 appState 形状的对象与清单偏好拼成上面各判定共用的快照。
// 调用方传 appState 本身即可,本文件仍不 import 它。caState 为空串 = 证书状态还没探测回来(未知)。
export function onboardingSnapshot(state, prefs) {
  return {
    providers: state?.providers || [],
    serviceRunning: state?.serviceRunning === true,
    routingMode: state?.routingMode,
    caState: state?.cursorCAStatus?.state || "",
    clients: state?.clients || {},
    cursorConfirmed: prefs?.cursorConfirmed === true,
    hasTraffic: Number(state?.homeMetrics?.providerCallsTotal) > 0,
  };
}
