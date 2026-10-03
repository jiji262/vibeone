# VibeOne × cc-sessions-viewer：工具管理与会话查看研究报告

> **日期**：2026-09-16
> **性质**：研究结论，不代表已排期
> **基线**：VibeOne HEAD `41af386`（工作区有未提交改动）；cc-sessions-viewer HEAD `91337d1`（v0.5.1，MIT）
> **标记**：「推断」= 没有实测或真机证据。验证状态（confirmed / partially / refuted）汇总在第 7 章。
> **可追溯性**：全部人日、评审打分、「设计方实测」「评审抽查」数字来自第 2、3 轮评估与设计，原始输出已补存到临时文件 `/tmp/tmr/round2-journal.json`（附录 A.6，`/tmp` 可能被清理）。人日一律按估算理解；其中 18,278 行 / 370 个 test、Claude 最大 97.9MB、Codex 最大 213MB、打分加权算术、期 0–4 合计 36–43 已经审查复核。
> **修订**：2026-09-16 按审查意见修订一次；5.2 为新增小节，原 5.2–5.7 顺延为 5.3–5.8。同日补充 W9：接管抹掉用户配置已用探针实测复现。

---

## 0. 一页结论

| 问题 | 结论 | 成本（人日，估算） |
|---|---|---|
| Q1 工具管理有哪些功能 | 7 组共 68 项：Skills（读 8 + 写 12）、skills.sh 发现 5、MCP 13、Hooks 7、全局指令文件 8、配置集 2、共享写入机制 13。覆盖 7 家 CLI agent，**不管理 Cursor**。`src-tauri/src/tools` 共 18,278 行 Rust（含测试，370 个 `#[test]`）。v0.5.0 于 2026-09-12 发布 | — |
| Q2 哪些能进 VibeOne | **不做通用工具管理**。只做两件坐在请求路径上才做得了的事：K（Cursor skills 被截在 32 个，P0）、J 阶段 1（接管后 Tool Search 被关，P1）。I 子集（写入契约）、D（MCP 只读清单）和 hooks 回归用例随 F01 一起做，不单独立项。簇代号见 3.0 | K 3–7；J 阶段 1 2–3.5（已收口为 PM 范围，见 3.4） |
| Q3 会话查看能否集成 | **能，但只能只读、现读源文件**。推荐混合方案：先做 Cursor 中继会话回放 + 诊断条，Claude/Codex 回放放最后，并设 go/no-go 门 | 首发（期 0+期 1）13–15；核心全量 36–43 |
| 必须先修（与 K 并行，排在最前） | 现有用户每次停服务、退出都会遇到的静默配置丢失：接管快照首次捕获后永不刷新，停服务、退出时整份恢复；Codex 接管整份覆盖 config.toml。它们是线上 bug，与做不做工具管理无关；**已用包级探针实测复现（W9）** | F01 本体 8–12（推断）+ I 子集 7–11 = 15–23；连同 D 与 hooks 回归 19.5–30 |
| Q2+Q3 合并路线 | 顺序见 5.6 | 必做四步 56.5–85.5；含期 4（条件项）68.5–99.5；期 5 可选另计 4–6 |

**下一步（2 分钟内）**：打开 `~/codes/vibeone/internal/backend/forwarder/prompt_guard.go:32-34`，对照 4.1 节，决定 K 是否进入下一迭代。

---

## 1. 范围与口径

- **输入**：
  - 第 1 轮 8 份研究（附录 A.1）；
  - 第 2 轮 3 组验证（T1–T5、S1–S6、M1–M7）；
  - PM 与技术各一份逐簇评估（原始输出见 A.6）；
  - 3 份会话查看设计及其评审打分（原始输出见 A.6）。
- **撰写时的补充核对**：只读核对了 5 处事实（接管快照不刷新、Restore 整份替换、Codex 整份覆盖、tools 模块行数、CSP 与 usage.json 保留条数），结果并入第 7 章 W1–W5。修订时又补了 3 处（W6–W8），报告完成后补了接管抹配置的探针实测（W9）。
- **人日口径**：两份评估都按「有经验工程师 + AI 辅助」估算，均为估算。已在 3.4 收口的项（J 阶段 1、I 子集、D）只写选定范围的数字，另一视角的数字留在 3.3/3.4 表内备查；未收口的项（K、J 阶段 2）写 PM 下限到技术上限的并集区间，排期取上限。人日是工作量之和，不是日历工期。
- **没做的事**：
  - 没有运行 cc-sessions-viewer；
  - 没有在 Windows 真机验证任何结论；
  - 没有用 sqlite3 打开 `~/.vibeone` 下任何库。
- **验证的副作用**：第 2 轮探针测试在 `/tmp/tmr_verify_vibeone` 副本执行，但测试夹具的 logger 往真实的 `~/.vibeone/logs/app.log` 追加了两行 INF 日志，没有碰任何库。修订时的 W6–W8 只用 Python / grep 只读 `~/.vibeone/history` 的 JSON 文件、`~/.claude/projects` 下 agent 文件首行和 `~/.agents/skills` 文件大小，只统计键和计数，不输出内容。

---

## 2. Q1：cc-sessions-viewer 新增的「工具管理」

### 2.1 规模与节奏

| 项 | 数据 | 证据 |
|---|---|---|
| 发版 | v0.5.0（2026-09-12）新增工具管理页；v0.5.1（09-15）加热门榜；之后有未发版提交 `1b5b5f5`（项目选择器、链接到项目） | CHANGELOG；git log |
| 首次落地 | 提交 `f365521`（09-11）：94 个文件，+41,531 / -297，一次性交付 | 第 1 轮 ext-memo-bundle-infra |
| 后端 | `src-tauri/src/tools/*.rs` 共 18,278 行（含测试），370 个 `#[test]`。最大的 5 个文件：mod.rs 2,280、skills_write.rs 2,266、skills.rs 2,213、link.rs 1,726、mcp_write.rs 1,438 | 本文 `wc -l`、`grep -c '#\[test\]'` |
| 前端（实现） | Skills 约 5,338 行；Discover 约 1,412；MCP+Hooks 约 3,150；指令文件约 2,070；配置集 1,327；共享外壳约 1,680。分项之间有少量重叠，不宜直接相加 | 第 1 轮三份报告 |
| 覆盖的 agent | claude、codex、grok、agy、opencode、kimicode、pi。**不管理 Cursor**：`.cursor/mcp.json` 只作为 grok 的兼容来源，只读 | ext-mcp-hooks §3 |
| 许可 | MIT，`Copyright (c) 2026 jerrywu001`，移植需保留声明 | `/tmp/cc-sessions-viewer/LICENSE` |

### 2.2 安全模型

CHANGELOG v0.5.0 写的是「every write goes through a dry-run plan you confirm」。验证结论为 **partially**：只有 MCP 做全了（M7）。

| 写路径 | dry-run | 计划指纹（stamp） | 原子写 | 备份 | 失败处理 |
|---|---|---|---|---|---|
| MCP 增删改、启停、同步 | 有 | 有，`exists:size:mtime`，不看内容 | tmp + fsync + rename | `.bak`，只留一代 | 任一文件指纹不符就整批拒绝；写后解析失败从 `.bak` 还原；部分失败如实报告 |
| Hooks 增删 | 有 | 无，只在写入那一刻比对 revision | 有 | `.bak` | 中途失败直接返回，不回滚，也不报进度 |
| Skills 目录操作（收编、开关、修链、删除） | 有 | 无，执行时重算计划 | rename | 同目录临时备份，计划结束即删除 | 可撤销步骤逆序回滚；删除阶段开始后不回滚 |
| Skill 删除 | 有 | 无 | — | 无 | `remove_dir_all` 永久删除（skills_write.rs:1039） |
| Skill git 更新 | 确认框列出会被覆盖的文件 | 无 | — | 无 | `reset --hard FETCH_HEAD`，origin 可以是任意地址（skills_git.rs:131） |
| Skill 文件编辑器、指令文件保存 | 无 | 用打开时的 revision | 有 | skill 没有；指令文件只在原文件已存在时留 `.bak` | 指纹不符就拒写 |
| 指令文件合并 | 有 | 无 | — | 无 | 遇到第一个错误就停，不回滚 |
| 配置集导入 | 三段合并成一次确认 | 仅 MCP 段有 | 各段各自处理 | 各段各自处理 | 段与段之间不回滚 |
| Discover 安装 | 做不了 dry-run | — | — | — | 交给可见 PTY 里的 `npx skills add` |
| Hook 试跑 | — | — | — | — | 无沙箱：`/bin/sh -c` 真实执行，payload 是固定的假模板，上限 10 秒 |

**会主动联网的行为**（与 VibeOne「无遥测、网络由用户触发」冲突）
1. 打开 Discover 面板就抓 `https://www.skills.sh/trending`，并自动对榜单第一条做 GitHub 浅克隆（ToolsDiscoverPanel.vue:101、registry.rs:49）。
2. 应用启动时后台请求 GitHub Releases API 检查更新，结果缓存 24h，不自动下载（App.vue:4065、updateCheck.ts:1-3）。
3. 统计模块启动时从作者自己的域名 `https://www.js-bridge.com/api/models` 拉价格表（stats/pricing.rs:1-6, 340）。
4. Skill git 更新沿用用户的 git 配置，访问任意 origin。
5. `api.ts` 注释说 search 是「唯一会发网络请求的调用」，与上面 1–4 不符（refuted）。

**其他安全点**
- 写入目标是 symlink 时拒绝写入（util.rs:906-913）。
- 密钥打码只看键名。编辑表单里的 env 值是明文回显（推断，来自代码走读）。
- 配置集导入时，片段文件名只挡了路径分隔符，可能写到 `~/.codex/hooks.json`，而且默认勾选（推断，有代码证据）。
- Windows 链接有三级降级：symlink → `cmd /C mklink /J` → 带 marker 的副本。计划文档自己承认没有在 Windows 真机上跑过验证矩阵。

### 2.3 完整功能清单（68 项）

「写盘」列的取值：只读 / localStorage / 写盘 / 联网 / 执行命令。7 组里 Skills 拆成读、写两节，所以下面是 8 个小节。各小节与第 3 章簇代号（A–K）的对应见 3.0。

#### Skills · 读（8）

| id | 做什么 | 写盘 |
|---|---|---|
| skills-health-summary | 统计重复、两跳、成环、死链、副本过期、来自 GitHub 的 skill 数量，点角标可筛选 | 只读 |
| skills-store-discovery | 扫描 7 家 agent 的 skills 目录、3 个第三方 store（`~/.agents/skills`、`~/.skills-manager/skills`、`~/.cc-switch/skills`）和用户自加的目录，判定 user/project 作用域 | 只读 |
| skills-reference-chain | 逐跳展示每条引用链路，并算出哪些 agent 真的读得到（reachedBy） | 只读 |
| skills-bodies | 列出同名 skill 的每一份实体目录、主 body、文件树和 frontmatter | 只读 |
| skills-risk-scan | 用 17 条正则扫描，按命中位置的上下文降级，给出风险等级和命中点 | 只读 |
| skills-scope-filter | 显示 user/project 档次图标，可按档次筛选 | 只读 |
| skills-list-sort-pin-search | 排序、置顶、搜索、按 agent 过滤 | localStorage |
| skills-main-store | 选择或新增主 store（候选须满足 canBeMain，兜底 `~/.agents/skills`） | localStorage，后端不存 |

