import { ref } from "vue";

// Atrium 双主题：day(日光，默认) / night(夜幕)。只存本机，不进后端配置。
// 用户没手动选过就跟随系统，选过之后固定，系统再变也不跟。
const STORAGE_KEY = "vibeone.theme";
const THEMES = ["day", "night"];

export const currentTheme = ref("day");

let systemQuery = null;

// 认不得的存量取值一律当「没选过」，回落到跟随系统。
function normalizeStoredTheme(saved) {
  return THEMES.includes(saved) ? saved : "";
}

function readStoredTheme() {
  try {
    return normalizeStoredTheme(window.localStorage.getItem(STORAGE_KEY) || "");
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
