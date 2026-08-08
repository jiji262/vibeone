// 客户端静态元数据与共享选项(列表页/详情页/向导共用)。
// 图标沿用 Provider 类型二分的既有 iconify 类;installURL 是官方安装入口。
import { CLIENT_CLAUDE_CODE, CLIENT_CODEX } from "@/state/clientBindings";

export const CLIENT_META = {
  [CLIENT_CLAUDE_CODE]: {
    name: "Claude Code",
    icon: "icon-[logos--claude-icon]",
    installURL: "https://claude.com/claude-code",
    relayPath: "/claude",
  },
  [CLIENT_CODEX]: {
    name: "Codex",
    icon: "icon-[bxl--openai]",
    installURL: "https://developers.openai.com/codex/cli/",
    relayPath: "/codex/v1",
  },
};

export const REASONING_EFFORT_OPTIONS = [
  { label: "低", value: "low" },
  { label: "中", value: "medium" },
  { label: "高", value: "high" },
  { label: "极高", value: "xhigh" },
  { label: "最高", value: "max" },
];