#### Skills · 写（12）

| id | 做什么 | 写盘 |
|---|---|---|
| skills-adopt | 把散落的实体目录搬进主 store，原位置换成链接 | 写盘 |
| skills-adopt-conflict | 同名但内容不同时逐文件 diff，三选一：保留主 store 那份 / 用外部那份 / 两份都留并改名 | 写盘 |
| skills-agent-toggle | 在某个 agent 的 skills 目录里建立或拆除指向主 store 的链接 | 写盘（只动链接） |
| skills-shared-dir-toggle | 对 `~/.agents/skills` 做同样的开关 | 写盘 |
| skills-repair | 死链重新接上、多跳压成一跳、清理死链 | 写盘 |
| skills-delete | 先解开所有链接再删源目录，可选择保留文件 | 写盘，永久删除 |
| skills-delete-body | 只删其中一份实体内容 | 写盘，永久删除 |
| skills-unlink-ref | 删掉一条没有 agent 在读的链接 | 写盘 |
| skills-managed-copy-resync | 对 Windows 复制降级出来的副本做指纹检测，源变了可以一键重新复制 | 写盘 |
| skills-git-update | 对来自 GitHub 的 skill 检查更新并强制更新 | 联网 + 写盘 |
| skills-project-scope-link | 把主 store 里的 skill 链接进所选项目的 `.claude/skills` | 写盘 |
| skills-editor | 内置编辑器：文件树、Markdown 预览、frontmatter 表单 | 写盘（原子写，有 revision 校验） |

#### 发现 skills.sh（5）

| id | 做什么 | 写盘 |
|---|---|---|
| discover-search | 搜索 skills.sh（`/api/search`，匿名） | 联网 |
| discover-trending | 打开面板就抓 24 小时热门榜前 80 条（从 SSR HTML 里解析） | 联网（自动发起） |
| discover-preview | 浅克隆 GitHub 仓库并 sparse-checkout，展示描述、文件和风险 | 联网 + 写缓存 |
| discover-install-terminal | 在内嵌的可见 PTY 里运行 `npx skills add <repo> --skill <id>` | 执行命令，写各 agent 目录 |
| discover-cache | 预览缓存上限 30 个仓库、200MB，按 LRU 清理，可一键清空 | 写/删缓存 |

#### MCP（13）

| id | 做什么 | 写盘 |
|---|---|---|
| mcp-aggregate-list | 把 7 家 agent 的 JSON、TOML、opencode JSON 三种格式归一成一张 server 表 | 只读，不启动 server |
| mcp-effective-shadowing | 标出生效定义、被覆盖的定义和条件生效的定义 | 只读 |
| mcp-context-budget | 读 pi 和 agy 的现成缓存，按 chars/4 估算 token，对照 200k 画条 | 只读；只有 pi/agy 有缓存，其余 server 显示「未测量」 |
| mcp-reach-sources | 「启用于」矩阵和来源文件路径 | 只读 |
| mcp-compat-read | 兼容来源：Grok 读 Claude/Cursor 配置、Pi 六档、Kimi 三档、共享 `.mcp.json` | 只读 |
| mcp-add-edit | 新增或编辑 stdio server，可以一次写给多家 | 写盘 |
| mcp-delete | 删除 server | 写盘 |
| mcp-enable-disable | 只有 codex、grok、opencode 能写 enabled，其他家只能移除 | 写盘 |
| mcp-sync-agents | 把一个定义按目标 agent 的格式翻译后写过去 | 写盘 |
| mcp-write-engine | dry-run 计划、stamp 整批拒绝、部分失败报告 | 写盘引擎 |
| mcp-json-span-edit | `~/.claude.json` 只替换顶层 `mcpServers` 那一段字节 | 写盘 |
| mcp-toml-edit | 用 toml_edit 编辑 `config.toml`，保留注释，永不写 `type` | 写盘 |
| mcp-secret-mask | 按键名给 env、headers、URL 打码 | 只读 |

#### Hooks（7）

| id | 做什么 | 写盘 |
|---|---|---|
| hooks-aggregate-by-command | 把各家的 hook 按命令归并展示 | 只读 |
| hooks-sources-events | 每家只列实证过的事件（claude 14 个、codex 12 个等） | 只读 |
| hooks-add | 按「多个事件 × 多个 agent」添加 | 写盘 |
| hooks-remove-by-landing | 按落点删除整行或某一家 | 写盘 |
| hooks-managed-protection | 用三道闸防止误删本应用自己的回合信号 hook | 只读保护 |
| hooks-test-run | 用固定的假 payload 真实执行命令，上限 10 秒 | 执行命令，无沙箱 |
| hooks-write-engine | JSON 整文件重新序列化、TOML 用 toml_edit、写 `.bak`，没有计划 stamp | 写盘 |

#### 全局指令文件（8）

| id | 做什么 | 写盘 |
|---|---|---|
| memo-discover-effective | 找出 7 家 agent 的全局指令文件，以及回退读取、额外读取的链路 | 只读 |
| memo-row-states | 行状态：回退 / 缺失 / 片段 / 额外读到 / 断链 / 不支持 | 只读 |
| memo-import-fragments | 解析第一层 `@import` | 只读 |
| memo-cascade-warning | 提示「改这一份，这几家也会读到」 | 只读 |
| memo-edit-save-conflict | 内置编辑和保存；revision 不符时给出冲突 diff | 写盘（`.bak` 一代） |
| memo-takeover | 某家处于回退状态时，给它新建自己的文件，预填当前生效的内容 | 写盘 |
| memo-fork-diff-sync | 同名但内容不同时并排 diff，以其中一份覆盖另一份 | 写盘 |
| memo-dup-merge | 同名同内容的文件合并进主 store，原位建链接（无回滚） | 写盘 |

#### 配置集（2）

| id | 做什么 | 写盘 |
|---|---|---|
| bundle-export | 导出 MCP、hooks、指令文件原文和 skills 清单；凭据值不导出，指令文件原文里的秘密抹不掉 | 写盘（用户选择的文件） |
| bundle-import | 按 agent 勾选，三段计划合并成一次确认后写入 | 写盘（多家 agent 的配置） |

#### 共享写入机制（13）

| id | 做什么 | 写盘 |
|---|---|---|
| infra-tool-surface | ToolSurface 抽象：7 家 agent 的路径、能力位、是否安装 | 只读 |
| infra-plan-preview | 通用计划结构 PlanView 和确认框 | — |
| infra-plan-transaction | Skills 写操作：可撤销步骤在前、删除排最后、失败时逆序回滚 | 写盘机制 |
| infra-revision-atomic-backup | 文件指纹、原子写、`.bak`、计划 stamp | 写盘机制 |
| infra-partial-failure-rollback | 三种失败语义：撤销栈 / 如实报告 / 首错即停 | — |
| infra-textdiff-split | LCS 行 diff（800 行上限）和并排视图 | 只读 |
| infra-external-change-detection | 不用文件监听，窗口 focus 时重扫并比对指纹 | 只读 |
| infra-cross-platform-link | symlink → junction → 带 marker 副本的三级降级，以及安全删除 | 写盘机制 |
| infra-link-body | 链接判定（含 Windows reparse point）和真身路径解析 | 只读 |
| infra-scoped-file-rw | skill 目录内限定作用域的读写 | 写盘机制 |
| infra-project-scope-picker | 工具页的项目选择器（1b5b5f5） | localStorage |
| infra-shell-nav-shortcuts | ⌘K 开合工具页、tab、agent 过滤、Esc | — |
| infra-code-editor | 零依赖编辑器：textarea 上叠一层高亮 | — |

---

## 3. Q2：哪些可以加入 VibeOne

### 3.0 簇代号图例

簇名来自第 3 轮逐簇评估（eval-pm / eval-tech，见 A.6）；feature id 的归属是本文按簇名整理的。

| 簇 | 名称 | 对应 2.3 的 feature | 项数 |
|---|---|---|---|
| A | Skills 只读体检 | Skills · 读 全部 | 8 |
| B | Skills 写 | Skills · 写 全部 | 12 |
| C | skills.sh 发现 | 发现 skills.sh 全部 | 5 |
| D | MCP 只读清单 | mcp-aggregate-list、mcp-effective-shadowing、mcp-reach-sources、mcp-compat-read、mcp-secret-mask | 5 |
| E | MCP 写 | mcp-add-edit、mcp-delete、mcp-enable-disable、mcp-sync-agents、mcp-write-engine、mcp-json-span-edit、mcp-toml-edit | 7 |
| F | Hooks | Hooks 全部 | 7 |
| G | 全局指令文件 | 全局指令文件 全部 | 8 |
| H | 配置集 | 配置集 全部 | 2 |
| I | 共享写入基础设施 | 共享写入机制 全部 | 13 |
| J | MCP 上下文税与 Tool Search | mcp-context-budget；其余是 VibeOne 独有问题（接管后 Tool Search 被关） | 1 |
| K | Cursor skills 描述符上限 | 无对应外部功能，VibeOne 独有 | 0 |

### 3.1 最终建议

1. **不做**：B skills 写操作、C skills.sh 发现、E MCP 写、F Hooks 面板、G 指令文件编辑、H 配置集。**暂缓**：A skills 只读体检（P3）。
2. **立即做 K（P0）**：修正上限（保留全部 name/path，只压缩描述），加计数，在 Cursor 页加一行状态。
3. **做 J 阶段 1（P1）**：Claude Code 页加一行「MCP 工具按需加载：已关闭（经本地中继）」，并显示中继内存里统计的 `mcp__` 工具数和字节数（标注为估算）。
4. **I 子集（写入契约）、D（只读 MCP 清单）、F 的回归用例并入 F01**，不单独立项。F01 与 K 并行排在最前：P1–P3 是现有用户的线上 bug（见 3.5），backlog 也建议先完成 F01（`docs/research/2026-09-14-functional-backlog.md:216`）。
5. **其余每季度复议一次**，依据是 GitHub issue 和工单的分类计数（产品无遥测）。

**理由**
1. **同质化**：cc-switch（约 13.3 万 star，免费）已经有 MCP、Skills、Prompts、Sessions 四个面板；原生的 `claude mcp`、`codex mcp`、`npx skills`（30 天下载 3,404 万次）和 Cursor Customize 已经覆盖了增删和启停。付费产品做同样的功能拿不到溢价。
2. **写入冲突**：F01 落地之前，任何写接管文件的功能都会被快照整份恢复，而且是静默回退（见 3.5）。
3. **违背原则**：skills.sh 发现与 backlog §5「暂不新增第三方插件市场」冲突（该文件是未提交草稿，约束力打折），还会带来自动出网和第三方代码执行。
4. **独占位置**：K 和 J 只有中继能看到、能修，竞品和原生工具都不在请求路径上。
5. **导航空间**：新增一个一级分组后侧栏约 659px，超过 MinHeight 600（推断，按 08-14 spec 公式计算）。所有 do 项都放在现有的客户端页里。

### 3.2 skills / MCP 管理：PM 与技术两个视角

**Skills 管理**

