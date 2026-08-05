import { ref } from "vue";

// 纸墨双主题：paper(暖纸浅色，默认) / ink(暖炭深色)。只存本机，不进后端配置。
const STORAGE_KEY = "cursorhub.theme";
const THEMES = ["paper", "ink"];

export const currentTheme = ref("paper");

function applyTheme(theme) {
  document.documentElement.setAttribute("data-theme", theme);
}

export function initTheme() {
  let saved = "";
  try {
    saved = window.localStorage.getItem(STORAGE_KEY) || "";
  } catch {
    saved = "";
  }
  currentTheme.value = THEMES.includes(saved) ? saved : "paper";
  applyTheme(currentTheme.value);
}

export function toggleTheme() {
  currentTheme.value = currentTheme.value === "paper" ? "ink" : "paper";
  applyTheme(currentTheme.value);
  try {
    window.localStorage.setItem(STORAGE_KEY, currentTheme.value);
  } catch {
    // 本地存储不可用时仅影响记忆，不影响本次切换。
  }
}
