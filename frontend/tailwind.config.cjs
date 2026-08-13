const { addDynamicIconSelectors } = require("@iconify/tailwind");

const iconSafelist = [
  "icon-[ant-design--bilibili-outlined]",
  "icon-[bxl--openai]",
  "icon-[cil--badge]",
  "icon-[dashicons--yes]",
  "icon-[ic--round-close]",
  "icon-[ic--round-minus]",
  "icon-[logos--claude-icon]",
  "icon-[mdi--alert-circle]",
  "icon-[mdi--api]",
  "icon-[mdi--brain]",
  "icon-[mdi--check]",
  "icon-[mdi--chevron-down]",
  "icon-[mdi--content-copy]",
  "icon-[mdi--eye-off-outline]",
  "icon-[mdi--eye-outline]",
  "icon-[mdi--file-document-outline]",
  "icon-[mdi--folder-cog-outline]",
  "icon-[mdi--folder-text-outline]",
  "icon-[mdi--head-cog-outline]",
  "icon-[mdi--head-lightbulb-outline]",
  "icon-[mdi--head-outline]",
  "icon-[mdi--information-outline]",
  "icon-[mdi--message-text-outline]",
  "icon-[mdi--pause]",
  "icon-[mdi--play]",
  "icon-[mdi--refresh]",
  "icon-[mdi--wifi]",
  "icon-[mingcute--loading-fill]",
];

module.exports = {
  content: ["./index.html", "./src/**/*.{vue,js,jsx,ts,tsx}"],
  safelist: [...iconSafelist, "z-999", "z-9999", "z-99999"],
  theme: {
    // Vibe 对齐（2026-08-12 经用户明确批准）：恢复真实圆角标尺。
    // 此前为「印刷式方角全局归零」，CLAUDE.md 第 4 条已同步更新。
    borderRadius: {
      none: "0",
      sm: "4px",
      DEFAULT: "6px",
      md: "8px",
      lg: "12px",
      xl: "16px",
      "2xl": "20px",
      "3xl": "24px",
      full: "9999px",
    },
    extend: {
      // 设计 token（v6 纸墨工程图纸风）：全部界面颜色经 CSS 变量取值，
      // 变量在 global.css 按 [data-theme="paper"/"ink"] 双主题定义。
      // 语义沿用旧名以保持模板兼容：surface(面层)/edge(线)/ink(字)/brand(朱红强调)。
      colors: {
        surface: {
          base: "var(--v-bg)",
          sunken: "var(--v-bg)",
          DEFAULT: "var(--v-card)",
          raised: "var(--v-card)",
          hover: "var(--v-lns)",
          active: "var(--v-lnp)",
          side: "var(--v-bg2)",
        },
        edge: {
          soft: "var(--v-lns)",
          DEFAULT: "var(--v-lnp)",
          strong: "var(--v-ln)",
          ink: "var(--v-ink)",
        },
        ink: {
          DEFAULT: "var(--v-ink)",
          mute: "var(--v-mut)",
          faint: "var(--v-fnt)",
        },
        // 说明：本界面里 white 一直被当作「最强文字」语义使用，
        // 纸主题下映射到墨色而非纯白，避免逐处改模板。
        white: "var(--v-ink)",
        brand: {
          DEFAULT: "var(--v-ac)",
          hi: "var(--v-ac)",
          deep: "var(--v-acDeep)",
          soft: "var(--v-acSoft)",
          tint: "var(--v-acTint)",
          edge: "var(--v-acEdge)",
          on: "var(--v-onAc)",
        },
        ok: {
          DEFAULT: "var(--v-ok)",
          soft: "var(--v-ok)",
          tint: "var(--v-okTint)",
          edge: "var(--v-okEdge)",
        },
        danger: {
          DEFAULT: "var(--v-bad)",
          hi: "var(--v-bad)",
          soft: "var(--v-badSoft)",
          tint: "var(--v-badTint)",
          edge: "var(--v-badEdge)",
        },
        warn: {
          DEFAULT: "var(--v-warn)",
          tint: "var(--v-warnTint)",
          edge: "var(--v-warnEdge)",
        },
        // Vibe 对齐：关键数值的语义强调色（时长走蓝、环比涨跌走绿/红）。
        info: {
          DEFAULT: "var(--v-info)",
        },
        delta: {
          up: "var(--v-deltaUp)",
          down: "var(--v-deltaDown)",
        },
      },
      // 印刷式偏移实心阴影（v6 卡片），浮层沿用更大的偏移量。
      boxShadow: {
        print: "3px 3px 0 var(--v-shadow)",
        "print-sm": "2px 2px 0 var(--v-shadow)",
        popover: "4px 4px 0 var(--v-shadow)",
        sheet: "6px 6px 0 var(--v-shadow)",
        // Vibe 对齐：卡片用柔和投影，控制类元素仍可用上面的偏移实心阴影。
        card: "var(--v-cardShadow)",
      },
      transitionDuration: {
        DEFAULT: "170ms",
      },
      transitionTimingFunction: {
        DEFAULT: "cubic-bezier(0.25, 0.1, 0.25, 1)",
      },
      fontFamily: {
        // 等宽担任展示字：数字/地址/模型 ID/眉标（v6 的字体态度）。
        num: [
          "\"JetBrains Mono\"",
          "\"SF Mono\"",
          "SFMono-Regular",
          "ui-monospace",
          "Menlo",
          "Consolas",
          "monospace",
        ],
        mono: [
          "\"JetBrains Mono\"",
          "\"SF Mono\"",
          "SFMono-Regular",
          "ui-monospace",
          "Menlo",
          "Consolas",
          "monospace",
        ],
      },
      fontSize: {
        xs: ["12px", { lineHeight: "16px" }],
        sm: ["13px", { lineHeight: "18px" }],
        lg: ["20px", { lineHeight: "28px" }],
      },
      zIndex: {
        999: "999",
        9999: "9999",
        99999: "99999",
      },
    },
  },
  plugins: [addDynamicIconSelectors()],
};