| # | PM 视角 | 技术视角 |
|---|---|---|
| 1 | Cursor 用户已经有 Customize 页，统一读 `~/.agents`、`~/.cursor`、`~/.claude`、`~/.codex` 四套目录（M5）；再做一个本地管理页属于重复建设 | VibeOne 写入层按设计拒绝 symlink，生产代码里没有任何建链实现；Windows junction 要么走外部命令，要么调 DeviceIoControl |
| 2 | 装得越多，经 VibeOne 被丢掉的越多（M1），先修 K | junction 的 `is_symlink` 为 false，判断错了会递归删除源目录 |
| 3 | cc-sessions-viewer 工具管理上线 4 天，v0.5.0 下载 202 次，落在历史单版 106–409 次区间内（窗口短，弱信号） | Codex 接管会整份覆盖 config.toml，清掉 `[[skills.config]]`（codex.go:37-86） |
| 4 | 写操作风险高（永久删除、`reset --hard`）；cc-switch #3082 用户原话「第三方工具不应该碰MCP和插件」 | 只读体检不在接管快照范围内，不需要 F01，可以和 K 共用 skill 身份规则 |
| 5 | 结论：A defer（P3），B、C reject | 结论：A do-conditional（P2，8–11 人日），B defer（收窄版 14–19），C reject |

**MCP 管理**

| # | PM 视角 | 技术视角 |
|---|---|---|
| 1 | 「看占用」已被原生 `/context` 覆盖，能按工具、按 server 显示，并区分 deferred（T5） | go.mod 里没有 TOML 库；overlay 的手写扫描器没有导出，需要抽成共享包 |
| 2 | 独有价值在于信任：F01 接管前后给出「N 个 MCP server 已保留」的核对结果 | `~/.claude.json` 和 Claude Code 自己并发写。Claude Code 用 `${file}.lock` 目录锁（推断，依据是二进制字符串）；VibeOne 写 `~/.claude.json` 只有进程内锁（`clientTakeoverLocks`，vibe-clients 报告），与 Claude Code 的锁不互通 |
| 3 | 原生 `claude mcp`、`codex mcp` 和 Cursor Customize 已经能增删启停 | Codex MCP 在 config.toml，F01 是硬前置；Claude MCP 在 `~/.claude.json`，不在快照内，F01 不是硬前置，但需要锁互操作 |
| 4 | cc-switch #3082、#4699 反复出现「写回」投诉，用户对第三方改配置的信任门槛高 | Go 的 `encoding/json` 写 map 会重排键，需要成员级区间编辑 |
| 5 | 结论：D 随 F01 做（P2），E reject，J 做 | 结论：D do-conditional（P2，12–16），E defer（P3，21–29，不含 F01 和 I） |

### 3.3 逐簇评估矩阵（综合结论）

| 簇 | 综合结论 | 优先级 | 人日（PM / 技术，估算） | 前置条件 | 落点 |
|---|---|---|---|---|---|
| **K** Cursor skills 描述符上限 | **do** | **P0** | 3–5 / 4–7 | 无硬前置；先补 `guardSkillDescriptors` 的现状测试 | `/clients/cursor` 只读状态行，与 CursorAccountCard 分开 |
| **J** MCP 上下文税与 Tool Search | **do**（分阶段） | 阶段 1 P1；阶段 2 P2；阶段 3 defer | 阶段 1：2–3.5 / 7–9；阶段 2：8–12 / 11–16；阶段 3：9–14（PM） | 阶段 1 无；阶段 2 需要 F06 探针和 I/F01 写入契约；阶段 3 需要两套用量合一和 F04 | `/clients/claude-code` 状态行；探针结果归入 F06 |
| **I** 共享写入基础设施 | do-conditional，随 F01 | P1 | 7–11 / 21–30（不含 F01 本体 8–12，推断）；收口取子集 7–11 | 与 09-09 评审未处理项（其中公证为 P0）协调排期；shared contract 需确认；生命周期锁串行 | `internal/clients` + overlay；客户端页的变更摘要 Drawer |
| **D** MCP 只读清单 | do-conditional，随 F01 | P2 | 4–6.5（增量）/ 12–16 | F01 同批；TOML 扫描器抽成共享包；严格读 | `/clients/claude-code`、`/clients/codex` 只读分区 |
| **A** Skills 只读体检 | defer（技术评为 do-conditional P2） | P3 | 缩小版 2.5–4.5 / MVP 8–11 | K 上线并稳定，且有付费用户的需求证据 | 重启时放进 Cursor 页「上下文注入」分区 |
| **F** Hooks | 不做面板；在 F01 加回归用例 | N/A | 回归用例 0.5；若做面板 9–13 / 16–21 | F01 | 测试 |
| **E** MCP 写 | 不做（PM reject / 技术 defer P3） | N/A | 若做 12–17 / 21–29 | F01、I、锁互操作、D 已上线 | — |
| **G** 全局指令文件 | 不做；rules 截断计数并入 K，上下文摘要并入 F02 | N/A | 若做 13–17 / 编辑版 18–25 | — | — |
| **B** Skills 写 | 不做（PM reject / 技术 defer P3） | N/A | 若做 20–30 / 收窄版 14–19，对等版 34–46 | F01、I、链接包、Windows 真机矩阵 | — |
| **C** skills.sh 发现 | reject | N/A | 若做 9–13 / 15–20 | backlog §5 被正式修订 | — |
| **H** 配置集 | reject | N/A | 若做 7–9 / 13–17 | — | — |

### 3.4 PM 与技术的分歧和收口

| 簇 | PM | 技术 | 差异来源 | 收口 |
|---|---|---|---|---|
| K | 3–5；请求路径上按 realpath 去重 | 4–7；MVP 不做 EvalSymlinks，按 (name, 描述哈希) 去重 | 请求路径做文件 IO，Windows 行为不一致 | 已定：MVP 按 (name, 描述哈希) 去重；realpath 等 Cursor 是否自行去重核实后再评估（8.3）。人日仍写并集 3–7 |
| J 阶段 1 | 2–3.5；内存里只保留最近一次请求 | 7–9；按天、按 server 做内存聚合，外加 1–5MB 请求体 bench | 技术范围更大 | 按 PM 范围交付，排期用 2–3.5；bench 留在测试里 |
| D | 4–6.5，作为 F01 增量：只做清单和核对 | 12–16：覆盖链、项目 `.mcp.json`、接管快照中的 server 名、打码 DTO | 技术范围更大 | 按 PM 范围，排期用 4–6.5；覆盖链等需求证据出现再做 |
| I | 7–11 | 21–30：含 jsonspan、claudelock，供 E/F 使用 | 技术把后续写功能的底座一起算了进去 | F01 只做需要的子集（tomledit、fsstamp、受管清单、路径统一），排期用 7–11；jsonspan、claudelock 等 E 立项再做（推断） |
| A | defer P3 | do-conditional P2 | 需求证据和同质化的权重不同 | 取 PM：只把与 K 有关的切片并入 K |

### 3.5 必须先修的问题与前置条件

- **P1–P3 是线上 bug**：现有用户每次停服务、退出都会遇到，与做不做工具管理无关。所以 F01 与 K 并行排在最前，与 backlog「建议先完成 F01」（`docs/research/2026-09-14-functional-backlog.md:216`）一致。它们同时也是任何写接管文件功能的前置。
- **P4、P5** 就是 K、J 本身；**P6** 是会话查看期 0 的前置。

| # | 问题 | 证据 | 用户可见后果 | 归属 |
|---|---|---|---|---|
| P1 | 接管快照在第一次捕获后**永不刷新** | `internal/clients/snapshot.go:73-101`（已有条目直接返回）；非测试代码中没有删除 `manifest.Clients` 条目的语句（W1） | 快照永远停在第一次接管那一刻，之后每次恢复都回到这个旧状态 | F01 |
| P2 | 停服务和退出时**整份恢复** settings.json / config.toml | `snapshot.go:198-243`（注释写着「高危整份替换」）；`internal/client/lifecycle_stop.go:42`（停服务）、`:116`（退出）；`internal/client/clients.go:145-170`（W2）；探针复现（W9） | 接管期间用户改过的 `~/.claude/settings.json`（hooks、permissions、自己加的 env），在停服务或退出后被还原；只在备份目录留有副本，界面不提示 | F01 |
| P3 | Codex 接管**整份覆盖** config.toml | `internal/clients/codex.go:37-86`（注释「整份覆盖写盘」）（W3） | 接管期间 live 文件里没有 Codex 的 `[mcp_servers]`、profiles、`[[skills.config]]`，Codex 的 MCP 不可用；接管期间用 `codex mcp add` 加的条目，停服务或退出时就被快照整份恢复抹掉（P2），下次启动服务 applyCodex 再整份覆盖一次（W9 探针实测：原有 `[mcp_servers.original]` 在接管期间不在 live 文件里；接管期间新增的 `[mcp_servers.user_added]` 在重新接管和 Restore 后都不存在。探针在临时 HOME 下运行，没有读用户的真实文件） | F01 |
| P4 | Cursor skills 描述符上限 32 个，超出部分**静默丢弃** | `prompt_guard.go:32-34, 214-241`；真机 600/600（M1） | 用户在 Cursor 里点名第 33 个以后的 skill，模型不知道它存在，而 Customize 页里明明能看到 | K |
| P5 | 接管后 Tool Search 被关闭，**没有任何提示** | `clients/claude.go:48`；Claude Code 2.1.272 的 `gw()`（T1、T2） | MCP 工具定义每轮全量进上下文，更早触发 compaction。用户自己开了 `ENABLE_TOOL_SEARCH` 而渠道不支持时，可能每条消息都返回 400，也可能返回 200 但 MCP 工具静默「找不到」（T3：第三方上游有读不懂 tool_reference 而静默退化的案例，见 7.1 T3 证据），VibeOne 界面都没有提示 | J |
| P6 | webview 没有 CSP，而 Go 绑定对页面脚本全部可见 | `frontend/index.html` 没有 CSP（本文 grep 为空）；`frontend/bindings/.../proxyservice.js` 导出 `LoadUserConfig`、`SaveUserConfig`、`InstallCursorCA`、`ApplyClientTakeover`（评审抽查） | 如果把 SKILL.md、transcript 或上游错误文本当 HTML 渲染，恶意内容可能读走 API Key、改上游地址、安装 CA（推断，没有做 PoC）。**任何渲染第三方内容的功能之前都必须先处理** | 会话查看期 0 |

### 3.6 推荐 MVP 与分期（Q2 部分）

人日为估算；已收口项只写选定数，另一视角的数字见 3.3。

| 期 | 内容 | 人日 | 前置 | 验收（无遥测） |
|---|---|---|---|---|
| 1 | K：修上限、加计数、Cursor 页状态行、补单测 | 3–7（PM 3–5 / 技术 4–7 的并集） | 无 | 单测：收到 = 完整保留 + 仅名称 + 去重 + 超绝对上限，四个数之和守恒；绝对上限以下的描述符全部保留 name（单测覆盖 40 个、150 个、超过绝对上限三档）；真机 history 新会话首轮保留的 name 数 = 收到数 − 去重数 − 超绝对上限数（只数数量）；`file_store_bench_test.go` 的 48 会话并发基准在 ±10% 内 |
| 1（与 K 并行） | F01 + I 子集 + D 只读清单 + hooks 回归用例 | 19.5–30（F01 本体 8–12 推断 + I 子集 7–11 + D 4–6.5 + 0.5） | shared contract 确认；与 09-09 评审未处理项（其中公证为 P0）、backlog F03（第一批）/F08（第二批）协调排期 | 真机往返：接管 → 新增 MCP/hook → 停服务 → 恢复，条目仍在；PR 附输出 |
| 2 | J 阶段 1：状态行 + 内存计数 | 2–3.5 | 无 | 状态行与 `claude --debug` 输出的 `[ToolSearch:optimistic] disabled` 一致 |
| 3 | J 阶段 2：可选开关 | 8–16（PM 8–12 / 技术 11–16 的并集） | F06 探针；I 写入契约 | 开启后，`app.log` 中含 tool_reference/defer_loading 的 400 计数为 0；开启后切换到未通过探针的 Provider，行为符合 4.2 选定的路线（a 提示并关闭开关，或 b relay 降级改写），不出现会话中途持续 400 |
| 季度复议 | A 缩小版；B/E/F/G 是否重启 | A 2.5–4.5（PM） | 付费用户的需求证据 | issue 和工单的分类计数 |

