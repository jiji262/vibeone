// 客户端静态元数据与共享选项(侧栏/客户端页/向导共用)。
// 图标沿用 Provider 类型二分的既有 iconify 类;installURL 是官方安装入口。
// Cursor 是展示型条目:走 MITM 代理接入,没有 relayPath(不经 relay ingress)。
import { CLIENT_CLAUDE_CODE, CLIENT_CODEX } from "@/state/clientBindings";
import { UI_CLIENT_CURSOR } from "@/state/uiClients";

export const CLIENT_META = {
  [UI_CLIENT_CURSOR]: {
    name: "Cursor",
    icon: "icon-[mdi--cursor-default-outline]",
    installURL: "https://cursor.com",
    relayPath: "",
  },
  [CLIENT_CLAUDE_CODE]: {
    name: "Claude Code",
    icon: "icon-[logos--claude-icon]",
    installURL: "https://claude.com/claude-code",
    relayPath: "/claude",
    // configLabel 是别名真正被写进去的那个文件,翻译器条要如实说出来。
    configLabel: "~/.claude/settings.json",
    // configFiles 是接管会动的全部文件,台阶 ③ 逐个列出来,不含糊。
    configFiles: ["~/.claude/settings.json"],
    // 接管本身只改上面这份配置;桌面 App 与编辑器扩展是另外的开关,不能混为一谈。
    extraNote: "Claude 桌面 App 与 VS Code 扩展要不要一起切到本机，在下面的「顺带打开」里单独选。",
  },
  [CLIENT_CODEX]: {
    name: "Codex",
    icon: "icon-[bxl--openai]",
    installURL: "https://developers.openai.com/codex/cli/",
    relayPath: "/codex/v1",
    configLabel: "~/.codex/config.toml",
    configFiles: ["~/.codex/config.toml", "~/.codex/auth.json"],
    extraNote: "读取同一份配置的 Codex 客户端都会跟着走本机中继。",
  },
};

export const REASONING_EFFORT_OPTIONS = [
  { label: "低", value: "low" },
  { label: "中", value: "medium" },
  { label: "高", value: "high" },
  { label: "极高", value: "xhigh" },
  { label: "最高", value: "max" },
];
