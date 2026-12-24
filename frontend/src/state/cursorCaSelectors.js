// Cursor CA 证书卡的展示模型。
// 与 uiClients.js 同规则:零依赖(不 import vue/wails/appState),可被 node --test 直接单测。

// 5 态由 Go 侧 DeriveCursorCAState 算好、随 CursorCAStatus 的 state 字段一起过来。
// 这里只读，不重算 —— 在 JS 里抄一份派生逻辑就是 CLAUDE.md 点名的双写风险。
export function cursorCaState(status) {
  return (status && status.state) || "unsupported";
}

const MODEL = {
  unsupported: { tone: "idle", title: "该平台暂不支持自动安装", primaryAction: null, canRemove: false },
  error: { tone: "danger", title: "无法检测证书状态", primaryAction: "retry", canRemove: false },
  untrusted: { tone: "warn", title: "未安装证书", primaryAction: "install", canRemove: false },
  needs_attention: { tone: "warn", title: "已安装，但检测到残留证书", primaryAction: "reinstall", canRemove: true },
  ok: { tone: "accent", title: "已安装", primaryAction: null, canRemove: true },
};

export function cursorCaCardModel(status) {
  const state = cursorCaState(status);
  return { state, ...MODEL[state], detail: cursorCaDetail(state, status) };
}

// residueFingerprints 合并 legacyShared 与 orphans 并去重，保持顺序(legacy 优先)。
// 与 Go 侧 internal/client/cursor_trust.go 的 dedupeFingerprints 同一条规则。
//
// 两条来源可能重叠：orphans 按新 CN 与当前 CA 的实际 CN 枚举，
// 存量证书的旧名称也可能与历史共享 CA 同名；同一指纹只计数一次。
export function residueFingerprints(status) {
  const s = status || {};
  const seen = new Set();
  const merged = [];
  for (const fingerprint of [...(s.legacyShared || []), ...(s.orphans || [])]) {
    if (seen.has(fingerprint)) continue;
    seen.add(fingerprint);
    merged.push(fingerprint);
  }
  return merged;
}

function cursorCaDetail(state, status) {
  const s = status || {};
  if (state === "unsupported") return "该平台暂不支持自动安装 CA，需手动导入后 Grok Build 才能中继。";
  if (state === "error") return s.lastError || "证书状态探测失败。";
  if (state === "untrusted") return "Grok Build 需要一张本机签发的证书才能改用你自己的模型渠道。Claude Code / Codex 不受影响。";
  if (state === "needs_attention") {
    const count = residueFingerprints(status).length;
    return `信任库里还留着 ${count} 张旧证书，重新安装会一并清理。`;
  }
  return "";
}