---

## 4. VibeOne 特有机会：J / K（以验证结果为准）

两簇都**没有被推翻**，但都有需要修正的说法，下面按验证后的版本写。

### 4.1 K：Cursor skills 描述符上限（P0）

**验证状态**：M1 confirmed，附 4 处修正。

**事实**
1. 常量在 `prompt_guard.go:32-34`：单条描述 800 字符、描述总长 16000、最多 32 个。`guardSkillDescriptors`（:214-241）按输入顺序保留，超出的**整条丢弃，连 name/path 都不留**。不打日志，界面无提示，没有测试。
2. 实测（go test overlay 注入，主工作区没有落文件）：40 个 × 300 字符 → 留 32 个；40 × 800 → 留 20 个；40 × 1000 → 留 20 个，且全部带截断提示；空描述 → 0 个；非首轮 → nil。
3. 真机：`~/.vibeone/history` 最近 600 个会话首轮**全部正好 32 个**。组成是 24 个 Cursor 内置 skills-cursor，加上 8 个 `~/.claude/skills` 里字母序最靠前的。描述总长只有 6516，卡住的是数量上限。
   - 修订复测（W6）：按 `context.json` mtime 取最近 600 个会话，读 `state.json` 的 `subagent_type_name`：explore 546、generalPurpose 40、shell 1、主会话 13。各类首轮 `skillOptions.skillDescriptors` **全部是 32 个**（explore 546/546）。所以子代理同样带着 skill 清单，K 放宽上限后的首轮增量会作用在约 98% 的新会话上。
   - 当前 32 个描述符的 `skillOptions` 序列化后中位数约 14KB，约占 `context.json` 中位数 1.43MB 的 1%。
4. 本机实际有：`~/.agents/skills` 63 个（递归统计；顶层 49 个）、`~/.claude/skills` 50 个、`~/.codex/skills` 50 个 SKILL.md。
5. 同类做法对比：Claude Code 按上下文 1% 设预算，保留全部名称、只压缩描述；Codex 按 2% 上下文或 8000 字符，省略时给 warning。VibeOne 是三者里最差的。

**对原说法的修正**
- 单条超过 800 字符的截断不完全静默：描述里插入了 truncated 提示，但只有模型看得到。本机 history 中 1123/2391 个会话出现过 `truncated: skill.description` 标记（修订时 grep）。
- 实际上限取决于描述长度：描述都接近 800 字符时只能留 20 个。
- 丢弃的是 Cursor 发送顺序里靠后的，与使用频率、相关性无关。
- 只作用于首轮（`turnSeq==1`）的静态 context。

**推断**：`~/.claude/skills` symlink 到 `~/.agents/skills` 时，同一个 skill 会以两个路径出现。VibeOne 按路径字符串去重，去不掉，两份一起占名额。前提是 Cursor 发送前没有自己按 realpath 去重，这一点未验证。

**MVP**
1. 保留全部 name+path；按模型上下文窗口（modelcaps）计算预算，只压缩描述，另设绝对上限。
2. 预算按会话类型分档：主会话（`subagent_type_name` 为空）按上一条计算；子代理会话默认用同一算法，但若 `file_store_bench_test.go` 的 48 会话并发基准回归超过 10%，子代理降为「仅名称」。依据是子代理占新会话约 98%（W6），而 common-mistakes 记录过约 150 个子代理并发扇出时 `context.json` 全量重写拖垮后端。
3. 去重键用 (name, 描述哈希)，请求路径上不做磁盘 IO。
4. 记录 收到 / 完整保留 / 仅名称 / 去重 / 超绝对上限 五个数，写一行 `app.log`，内存里保留最近 N 次，不写进 history 的 `state.json`。
5. Cursor 页状态行注明「新会话生效」。
6. 同批只计数、先不改：
   - `guardCursorRules`（40 条 / 24000 字符，prompt_guard.go:30-31）；
   - `guardAgentSkills`（prompt_guard.go:35-36、121、243-262）：用户显式选中的 `SelectedSkills` 超过 16 个的整条丢弃，每个 SKILL.md 正文截到 6000 字符（按 rune 计，:334-342）。本机 `~/.agents/skills` 顶层 49 个 SKILL.md 中 31 个超过 6000 字节、28 个超过 6000 字符（W8），用户点名的 skill 模型可能只拿到截断后的正文，与 K 同类；
   - MCP 描述符（没有任何上限）。

**风险**
- 每个新会话的首轮 token 增加，首轮缓存必然 miss。
- `context.json` 仍是全量重写，体积变大会放大多会话扇出时的写入成本。按比例推算，150 个描述符全保留约 66KB，约占中位数的 4.6%（推断）；用 `file_store_bench_test.go` 回归，已写进验收（3.6）。

### 4.2 J：MCP 上下文税与 Tool Search（阶段 1 P1）

**验证状态**

| 编号 | 说法 | 状态 | 要点 |
|---|---|---|---|
| T1 | 自定义 `ANTHROPIC_BASE_URL` 时 Claude Code 默认关闭 Tool Search | confirmed | 文档 mcp.md「Configure tool search」；2.1.272 二进制里 `gw()` 只认 host 精确等于 `api.anthropic.com`。`ENABLE_TOOL_SEARCH` 为非空值时不走默认回退；设了 `CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS` 时一定关闭 |
| T2 | VibeOne 写入 `ANTHROPIC_BASE_URL`，没有设 `ENABLE_TOOL_SEARCH` | confirmed | `claude.go:48`；`claudeEnvForRelay` 只写 7 个键；全仓 grep 无结果；Claude Desktop 3P profile 也没有 `toolSearchEnabled` |
| T3 | 中继能否透传 Tool Search 需要的字段 | partially | 中继能完整透传 beta header、`defer_loading`、`tool_reference`（探针 PASS）。「经过转换链路」的说法前提不对：Claude Code 路径没有协议转换。第三方上游可能返回 400，也可能静默退化 |
| T4 | 中继能实测 MCP 税 | partially | 只能拿到字节数和工具数，拿不到 token 数；deferred 工具也在 tools 数组里；现有管线没有记录 |
| T5 | 原生已有占用视图，削弱这个功能的价值 | partially | `/context` 能按工具、按 server 显示 token 并区分 deferred，所以「占用面板」价值不大；差异点在诊断、跨会话趋势、零调用 server |

**影响量级**：Anthropic 文档的例子是 5 个常见 MCP server 约占 55k token，Tool Search 通常能省 85% 以上；dev.to 对同一请求实测开启 20,819 token、关闭 60,989 token。缓存命中时费用影响小，主要代价是上下文被挤占，文案不能写成「多花钱」。

**分阶段**
1. **阶段 1（P1）**：只读状态行。如实显示 settings.json 里用户自设的两个开关键（只读键名和值，不读其他 env），并显示中继内存里「最近一次请求 N 个 mcp__ 工具、非 deferred 约 X KB（估算）」。不落盘。
2. **阶段 2（P2）**：可选开关，四个前提同时满足才允许打开：
   - 四档真实 ModelID 都 ≥ Claude 4.5；
   - 每个涉及的 Provider 通过探针：返回 200，且模型确实调用了被引用的工具；
   - Provider 自定义头里没有 `anthropic-beta`（`forward.go:87` 会覆盖客户端的值）；
   - 用户没有设 `CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS`。
   写入沿用 `claude_ext.go` primaryApiKey 的双重证据模式，不加进 `claudeManagedEnvKeys`（否则会抹掉用户自设的值）。
3. **阶段 3（defer）**：跨会话趋势、零调用 server 识别（需要 OTel 提取 tool_name，外加白名单三处同步和 migration）；中继对未通过探针的上游做降级改写。

**热切换冲突（阶段 2 必须先解决）**：开关写在 settings.json，是静态的，而 VibeOne 切 Provider 不改客户端文件。切到不支持的渠道后，Claude Code 会在会话中途持续返回 400，不会自动降级。两条路线（推断）：
- a) 切换时新渠道没过探针，就提示并关闭开关（需要重启 Claude Code）；
- b) relay 降级改写：去掉 `defer_loading`，把 `tool_reference` 转成文本，剔除 beta token。

---

## 5. Q3：会话查看能否与现有功能集成

### 5.1 结论

1. **能集成，但只能只读、现读源文件。** facts-only 已经清空了原文证据层（011 迁移），artifact/search 读不到正文；cc-sessions-viewer 本身也不建持久索引。
2. **差异化在 Cursor 中继会话。** `~/.vibeone/history` 有 2391 个会话、1.5GB，含注入上下文、中继注入、推理、压缩摘要、上游错误。cc-switch 和 cc-sessions-viewer 都不支持 Cursor。
3. **推荐混合方案**：以 design-cursor-diff 为骨架（34.5 分），嫁接 design-mvp 的用量下钻和子代理回填做法，design-workbench 只取安全底座。
4. **Claude/Codex 回放放最后，并设 go/no-go 门**：只有期 1–2 发版后在 issue 或工单里出现需求，才做。
5. **Claude 子代理灌水是期 4（Claude 下钻与回放）的前置，也是现有 KPI 的独立 bug**：会话数 KPI 按全时段估算虚高约 16 倍，不修的话下钻列表会被 agent-* 淹没。首发（期 0+1）只做 Cursor，不依赖它。

### 5.2 cc-sessions-viewer 会话功能 22 项 × VibeOne 处置

来源：`/tmp/tmr/ext-sessions.json`（第 1 轮）。「期 N」指 5.6 的混合分期。

