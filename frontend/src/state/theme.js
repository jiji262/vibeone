import { ref } from "vue";

// Atrium 双主题：day(日光，默认) / night(夜幕)。只存本机，不进后端配置。
// 用户没手动选过就跟随系统，选过之后固定，系统再变也不跟。
const STORAGE_KEY = "cursorhub.theme";
const THEMES = ["day", "night"];
// 旧「纸墨」主题的存量取值，读到就折算成新主题，避免升级后白屏或错色。
const LEGACY_THEMES = { paper: "day", ink: "night" };

export const currentTheme = ref("day");

let systemQuery = null;

function readStoredTheme() {
  try {
    const saved = window.localStorage.getItem(STORAGE_KEY) || "";
    if (THEMES.includes(saved)) {
      return saved;
    }
    return LEGACY_THEMES[saved] || "";
  } catch {
    return "";
  }
}

function resolveSystemTheme() {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
    return "day";
  }
  return window.matchMedia("(prefers-color-scheme: dark)").matches ? "night" : "day";
}

function applyTheme(theme) {
  document.documentElement.setAttribute("data-theme", theme);
}

export function initTheme() {
  const saved = readStoredTheme();
  currentTheme.value = saved || resolveSystemTheme();
  applyTheme(currentTheme.value);

  if (saved || typeof window === "undefined" || typeof window.matchMedia !== "function") {
    return;
  }
  // 仅在「未手动选过」时跟随系统切换。
  systemQuery = window.matchMedia("(prefers-color-scheme: dark)");
  systemQuery.addEventListener("change", (event) => {
    currentTheme.value = event.matches ? "night" : "day";
    applyTheme(currentTheme.value);
  });
}

export function setTheme(theme) {
  const next = THEMES.includes(theme) ? theme : "day";
  currentTheme.value = next;
  applyTheme(next);
  try {
    window.localStorage.setItem(STORAGE_KEY, next);
  } catch {
    // 本地存储不可用时仅影响记忆，不影响本次切换。
  }
}

export function toggleTheme() {
  setTheme(currentTheme.value === "day" ? "night" : "day");
}
