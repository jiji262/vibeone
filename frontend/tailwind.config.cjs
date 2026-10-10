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
  "icon-[mdi--alert-circle-outline]",
  "icon-[mdi--api]",
  "icon-[mdi--arrow-right]",
  "icon-[mdi--brain]",
  "icon-[mdi--check]",
  "icon-[mdi--chevron-down]",
  "icon-[mdi--chevron-up]",
  "icon-[mdi--content-copy]",
  "icon-[mdi--delete-outline]",
  "icon-[mdi--eye-off-outline]",
  "icon-[mdi--eye-outline]",
  "icon-[mdi--file-document-outline]",
  "icon-[mdi--flash-outline]",
  "icon-[mdi--folder-cog-outline]",
  "icon-[mdi--folder-text-outline]",
  "icon-[mdi--head-cog-outline]",
  "icon-[mdi--head-lightbulb-outline]",
  "icon-[mdi--head-outline]",
  "icon-[mdi--information-outline]",
  "icon-[mdi--magnify]",
  "icon-[mdi--menu-down]",
  "icon-[mdi--message-text-outline]",
  "icon-[mdi--open-in-new]",
  "icon-[mdi--pause]",
  "icon-[mdi--play]",
  "icon-[mdi--plus]",
  "icon-[mdi--refresh]",
  "icon-[mdi--tune-variant]",
  "icon-[mdi--weather-night]",
  "icon-[mdi--weather-sunny]",
  "icon-[mdi--wifi]",
  "icon-[mingcute--loading-fill]",
];

// token 取值统一走 CSS 变量（global.css 里按 :root / [data-theme="night"] 定义），
// 通道三元组写法让 tailwind 的 /alpha 修饰符（如 bg-accent/12）继续可用。
const atr = (name) => `rgb(var(--atr-${name}) / <alpha-value>)`;

module.exports = {
  content: ["./index.html", "./src/**/*.{vue,js,jsx,ts,tsx}"],
  safelist: [...iconSafelist, "z-999", "z-9999", "z-99999"],
  theme: {
    extend: {
      // Atrium 设计 token。语义命名与设计稿一致；模板禁止裸 hex。
      colors: {
        canvas: atr("canvas"),
        sidebar: atr("sidebar"),
        card: atr("card"),
        well: {
          DEFAULT: atr("well"),
          2: atr("well-2"),
        },
        field: atr("field"),
        chip: atr("chip"),
        foot: atr("foot"),
        hairline: {
          DEFAULT: atr("hairline"),
          strong: atr("hairline-strong"),
        },
        grid: atr("grid"),
        axis: atr("axis"),
        dot: atr("dot"),
        dash: atr("dash"),
        track: {
          DEFAULT: atr("track"),
          2: atr("track-2"),
        },
        ink: {
          DEFAULT: atr("ink"),
          1: atr("ink-1"),
          2: atr("ink-2"),
          3: atr("ink-3"),
          4: atr("ink-4"),
          nav: atr("nav-idle"),
        },
        accent: {
          DEFAULT: atr("accent"),
          ink: atr("accent-ink"),
          deepink: atr("accent-ink-deep"),
          tint: atr("accent-tint"),
          sel: atr("accent-sel"),
          deep: atr("accent-deep"),
          on: atr("on-accent"),
        },
        danger: {
          DEFAULT: atr("danger"),
          ink: atr("danger-ink"),
          deepink: atr("danger-ink-deep"),
          softink: atr("danger-ink-soft"),
          tint: atr("danger-tint"),
          surface: atr("danger-surface"),
          code: atr("danger-code"),
          edge: atr("danger-edge"),
          on: atr("on-danger"),
        },
        // input 蓝沿用 info 命名（既有 40+ 处调用点不动）
        info: {
          DEFAULT: atr("info"),
          ink: atr("info-ink"),
          tint: atr("info-tint"),
          on: atr("on-info"),
        },
        warn: {
          DEFAULT: atr("warn"),
          ink: atr("warn-ink"),
          tint: atr("warn-tint"),
          on: atr("on-warn"),
        },
        // 语义分色新增的三个角色：输出 / 缓存 / 成本
        output: {
          DEFAULT: atr("output"),
          ink: atr("output-ink"),
          tint: atr("output-tint"),
          on: atr("on-output"),
        },
        cache: {
          DEFAULT: atr("cache"),
          ink: atr("cache-ink"),
          tint: atr("cache-tint"),
          on: atr("on-cache"),
        },
        cost: {
          DEFAULT: atr("cost"),
          ink: atr("cost-ink"),
          tint: atr("cost-tint"),
          on: atr("on-cost"),
        },
        // 图表三段：缓存读 青 / 输入 蓝 / 输出 紫
        chartCache: atr("chart-cache"),
        chartIn: atr("chart-in"),
        chartOut: atr("chart-out"),
        // 模型分布环的序数梯度，与角色色分开：见 usageMetrics.js 的 MODEL_SEGMENT_COLORS
        series: {
          1: atr("series-1"), 2: atr("series-2"), 3: atr("series-3"),
          4: atr("series-4"), 5: atr("series-5"), 6: atr("series-6"),
        },
        inverse: {
          DEFAULT: atr("inverse"),
          ink: atr("inverse-ink"),
          ink2: atr("inverse-ink-2"),
          line: atr("inverse-line"),
        },
      },
      // 晨光 = 印刷式直角：整表归零，含 full。
      // 保留全部键名而不是删掉，是为了让既有的 rounded-* / rounded-full 调用点
      // 原地失效，不必去 40 个 Vue 文件里删 200 多个 class。
      borderRadius: {
        none: "0",
        badge: "0",
        sm: "0",
        DEFAULT: "0",
        md: "0",
        lg: "0",
        xl: "0",
        "2xl": "0",
        "3xl": "0",
        full: "0",
      },
      boxShadow: {
        card: "var(--atr-shadow-card)",
        raise: "var(--atr-shadow-raise)",
        pop: "var(--atr-shadow-pop)",
        drawer: "var(--atr-shadow-drawer)",
        modal: "var(--atr-shadow-modal)",
        ring: "0 0 0 3px rgb(var(--atr-accent) / 0.14)",
        "ring-danger": "0 0 0 3px rgb(var(--atr-danger) / 0.14)",
      },
      transitionDuration: {
        DEFAULT: "180ms",
      },
      transitionTimingFunction: {
        DEFAULT: "cubic-bezier(0.16, 0.84, 0.44, 1)",
      },
      fontFamily: {
        // 中文回退到各平台自带字体,与 global.css 的正文字体栈一致(fontLicenses.test.mjs 钉住)
        sans: ["\"Source Sans 3\"", "\"PingFang SC\"", "\"Microsoft YaHei UI\"", "\"Microsoft YaHei\"", "\"Noto Sans CJK SC\"", "system-ui", "-apple-system", "sans-serif"],
        // 数字 / model id / URL / 端口 / SECTION 小标题一律等宽
        num: ["\"IBM Plex Mono\"", "ui-monospace", "SFMono-Regular", "Menlo", "Consolas", "monospace"],
        mono: ["\"IBM Plex Mono\"", "ui-monospace", "SFMono-Regular", "Menlo", "Consolas", "monospace"],
      },
      fontSize: {
        xs: ["12px", { lineHeight: "16px" }],
        sm: ["13px", { lineHeight: "18px" }],
        base: ["14px", { lineHeight: "20px" }],
        lg: ["16.5px", { lineHeight: "24px" }],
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