| id | 做什么 | 处置 | 理由 |
|---|---|---|---|
| sessions-project-list | 按 agent 归组的项目列表，含书签、worktree 注入 | 改造 | 不建项目树。Claude/Codex 经 `collector_cursors` 解析源文件（5.8），Cursor 按 history 会话列出（期 1） |
| sessions-session-list-paging | 会话列表分页、懒加载角标 | 纳入期 1（Cursor）/ 期 4（Claude/Codex） | 期 1 为 Cursor 会话 tab；期 4 由用量明细按 SessionID 分组进入 |
| sessions-replay-claude | Claude 会话回放（thinking / tool / patch / 图片 / 系统注入） | 纳入期 4（go/no-go） | 移植归一逻辑并保留 MIT 声明；不移植 v-html 渲染；按字节游标分页 |
| sessions-replay-codex | Codex rollout 回放 | 纳入期 4（go/no-go） | 同上；性能门槛按真机 213MB 文件定 |
| sessions-chat-renderer | 工具配对、虚拟滚动、尺寸闸门、diff、Mermaid、图片灯箱 | 改造（期 1 起） | 只取工具配对和尺寸闸门思路；不移植 v-html、Shiki、图片磁盘缓存（5.8） |
| sessions-live-tail | 打开中的会话自动追加（notify + 轮询） | 不做 | cc 内存事故的机制之一；只做「有新内容 · 刷新」（5.8） |
| sessions-global-search | 无索引全局搜索 | 不做 | 12GB 无索引全库扫描；只保留当前窗口内查找（5.8） |
| sessions-prompt-rail | 跳到提问导轨、视图内 ⌘F | 暂不排期 | 纯前端只读，没有原则冲突；期 1/期 4 验收后按需求再加 |
| sessions-view-history | 浏览历史、最近项目、会话置顶 | 不做 | 会话管理器形态，与 cc-switch 同质（5.8） |
| sessions-rename-sync | 改名并同步回 CLI | 不做 | 往 JSONL 追加记录、改写 Codex `session_index.jsonl` 并 UPDATE 其 state sqlite，属于写 agent 数据 |
| sessions-trash | 软删除回收站 + 保留期自动清理 | 不做 | 移动或永久删除 `~/.claude`、`~/.codex` 源文件；默认 30 天保留期到期后自动永久清空（需先 ack），另有跳过回收站的硬删除。Cursor history 的删除只在期 5 / F04 做，且要二次确认 |
| sessions-export | 导出 MD/HTML/JSON | 不做 | 5.8；期 2 只做「复制脱敏摘要」 |
| sessions-resume | 内嵌 PTY 或外部终端 resume | 不做 | 形成 webview → exec 链路，与中继定位无关（5.8） |
| sessions-gui-chat | 应用内续聊 Claude/Codex、/fork、btw 侧聊 | 不做 | 长驻 `claude --print` / `codex app-server` 进程等于在 VibeOne 里执行 agent；/fork 克隆写新 JSONL，btw 关闭时删除 fork 文件。执行链路和写 agent 数据两条都越界 |
| sessions-stats | token 与成本统计、模型价目表 | 不做 | VibeOne 已有 facts-only 用量管线和定价目录；cc 价目表从 js-bridge.com / models.dev 联网拉取 |
| sessions-usage-badges | 会话 token 角标、上下文进度、账号 5h / 周额度徽标 | 不做 | 额度徽标从钥匙串取 Claude OAuth token 调未公开的 `api.anthropic.com/api/oauth/usage`、起 `codex app-server` 查额度，前端每 60s 轮询：读凭据 + 自动联网，违背「无遥测、网络由用户触发」。会话 token 数由期 4 抽屉从事实表给出 |
| sessions-tray-stats | macOS 菜单栏今日 / 7 天 / 月统计 | 不做 | 每 300s 后台重扫近 30 天会话；VibeOne 是单窗口控制台，已有用量页 |
| sessions-panes-tabs | 分屏、标签、布局持久化 | 不做 | 与单窗口控制台 IA（侧栏 + 状态条 + 抽屉）冲突 |
| sessions-codex-flags-archive | Codex 内部线程 / 归档过滤、排名徽标、`codex archive` | 改造（只取思路） | 只借「内部线程默认隐藏」，对应期 1 默认隐藏子代理、期 3 口径修正；不读 Codex state sqlite（外部 WAL 库直开有风险，推断），不调 `codex archive`（写），不调 app-server |
| sessions-worktrees | 创建 / 删除 git worktree，删除前软删会话 | 不做 | 写操作，且与中继无关 |
| infra-memory-storage | 图片外置缓存、存储面板、后台 GC | 改造 | 只取「内存 LRU 有上限、设置页可见可清」（期 1 索引 LRU ≤32MB）；不做图片磁盘缓存、附件搬移、后台 GC |
| sessions-turn-hooks | 回合状态 hooks（tab 运行态、通知、桌宠） | 不做 | 往 `~/.claude/settings.json`、`$CODEX_HOME/hooks.json` 等写 hook 并执行外部脚本。与接管快照是同一类冲突：接管期间装的 hook 在停服务 / 退出时被整份恢复抹掉（3.5 P2） |

### 5.3 两边现有能力

| 维度 | cc-sessions-viewer | VibeOne |
|---|---|---|
| 索引 | 无持久索引，按需读源 JSONL；内存缓存封顶（扫描缓存 20k 条、搜索正文 64MB） | facts-only：事实表 + `collector_cursors(scope, path)` 映射源文件（S2 confirmed） |
| 详情 | 全量解析整个文件；超过 32KB 的 base64 图片外置到磁盘缓存 | 无 UI 调用方；`ListUsageRequests`、`GetUsageSession` 已导出，state 层有休眠代码（S3） |
| 子代理 | 直接子代理折叠到父会话；**workflow 子代理（本机 6,656 个、2.15GB）完全没被发现**（S5） | Claude 子代理当独立会话（S1）；Codex 有父子边（vibe-usage-sessions §1.4，`codex/facts.go:20-35`） |
| Cursor | 不支持 | `~/.vibeone/history` 独有数据源，但 `LoadConversation` 有副作用，不能复用（S4） |
| 历史 UI | — | `fee10a7` 做过事件类型列表和原始字节分页，`c9dfb1e` 整体删除，从来没有渲染式回放（S6） |

### 5.4 三个方案对比

| 方案 | 入口 | 覆盖 | 核心人日 | 差异化 | 主要问题 |
|---|---|---|---|---|---|
| **design-mvp**：用量明细下钻 | 用量页「明细」行 → 右侧抽屉；Phase 2 追加「会话数」KPI 入口 | Claude Code、Codex | Phase 0–2 共 22.5；Phase 3 另加 6 | 低：与免费竞品同质，只多了「与用量事实打通」 | 完全不覆盖 Cursor |
| **design-cursor-diff**：中继会话诊断 | Cursor 页第三个 tab「会话」+ F02 诊断抽屉；P3 经用量明细下钻 | P1 覆盖 Cursor，P3 覆盖 Claude/Codex | P0–P4 共 39–49 | 高：注入上下文、中继注入、provider_error、压缩、实际路由、缓存诊断 | calls.jsonl 给热路径加写入；P3 bump parserVersion 代价大；P3 性能门槛按 93MB（真机 Codex 最大 213MB） |
| **design-workbench**：会话工作台 | 新增一级侧栏「会话」 | 三个来源 + 全文搜索、导出、resume、实时追加 | P0–P3 共 35–41；P4 另加 5–7；格式维护每月 1–2（推断） | 中：Cursor 到 P2 才有 | 占掉侧栏最后一个位置（约 590/600px）；与 cc-switch 同质；resume 扩大攻击面；12GB 无索引搜索 |

### 5.5 评审打分

权重：用户价值 ×2、定位契合 ×2、差异化 ×1.5、工作量 ×1、风险 ×1、原则合规 ×1。满分 42.5；原则合规 ≤2 一票否决（本轮无）。

| 方案 | 用户价值 | 定位契合 | 工作量 | 风险 | 原则合规 | 差异化 | 总分 |
|---|---|---|---|---|---|---|---|
| design-cursor-diff | 4 | 5 | 2 | 3 | 4 | 5 | **34.5** |
| design-mvp | 3 | 4 | 3 | 4 | 5 | 2 | 29 |
| design-workbench | 3.5 | 2 | 1 | 2 | 3 | 3 | 21.5 |

**评审抽查后要纳入计划的修正**
1. usage.json 的 turn 事件 ID 是 `turn::<conversationID>::<turnSeq>`（forwarder/token_usage.go:452-459），HistoryEntry 也自带 request_id 和 turn_seq。所以会话页关联用量事件可以只在读侧做，不必改上游同步文件（推断，期 0 验证）。
2. 修 Claude ParentID 时不 bump parserVersion（当前 `claude-jsonl-v2`，`collector/claude/roots.go:19`）。bump 会让约 8k 个文件全量重读（仅 agent-* 就 2.36GB），还得配清理旧作用域行的迁移（common-mistakes「bump index_version 会让旧行永久孤儿」）。改用标记表 + 只读每个 agent-* 文件首条记录回填，机制和 IO 量见 5.6 期 3。这是对第 2 轮验证建议的有意偏离：verify-session-data 原文写的是「要补 ParentID 就得改 raw.go 解码并 bump parserVersion」，并且要带旧作用域清理迁移（已在 `/tmp/tmr/round2-journal.json` 复核）。
3. Claude/Codex 回放的性能门槛按真机最大文件定：Codex 213MB。
4. 默认走 in-process usage 客户端（usage_desktop.go:64），可选接口能用；但 IPC 客户端仍接在 deps 里（:131），需要显式降级。
5. 三个方案的共识：CSP 加零 v-html 守卫，放进期 0 必做（P6）。

### 5.6 推荐混合分期

核心为期 0 至期 4，合计 36–43 人日（估算）。期 1 完成即可首发，累计 13–15 人日。
每一期的共同退出门槛：CLAUDE.md 验证基线全绿，并由独立子代理完成 code review。

| 期 | 范围 | 人日 | 退出标准（摘要） | 前置 |
|---|---|---|---|---|
| **期 0** 探针与安全底座 | env-gated 探针测三类最大文件；在 usage.db 三件套副本上核对明细行与 `ListUsageRequests` 的等价性；CSP + `noUnsafeHtml.test.mjs`；两个 spike（Cursor 子代理挂父会话、usage.json 读侧 join）；800×600 线框（本地 HTML） | 3 | 预算常量表附命令输出；CSP 可行，或书面放弃并以守卫测试兜底；两个 spike 各有结论 | 用户批准 CSP（根配置）和注册新 Wails 服务 |
| **期 1** Cursor 中继会话只读回放 + 诊断条（**首发**） | 自建只读 reader（跳过 `.blobs`，以 `state.json` 为准，流式建索引，每次 open→read→close，索引 LRU ≤32MB 且可见可清）；Cursor 页 tab「会话」，默认隐藏子代理；时间线；诊断条读 `state.json` 和 usage.json；import 守卫禁止引用 `LoadConversation` 等 3 个函数 | 10–12 | 不存在的 ID 不产生目录和 `.lock`；并发 rename 返回 stale；单页 ≤1MB 且 ≤120 块；`file_store_bench_test` 在 ±10% 内；双主题、四语截图 | 期 0 退出 |
| **期 2** F02 请求诊断抽屉（精简版） | RequestDiagDrawer；EventRecord 暴露 event_id（严格解码三处同步）；provider_error 分类（启发式，标推断）；skill 截断计数 metadata；复制脱敏摘要。**不做** calls.jsonl | 6–8 | F02 适用 Cursor 的三条验收；脱敏测试；BidiAppend 基准 ±10% | 期 1；K 已先完成；批准 forwarder 写 metadata |
| **期 3** Claude 子代理口径修正（可与期 1 并行） | 新摄入：解码 sessionId/isSidechain/agentId，设 ParentID；排除 journal.jsonl。存量回填：标记表迁移 015，不 bump parserVersion（5.5 修正 2）；后台分批经 `collector_cursors` 取路径，逐个 agent-* 文件 open → 只读首条记录 → close，取 sessionId/isSidechain。不能按目录形状判断（5.7 #1）。KPI 只计主会话，另显示「另含子代理 N」 | 5–6 | 主会话数与非 agent-* 会话数相差 ≤1%，token/费用/调用数前后差为 0；迁移重复开库幂等；冷构建桶缓存不超 15s；回填读取字节数有计数，量级与下面 W7 相符 | 产品确认 KPI 口径；批准迁移 015 |
| **期 4** 用量明细下钻 + Claude/Codex 回放（**go/no-go**） | 明细行 → 抽屉（按 SessionID 分组）→ 回放；`ResolveSessionSources` 做三条点查；行对齐字节游标；超过 8MB 的行显示占位；移植 cc 的归一逻辑并保留 MIT 声明；状态枚举 | 12–14 | 97.9MB Claude、213MB Codex 文件首页 ≤1s（期 0 校准）；单页 ≤512KB；打开 10 个会话前后外部目录零写入 | 期 0 等价性核对；期 1 组件；**期 3 完成**（否则下钻列表被 agent-* 淹没）；社区或工单有需求 |
| 期 5（可选）Cursor 历史治理，并入 F04 | 占用按需计算；保留期默认关闭；删除非活动会话需二次确认 | 4–6 | 未开保留期时零删除；活动会话拒删 | 用户明确批准持久化删除 |

