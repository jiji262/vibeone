# Silk 可复制功能落地：设计与执行约定

日期：2026-10-07。状态：用户已批准执行。

- 功能级设计：`docs/research/2026-10-07-silk-copy-plan.md`（28 项，§4 第 0–5 批），本文不重复。
- 本文只记执行层面的决定。

## 范围

做报告 §4 第 0–5 批的 28 项（15 项先做、13 项其次）。暂缓的 10 项不在范围：C05、C08、C09、C13、C24、desktop-new-1、C26、C29、C21-b、models-new-1，以及 relay-new-2/C15b。

## 执行方式

1. **分支**：`feat/silk-copy`，从 main（4670350）切出。每项一个提交，提交规范：
   - 格式 `<type>(scope): 中文摘要`；
   - author 用 repo-local 的 jiji262；
   - 不加 AI 署名；
   - 不推送、不合并 main。
2. **批内并行**：同一批里改动文件不相交的项，各在独立 git worktree 实现并提交；改同一文件的项串行。主线程负责：
   - 合并；
   - 处理 locale 冲突；
   - 合并后重新生成 `frontend/src/i18n/generated/catalog.json` 与 Wails bindings。
3. **每批门禁**（全部通过才交给用户验收）：
   - TDD：先写失败测试，再实现；
   - 关键修复做变异检验：把修复改回去，新测试必须变红；
   - 跑项目验证基线：`go build ./... && go test ./...`、linux/windows 两行跨编译、`cd frontend && npm run build && npm test`、`git diff --check`；
   - 独立子代理做代码审查（superpowers:requesting-code-review），审查意见处理完再交付。
4. **基线对照**：先在 main 上跑一遍基线，记录原本就失败的项。之后只对「新增失败」负责，原有失败如实列出。

## 保守模式（需真机确认的项）

| 项 | 本次交付形态 | 何时放开 |
|---|---|---|
| C06 断流报错 | Codex 与 Claude 路径都只中断连接（`http.ErrAbortHandler`），不补错误事件；补帧代码保留但由常量关闭 | 真机确认客户端对错误事件的重试语义后 |
| C07 入口防护 | guard 默认「只记录不拦截」：每种请求头组合只记一次日志；Cookie 剥离照做；拦截由常量开关控制 | 拿到 Claude Desktop（含 Cowork）与 VSCode 扩展的真实请求头后 |
| C11 路径收口 | 只做单一判据与路径统计，不拦截 | C14 收满一个版本的路径统计后 |
| C02 Codex 合并写入 | 先在临时 `CODEX_HOME` 用本机 codex 对着假上游抓包，确认工具类型与中和清单；不碰用户真实配置与登录态 | 抓包结论写进提交说明后启用 |

## 兼容红线

- config.yaml 不新增枚举值，新字段只能可选、旧版本可忽略；
- 接管 manifest 保持 version=1，只追加可选字段；
- Provider ID、模型 ID、渠道 ID 的哈希输入不变；
- 占位 key `vibeone-relay`、别名前缀 `vibeone-` 永久兼容识别；
- usage 迁移幂等；UsageService 方法数在 Go 与前端两处同步改；
- 新增出站请求同步 `NetworkList.vue` 与 README「联网清单」；
- 新文案补 en-US/ja-JP/ru-RU，`catalog.json` 只生成不手改；
- 测试包涉及主目录时挂 `testhome.Main`，外部命令走 `runCommand`。

## 收尾

全部批次完成后，把本次新增的约定与踩坑回写 `docs/spec/`（`conventions.md` 写错误与诊断契约，`common-mistakes.md` 写两条回归的复盘）。分支由用户决定是否合并。