**期 3 回填的 IO 量（W7，2026-09-16 修订时实测）**：`~/.claude/projects` 下 agent-*.jsonl 共 7,423 个（其中 workflows 嵌套 6,667 个，比 S1 时略增），合计 2.36GB。7,423/7,423 个文件的首条记录都是 `type=user`，且含 `sessionId` 和 `isSidechain`。首行合计 66.8MB（p50 3.8KB、p99 106KB、最大 581KB），约占总量 2.8%；本机顺序读完所有首行用时约 1.8s（热缓存，冷盘会更慢，推断）。

**并行轨（不计入上面的合计）**：K 的修复优先于期 2 第 4 项（skill 截断计数），否则诊断抽屉只能把问题显示出来，修不了。

**与 Q2 合并的总顺序（建议；与 09-09 评审未处理项的相对顺序待负责人排期，见 8.1）**

人日为估算，是工作量之和，不是日历工期。

| 步 | 内容 | 人日 |
|---|---|---|
| 1 | K ∥ F01 组（F01 本体 + I 子集 + D + hooks 回归）。两者主体分别在 `internal/backend/forwarder` 与 `internal/clients`，前端落在不同页面（推断无写冲突；i18n `catalog.json` 生成物需合并后重建） | 3–7 + 19.5–30 = 22.5–37 |
| 2 | J 阶段 1 | 2–3.5 |
| 3 | 会话期 0 + 期 1 ∥ 期 3 | 13–15 + 5–6 = 18–21 |
| 4 | 会话期 2 + J 阶段 2（不含其前置 F06） | 6–8 + 8–16 = 14–24 |
| 小计 | 必做四步 | **56.5–85.5** |
| 5 | 期 4 go/no-go（条件项，前置含期 3） | 12–14；累计 **68.5–99.5** |
| 可选 | 期 5 Cursor 历史治理（并入 F04） | 4–6，另计 |

偏离说明：原稿把 F01 排在第 4 位。现在按 backlog:216「建议先完成 F01」提到第 1 步与 K 并行，理由是 P1–P3 是现有用户的线上配置丢失（3.5）。

### 5.7 数据坑

**必须处理**
1. **Claude 子代理灌水**：
   - 本机 8324 个 JSONL 里 7840 个在 `subagents/` 下（94.2%）。其中 6654 个是嵌套的 `workflows/wf_*/agent-*.jsonl`（80%），756 个是直接子代理（9%），430 个是 `journal.jsonl`（5%）。
   - 7410/7887 个会话 ID 来自 agent-* 文件，KPI 约虚高 16 倍（全时段上限，时间窗内比例未测）。
   - 修法：以记录内的 `sessionId` + `isSidechain` 判定归属，显式排除 journal.jsonl。不能照搬 cc 的 `is_subagent_path`，它只看直接父目录名。
2. **大文件和长行**：
   - 设计方实测（原始输出见 A.6）：Claude 最大 97.9MB、单行最大 1.14MB；Codex 最大 213MB、单行 1.93MB。其中两个最大文件体积已经审查复核，单行数字仍是估算。
   - `context.json` 最大 33.2MB（S4）；单条 tool_result 最大 2.1MB（设计方抽样，估算）。
   - 对策：按字节游标分页，单页 ≤512KB–1MB，超过 8MB 的行显示占位，前端滑窗挂载，页内容不缓存。
3. **facts-only**：
   - artifact/search 读不到正文；`GetUsageSession` 的 events 没有 LIMIT（query_evidence.go:66-73）。
   - 正文只能现读源文件；任何内容缓存或索引都不得持久化，内存 LRU 必须在设置页可见、可清空。
4. **Cursor history 的读法**：
   - 禁止调用 `LoadConversation`、`GetConversationSummary`、`SyncAllCursorTranscriptsBestEffort`：它们会 MkdirAll，加 O_EXCL 锁且最长等 30s，还会占用 256MB 共享 LRU，可能重演 BidiAppend 502。
   - 自建只读 reader：跳过 `.blobs`，以 `state.json` 存在为准，容忍 state 与 context 两次 rename 造成的版本错位。
   - Windows 读句柄要带 FILE_SHARE_DELETE（推断）。
5. **源文件生命周期与多副本**：
   - `collector_cursors` 从不修剪，而 Claude `cleanupPeriodDays` 默认 30 天（本机 365），Codex 归档会移动文件。
   - stem 冲突时只保留最大的一份：本机有 2 个 UUID 同时出现在主项目和 worktree 目录，其中一对大小不同。
   - 没有 checkpoint 的文件拿不到路径。
   - 对策：打开前先 stat，用状态枚举表达，并显示实际路径。

**以后处理**
1. Claude `UserMessageCount` 把 tool_result 也算作用户消息：抽样一个会话，type=user 共 316 行，真实提问只有 24 条。
2. Claude `PrimaryModel` 取的是最后见到的模型，按模型筛选会漏掉多模型会话。下钻应改用 `ListUsageRequests` 再按 SessionID 分组。
3. usage.json 只保留 500 条（usage_store.go:16）。设计方称本机只覆盖约 15 小时（估算），诊断能关联上的调用有限。
4. relay 先从 `Session-Id`、`X-Session-Id`、`Conversation-Id` 三个头取会话 ID，头为空时再回退到请求体顶层的 `session_id` / `conversation_id`（relay/usage_capture.go:43、:47-48）。Claude Code 2.1.272 发送的是 `X-Claude-Code-Session-Id`，请求体里也没有顶层 `session_id`（推断），所以「中继记录」关联可能长期为空。
5. `~/.vibeone/history` 没有保留期：1271/2391 个会话超过 30 天，共 1.5GB 完整 prompt；做成可浏览会扩大隐私面。

### 5.8 明确不做

逐项处置见 5.2，下面是归类。

**形态与能力**
1. 一级侧栏「会话」：占掉最后一个侧栏位置，产品会被推向会话管理器，与 cc-switch 同质。
2. Resume 启动终端：形成 webview → exec 链路，与中继定位无关。
3. 全文导出（MD/JSON/HTML）、改名、回收站（含默认 30 天保留期到期自动永久清空）、fork；修改或删除 `~/.claude`、`~/.codex` 下的任何文件。
4. 无索引全库全文搜索（12GB），只保留当前窗口内查找。
5. 实时 tail / fsnotify（cc 内存事故的机制之一），只做「有新内容 · 刷新」。
6. 应用内续聊与 /fork（sessions-gui-chat）：长驻 `claude --print` / `codex app-server` 等于在 VibeOne 里执行 agent，fork 和 btw 还会新建、删除 JSONL。
7. 回合状态 hooks（sessions-turn-hooks）：往各 agent 配置写 hook 并执行外部脚本，与接管快照是同一类冲突（3.5 P2）。
8. 账号 5h / 周额度徽标（sessions-usage-badges）：从钥匙串读 OAuth token、调未公开接口、每 60s 自动轮询，同时违背「无遥测、网络由用户触发」和凭据最小接触。
9. 菜单栏统计、分屏 / 标签、git worktree 管理（sessions-tray-stats、sessions-panes-tabs、sessions-worktrees）：分别是后台周期重扫、与单窗口控制台 IA 冲突、写操作且与中继无关。

**数据与实现**
1. calls.jsonl sidecar、给 `usageFileEvent` 加字段：前者给热路径加写入，后者要改上游同步文件。
2. 修 ParentID 时 bump parserVersion（已定，理由和替代的回填方式见 5.5 修正 2、5.6 期 3）。
3. 复用 `GetUsageSession`、`GetUsageArtifact`、`SearchUsage` 取正文。
4. 另建一套会话发现逻辑：Claude/Codex 统一经 `collector_cursors` 解析。
5. 移植 cc 的 v-html 渲染器、Shiki、图片磁盘缓存、统计与定价（均价兜底、作者域名价表）、启动检查更新。

---

## 6. 市场与竞品速览（2026-09-16 查询）

| 对象 | 热度 | 与本题相关的能力 | 对 VibeOne 的含义 |
|---|---|---|---|
| **cc-switch** | 133,122–133,125 star（两次查询）；MIT；v3.20.3（2026-09-11），约 1–2 周一版 | 四个面板都有：MCP（按应用开关同步）、Skills（SSOT + symlink，接 skills.sh）、Prompts（CLAUDE.md/AGENTS.md/GEMINI.md）、Sessions（6–7 个来源，搜索、resume、删除）。**不支持 Cursor**：#2242 从 2026-04-22 起 open，09-08 有社区原型，据称改库后要重启 Cursor | 做通用面板等于正面竞争；差异点只剩 Cursor、无导流（它 README 里有大量 aff 链接）、无自动更新 |
| **cc-sessions-viewer** | 373 star / 23 fork；57 个 release；v0.5.0 发布 4 天下载 202 次，v0.5.1 一天 96 次；linux.do 主帖 76 楼、3,207 浏览、185 赞，v0.5.0 公告无回复 | 工具管理需求来自 #44、#76，用户要的是「像 cc-switch 一样」的一站式切换；作者回复供应商管理先用 cc-switch | 反响平淡（窗口短，弱信号）；工具管理仍在快速迭代，不宜当稳定参照 |
| **skills.sh + npx skills** | vercel-labs/skills 31,754 star；npm `skills` 30 天下载 34,043,985 次（08-13 至 09-11）；榜首 find-skills 3.4M | 事实上的 skill 分发入口；榜单完全靠 CLI 匿名遥测（#1315） | 接入即导流 + 遥测来源；与原则冲突 |
| **原生 CLI** | claude-code 145,236 star、npm 30 天 7,353 万次；codex 124,590 star、npm 30 天 7,597 万次 | `claude mcp`、`/plugin`（官方 297 个、社区 2,282 个）、`/import`（v2.1.213+）；`codex mcp`、`$skill-installer`、`/import`（v0.145 起支持 Cursor）；Cursor Customize 统一管理 plugins/MCP/rules/skills/hooks | 单个 agent 内的增删启停已被原生覆盖；持续同步、去重、漂移检测不在任何官方 CLI 里 |
| **同类 GUI** | skills-manager 4,764 star；skillshare 2,662；HarnessKit 432（覆盖 13 个 agent，含 Cursor） | 都是免费开源的 skills 或多工具管理器 | 付费做同质功能没有溢价 |

**需求信号**
1. skills 散落和重复：cc-switch #4407、#6343；opencode #46327；anthropics/skills Discussion #166。
2. MCP 占上下文：claude-code #7336（96 赞）、#6759（50 赞）；dev.to 实测 72k token。
3. 跨 agent 同步 MCP：十余个小工具都不到百星；cc-switch #3082 显示用户对第三方改配置的信任门槛高。
4. 提示词统一：claude-code #6235（5,152 赞，已关闭，官方方案是 `@AGENTS.md`）。
5. skill 描述被静默截断：claude-code #81081，官方承认「静默」是合理抱怨，与 K 同构。

---

## 7. 已验证事实清单

### 7.1 逐条状态

| 编号 | 说法 | 状态 | 证据位置 |
|---|---|---|---|
| T1 | 自定义 ANTHROPIC_BASE_URL 时 Tool Search 默认关闭，可用 ENABLE_TOOL_SEARCH 强开 | confirmed | code.claude.com/docs/en/mcp.md；env-vars.md:141、435；Claude Code 2.1.272 二进制 `gw()`；存档 `/tmp/tmr_verify_mcp.md`、`/tmp/tmr_verify_cc_strings.txt` |
| T2 | VibeOne 接管写 ANTHROPIC_BASE_URL，没有设 ENABLE_TOOL_SEARCH | confirmed | `internal/clients/claude.go:46-56`；`liveread.go:14`；`claude_desktop_profile.go:20-28` |
| T3 | 中继路径能否透传 Tool Search 所需字段 | partially | `types_client_binding.go:43-47`；`forward.go:50-64, 87`；`relay/claude.go:47-65`；探针 `/tmp/tmr_verify_vibeone/internal/backend/relay/zz_toolsearch_probe_test.go` PASS；OmniRoute #3974、zai-org/GLM-5 #76、LiteLLM #36540 |
| T4 | 中继能实测每轮 tools 体积 | partially | `relay/claude.go:45-47`；`usage_capture.go:68-73`；`adapter.go:103`；`adapter_attributes.go:15-50` |
| T5 | 原生已有 MCP 占用可见性 | partially | commands.md（`/context`）；costs.md:60、244；2.1.272 二进制 `mcpTools` 结构 |
| S1 | 94% Claude JSONL 是子代理，会话数 KPI 被灌水 | partially | find 实测；`claude/discovery.go:60-72, 116`；`claude/facts.go:109-123`；`claude/raw.go:9-25`；`bucket_facts.go:34`；`dashboard_facts.go:179` |
| S2 | 会话 → 源路径可经 collector_cursors 得到 | confirmed（有 6 类例外） | `001_initial.sql:134-139`；`claude/planning.go:242`；`codex/roots.go:126`；`store/collector_state.go:14-31` |
| S3 | 会话接口已导出但 UI 无调用方；artifact/search 无数据 | partially | `internal/bridge/usage.go:183-215`；`usageApi.js:107-113`；`usageState.js:126-131`；`search.go:113-121` |
| S4 | history 规模；LoadConversation 有副作用；可无锁只读 | partially | `file_store.go:119-125, 372, 376, 433-458, 460-472, 898-951`；`context_cache.go:20` |
| S5 | cc 无持久索引；子代理不进列表，统计时折叠到父会话 | partially | `claude.rs:111-148, 162-199, 1095-1100, 1403-1411` |
| S6 | VibeOne 没有「看会话内容」能力，历史 UI 已删 | confirmed | `historymetrics/report.go:59-86`；提交 `fee10a7`、`c9dfb1e` |
| M1 | Cursor skills 描述符 32 个 / 16000 字符，静默丢弃 | confirmed（4 处修正） | `prompt_guard.go:32-34, 214-241, 342`；`request_context.go:33-38, 128-137, 272-283`；真机 600 个会话 |
| M2 | 「插件、Skills 与 MCP」指 Cursor 云端控制面，VibeOne 不读写本地 mcp.json/skills | confirmed | `README.md:15`；`CursorAccountCard.vue:12`；`host.go:655-676, 834-851, 1068-1081` |
| M3 | backlog 有「暂不新增第三方插件市场」「不新增通用配置编辑器」「改写客户端走接管入口」 | confirmed（约束力打折） | `docs/research/2026-09-14-functional-backlog.md:52, 139, 218`；`git status` 显示 `docs/research/` 未跟踪 |
| M4 | cc-switch 有四个面板，不支持 Cursor | confirmed | gh api；README:243-255；issue #2242 |
| M5 | Cursor 原生读 `~/.agents`、`~/.claude`、`~/.codex` skills，并有 Customize | confirmed | cursor.com/docs/skills.md、customize-cursor.md、mcp.md、hooks.md:18 |
| M6 | Claude Code 不读 `~/.agents/skills`；Codex 用户级是 `~/.agents/skills` | partially（原说法太窄） | code.claude.com/docs/en/skills.md:115-124；developers.openai.com/codex/skills.md:142；codex-rs `host_roots.rs:96-107` |
| M7 | cc 所有写操作走 dry-run→stamp→原子写→.bak；Discover 自动联网；启动查更新 | partially | `mcp_write.rs:195-203, 246, 504, 931-937`；`hooks_write.rs:261, 710-716`；`memo.rs:630-639, 673`；`skills_write.rs:305, 1039`；`ToolsDiscoverPanel.vue:101`；`App.vue:4065` |
| W1 | 接管快照首次捕获后永不刷新 | confirmed（本文核对） | `snapshot.go:73-101`；非测试代码里 `manifest.Clients` 只有读取和首次写入（:54-55, 83, 99, 191, 209） |
| W2 | 停服务、退出时整份恢复接管文件 | confirmed（本文核对） | `snapshot.go:198-243`；`client/lifecycle_stop.go:42, 116`；`client/clients.go:145-170`；`paths.go:128-141`（快照只含 Claude settings.json 和 Codex 两个文件） |
| W3 | Codex 接管整份覆盖 config.toml | confirmed（本文核对） | `clients/codex.go:37-86` |
| W4 | tools 模块 18,278 行 Rust、370 个 `#[test]` | confirmed（本文核对） | `/tmp/cc-sessions-viewer/src-tauri/src/tools` 的 `wc -l`、`grep -c` |
| W5 | index.html 无 CSP；frontend/src 无 v-html；usage.json 保留 500 条 | confirmed（评审抽查 + 本文 grep） | `frontend/index.html`；`usage_store.go:16` |
| W6 | 子代理会话同样带 32 个 skill 描述符 | confirmed（修订时实测） | 按 `context.json` mtime 取最近 600 个会话：`state.json` 的 `subagent_type_name` 为 explore 546 / generalPurpose 40 / shell 1 / 空 13；各会话 `items[turn_seq=1].payload.skillOptions.skillDescriptors` 长度全部为 32；`skillOptions` 中位数约 14KB，`context.json` 中位数 1.43MB |
| W7 | agent-* 文件首条记录即可取到 sessionId / isSidechain | confirmed（修订时实测） | `~/.claude/projects` 下 7,423 个 agent-*.jsonl（6,667 个在 workflows 下）共 2.36GB；首条记录 7,423/7,423 为 `type=user` 且含两个键；首行合计 66.8MB（p50 3.8KB、p99 106KB、最大 581KB）；只读全部首行约 1.8s |
| W8 | 用户显式选中的 skill 有 16 个 / 6000 字符上限 | confirmed（修订时核对） | `prompt_guard.go:35-36, 121, 243-262, 334-342`；`~/.agents/skills` 顶层 49 个 SKILL.md 中 31 个 >6000 字节、28 个 >6000 字符；history 中 `selectedSkills` 键和 `agent_skill.content` 截断标记均为 0/2391（可能是未落盘，不等于未发生） |
| W9 | 接管期间用户新增的 hooks / Codex MCP 会被抹掉 | confirmed（包级探针实测） | 在 `/tmp/tmr_verify_vibeone`（`internal/clients` 与主工作区无差异）新增 `TestProbeTakeoverWipesUserEdits`，用 `setTempHome` 隔离。Claude：Apply → 在 live 中新增 `PreToolUse` hook → Restore，结果 `USER_ADDED_HOOK survived=false`。Codex：原始 `[mcp_servers.original]` 在接管期间 `present=false`；新增 `[mcp_servers.user_added]` 在重新 Apply 后 `survived=false`，Restore 后 `survived=false`，Restore 只回到首次快照。源码与输出：`/tmp/tmr/w9-takeover-probe_test.go.txt`、`/tmp/tmr/w9-takeover-probe-output.txt`。局限：直接调用 `clients.Apply`/`Restore`，没有经过 `internal/client` 的 overlay 组合层（W2 代码核对显示该层不改变整份恢复） |

### 7.2 被推翻的具体说法（不得当事实引用）

| 被推翻的说法 | 正确说法 | 来源 |
|---|---|---|
| 「host 是 *.anthropic.com 就算第一方」（第三方文章） | 2.1.272 只认 host 精确等于 `api.anthropic.com`；`127.0.0.1:端口` 一定算非第一方 | T1 |
| 「VibeOne Claude 路径经过转换链路，需要透传 tool_reference」 | Claude Code 路径是纯 Anthropic 直通，没有协议转换 | T3 |
| 「relay 能给出 MCP 税实测值，而不是估算」（第 1 轮 market 报告） | 只能拿到字节数和工具数，token 需要估算；deferred 工具也在 tools 数组里发送 | T4 |
| 「94% 的 Claude JSONL 是 `<sessionId>/subagents/agent-*.jsonl`」 | 94% 在 subagents/ 下，其中 80% 是嵌套的 workflows 子代理，直接子代理只占 9% | S1 |
| 「~/.vibeone/history 有 2392 个会话」 | 2391 个；多出来的那个目录是 `.blobs` | S4 |
| 「history 可以无锁只读」 | 只对单个文件成立；`state.json` 与 `context.json` 是两次独立 rename，可能读到不同代 | S4 |
| 「cc 统计时把子代理折叠到父会话」 | 只对直接子代理（756 个）成立；6,656 个 workflow 子代理根本没被发现 | S5 |
| 「SearchUsage 在 facts-only 下绝对没有数据」 | rebuild_index 后 attempt 的 error 文本可以搜到；UI 不会发起 rebuild_index，实际效果仍为空 | S3 |
| 「cc 所有工具管理写操作都走 dry-run→stamp→原子写→.bak」 | 只有 MCP 做全；hooks 没有计划 stamp，指令文件和 skill 编辑没有 dry-run，skill 删除和 git 更新不留备份 | M7 |
| 「cc 只有 search 会发网络请求」（api.ts 注释） | 还有榜单抓取、预览克隆、更新检查、价格表 | M7 |
| 「cc hook 试跑用真实 payload」（site-docs:78） | 用的是固定的假模板 payload | 第 1 轮 ext-mcp-hooks（代码走读，未运行） |
| 「backlog 禁止做工具管理」 | 只写了「暂不新增第三方插件市场」，以及 F01 第一版「不新增通用配置编辑器」；整个 `docs/research/` 未提交 | M3 |
| 「Claude Code 只读 `~/.claude/skills`、项目目录和插件」 | 还读 enterprise 托管目录、嵌套目录、`--add-dir`、`~/.claude/skills/synced/` | M6 |
| 「会话页关联 usage.json 必须改 usageFileEvent」 | turn 事件 ID 已含 conversation_id，读侧 join 可能足够（推断，期 0 验证） | 评审抽查 |

---

## 8. 风险与未决问题

### 8.1 需要负责人决策

1. **会话数 KPI 的新口径**：Codex fork 和子代理是否一并排除？改口径后数字会大幅下降，需要发版说明。
2. **根配置变更**：`index.html` 加 CSP、注册新 Wails 服务、迁移 015，都需要批准。
3. **本路线与既有待办的相对顺序**：本文建议 K ∥ F01 排在最前（5.6）。它和 09-09 评审未处理项（其中只有 macOS 公证标为 P0；两套用量、CSRF、更新签名没有优先级标记），以及 backlog F03 本地中继认证（第一批）、F08 更新来源验证（第二批）怎么排，需要负责人定。

已定、不再列为待决：K 按 (name, 描述哈希) 去重（3.4）；期 3 不 bump parserVersion，改为首条记录回填（5.5 修正 2）。

### 8.2 主要风险

1. **XSS 触达 Go 绑定**：没有 CSP；`LoadUserConfig` 会返回 Provider APIKey。任何渲染第三方文本的功能都受影响（推断，未 PoC）。
2. **干扰中继热路径**：查看器一旦误用 `LoadConversation`，就会触发 30s 锁争用并挤占 256MB 共享 LRU，重演 BidiAppend 502 这类事故。
3. **facts-only 可能已有缺口（顺带发现，需确认，建议单独立项）**：relay 的 UsageObserver 把完整请求体（最大 64MB）放进 capture envelope，同步写入 WAL 并 fsync（`usage_capture.go:68-73`、`capture_spool.go:58-75, 129-135`），facts-only 在后面的 adapter 阶段才丢弃原文（推断）。若属实，同时违背 facts-only 并拖慢热路径。核实步骤见 8.3 #6。
4. **同质化且无遥测**：采用率无法量化，只能靠 issue 和工单判断。
5. **许可**：移植 MIT 代码要保留声明；VibeOne 自己的 LICENSE 在工作区已被删除，第三方声明放在哪里还没定。

### 8.3 尚未验证（以后）

1. Claude Code 写 `~/.claude.json` 的锁语义，以及写之前是否重读（推断，依据是二进制字符串）。
2. Windows 上的 FILE_SHARE_DELETE、junction、目标被占用时的 rename，都没有真机验证。
3. Cursor 发送 skills 描述符的顺序，以及是否自行按 realpath 去重（决定 K 之后要不要补 realpath）。子代理是否带 skill 清单已实测：带（W6）。
4. relay 会话 ID（三个头 + 请求体 `session_id`/`conversation_id` 回退）与 Claude Code 实际发送的 `X-Claude-Code-Session-Id` 不一致，导致关联为空（推断）。
5. 真机触发率：
   - `guardCursorRules`（40 条 / 24000 字符）：history 中 121/2391 个会话出现过 `request_context.rules.content` 截断标记（单条 6000 字符和剩余总预算两种触发没有区分，prompt_guard.go:199）；超过 40 条或总预算耗尽后被整条丢弃的 rule 不留标记，未统计；
   - `guardAgentSkills`：用户显式选中的 skill 正文被截断（>6000 字符）或超 16 个被丢弃的比例。history 里没有 `selectedSkills` 记录（W8），需要 env-gated 日志计数或抓包确认；
   - MCP 描述符没有任何上限。
6. **relay 请求体落 WAL 的核实**（对应 8.2 #3，建议单独立项）：
   - 查 `internal/usage/realtime/capture_spool.go:106-111` 的 `Ack` / `AckEnvelope` 调用方，以及 WAL 的 compaction 周期，确认原文在盘上最长留多久；
   - 查 `internal/app/usage_desktop.go:89-92` 的装配条件，确认生产桌面版默认是否挂上 relay UsageObserver；
   - 写 env-gated 探针发一个 1MB 请求体，只看 spool 目录文件大小变化（不开任何库）。

---

## 附录 A：证据索引

### A.1 第 1 轮研究（临时文件，`/tmp` 可能被清理）

| 主题 | 报告 | 结构化数据 |
|---|---|---|
| 外部 Skills + Discover（27 项） | `/tmp/tmr/ext-skills.report.md` | `/tmp/tmr/ext-skills.json` |
| 外部 MCP + Hooks（20 项） | `/tmp/tmr/ext-mcp-hooks.report.md` | `/tmp/tmr/ext-mcp-hooks.json` |
| 外部指令文件、配置集、共享写入（21 项） | `/tmp/tmr/ext-memo-bundle-infra.report.md` | `/tmp/tmr/ext-memo-bundle-infra.json` |
| 外部会话查看核心（22 项） | `/tmp/tmr/ext-sessions.report.md` | `/tmp/tmr/ext-sessions.json` |
| VibeOne 接管与 overlay 写入层 | `/tmp/tmr/vibe-clients.report.md` | `/tmp/tmr/vibe-clients.json` |
| VibeOne 会话数据与下钻点 | `/tmp/tmr/vibe-usage-sessions.report.md` | `/tmp/tmr/vibe-usage-sessions.json` |
| VibeOne 定位、IA、backlog、原则、设计系统 | `/tmp/tmr/vibe-product.report.md` | `/tmp/tmr/vibe-product.json` |
| 竞品与生态 | `/tmp/tmr/market.report.md` | `/tmp/tmr/market.json` |

### A.2 第 2 轮验证存档（临时文件）

- 探针副本：`/tmp/tmr_verify_vibeone/internal/backend/relay/zz_toolsearch_probe_test.go`
- 官方文档存档：`/tmp/tmr_verify_mcp.md`、`/tmp/tmr_verify_env-vars.md`、`/tmp/tmr_verify_toolsearch.md`、`/tmp/tmr_verify_skills.md`、`/tmp/tmr_verify_llm-gateway-protocol.md`
- 其他存档：`/tmp/tmr_verify_commands.md`、`/tmp/tmr_verify_costs.md`、`/tmp/tmr_verify_settings-reference.md`、`/tmp/tmr_verify_context-window.md`
- Claude Code 2.1.272 二进制字符串：`/tmp/tmr_verify_cc_strings.txt`

### A.3 VibeOne 关键代码位置

| 主题 | 位置 |
|---|---|
| 接管快照与恢复 | `internal/clients/snapshot.go:73-101, 198-243`；`internal/clients/paths.go:128-141`；`internal/client/clients.go:145-170`；`internal/client/lifecycle_stop.go:42, 116` |
| Codex 整份覆盖 | `internal/clients/codex.go:37-86` |
| Claude 接管 env | `internal/clients/claude.go:46-56`；`internal/clients/liveread.go:14`；`internal/clients/claude_ext.go:26-95` |
| overlay 统一写入 | `internal/usage/overlay/manager.go:105-148`；`overlay/external.go:16-126`；`overlay/tomlvalid.go`、`codexapply.go` |
| skills 上限 | `internal/backend/forwarder/prompt_guard.go:30-34, 214-241`；`request_context.go:128-137, 272-283, 285` |
| relay 请求路径 | `internal/backend/relay/claude.go:45-65`；`internal/backend/relay/forward.go:14, 50-64, 87`；`internal/backend/server/config/types_client_binding.go:43-47`；`internal/usage/realtime/capture_spool.go:58-75` |
| 会话事实与映射 | `internal/usage/facts.go:36-55`；`internal/usage/store/collector_state.go:14-31`；`internal/usage/store/query_evidence.go:66-73`；`internal/usage/collector/claude/discovery.go:60-72, 134-159`；`internal/usage/collector/claude/raw.go:9-25`；`internal/usage/collector/codex/replay.go:16-62` |
| Cursor history | `internal/backend/forwarder/file_store.go:119-125, 337-365, 367-472, 898-951`；`types.go:18-96, 359-431`；`token_usage.go:331-372, 452-459` |
| 用量 UI 下钻点 | `frontend/src/components/usage/local/RecordsTable.vue:84-100`；`frontend/src/views/CursorClient.vue:18-21`；`frontend/src/components/ui/Drawer.vue:10` |
| backlog 约束 | `docs/research/2026-09-14-functional-backlog.md:52, 139, 218`（未提交） |

### A.4 cc-sessions-viewer 关键位置（`/tmp/cc-sessions-viewer`，HEAD 91337d1）

| 主题 | 位置 |
|---|---|
| Skills 读/写/链接 | `src-tauri/src/tools/skills.rs`、`skills_write.rs:843-1091`、`link.rs:154-252, 414-434, 771-908` |
| 风险规则 | `src-tauri/src/tools/risk.rs:10-16, 126-229, 375-408` |
| Discover | `src-tauri/src/tools/registry.rs`、`registry_git.rs`；`src/views/ToolsDiscoverPanel.vue:101` |
| MCP 写入引擎 | `src-tauri/src/tools/mcp_write.rs:149-203, 395-447, 490-536, 757-861` |
| Hooks 试跑 | `src-tauri/src/tools/hooks_write.rs:580-703` |
| 原子写与备份 | `src-tauri/src/util.rs:869-1076` |
| 会话解析 | `src-tauri/src/agents/claude.rs`、`agents/codex.rs`、`agents/mod.rs:318-700` |
| 联网行为 | `src/App.vue:4065`；`src/updateCheck.ts:1-3`；`src-tauri/src/stats/pricing.rs:1-6, 340` |

### A.5 外部来源（均为 2026-09-16 访问）

- Claude Code 文档：https://code.claude.com/docs/en/mcp 、https://code.claude.com/docs/en/skills 、https://code.claude.com/docs/en/memory
- Codex 文档：https://developers.openai.com/codex/skills 、https://learn.chatgpt.com/docs/extend/mcp
- Cursor 文档：https://cursor.com/docs/skills.md 、https://cursor.com/docs/customize-cursor.md 、https://cursor.com/docs/mcp.md
- 竞品仓库：https://github.com/farion1231/cc-switch 、https://github.com/jerrywu001/cc-sessions-viewer 、https://github.com/vercel-labs/skills
- Anthropic 工程博客（Tool Search）：https://www.anthropic.com/engineering/advanced-tool-use

### A.6 第 2、3 轮评估、设计与评审（临时存档）

撰写和修订报告的子代理当时拿不到这些原始输出。报告完成后，已从 workflow journal 补存到 `/tmp/tmr/round2-journal.json`（临时文件，`/tmp` 可能被清理），按 agent 标签分键：verify-session-data、verify-tool-search、verify-misc、eval-pm、eval-tech、design-mvp、design-cursor-diff、design-workbench、judge-sessions、write-report、critic、fix-report。`/tmp/tmr/round2.json` 是 workflow 的汇总返回值。

| 产出 | 本文引用处 | journal 键 |
|---|---|---|
| 第 2 轮验证结论（T1–T5、S1–S6、M1–M7，含 extraFindings） | 4.1、4.2、5.3、第 7 章 | verify-tool-search、verify-session-data、verify-misc |
| PM 逐簇评估 | 3.2–3.4、3.6 的 PM 人日与结论 | eval-pm |
| 技术逐簇评估（含 F01 本体 8–12） | 3.2–3.4、3.6 的技术人日与结论 | eval-tech |
| 三份会话查看设计 | 5.4、5.6，「设计方实测」数字 | design-mvp、design-cursor-diff、design-workbench |
| 评审打分与抽查 | 5.5（34.5 / 29 / 21.5 分及修正 1–5）、3.5 P6、7.1 W5 | judge-sessions |
| 接管抹掉配置的实证（原计划的 worktree 验证者因工作目录不是 git 仓库而没有运行，改为报告完成后补测） | 3.5 P2/P3、7.1 W9 | 无；见 `/tmp/tmr/w9-takeover-probe-output.txt` |

---

**下一步（2 分钟内）**：打开 `~/codes/vibeone/internal/backend/forwarder/prompt_guard.go:32-34`，决定 K 是否进入下一迭代。
