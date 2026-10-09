# 用量价格目录发布

精选价格目录只随**已有 VibeOne 应用 release** 手动发布。应用启动与后台 agent 不检查精选目录的更新；用户只有点击“检查价格表更新”时才访问固定的 `jiji262/vibeone` latest-release API；装上新目录后，后台按新目录重算被修正的历史费用；计价纯函数不联网。LiteLLM 社区价格表是另一条通道，后台每天最多拉取一次、失败后每小时最多重试一次（设置 › 用量可关闭），见文末「LiteLLM 社区价格表」。

## 发布步骤

1. 先创建并确认应用 release；本 workflow 不创建 tag 或 release。
2. 为 `usage-price-catalog-signing` environment 启用 required reviewers。把 PKCS#8 PEM 编码为 base64 后仅存入 `VIBEONE_USAGE_PRICE_SIGNING_KEY_PEM_BASE64`；key ID 存入 `VIBEONE_USAGE_PRICE_SIGNING_KEY_ID`。私钥只提供给 workflow 内置 `openssl` 签名步骤，不传给仓库 Go 或脚本代码。
3. **核对 key ID 字面量**：`VIBEONE_USAGE_PRICE_SIGNING_KEY_ID` 的值只能是下面两个字符串之一，逐字符相同，不含空白：
   - `vibeone-pricing-2026-current`
   - `vibeone-pricing-2026-next`

   workflow 的 `case` 分支只认这两个，其余一律 `untrusted price catalog signing key ID` 硬失败（`.github/workflows/release-usage-catalog.yml`）；客户端 `embeddedSigningKeys` 也只内嵌这两个 ID 对应的公钥（`internal/usage/pricing/trust.go`）。写错大小写、加了前后空格、或用了轮换以外的名字，都会在签名步骤直接中断，且失败信息不会告诉你正确值。轮换密钥时先改这三处（workflow 的 case、`trust.go` 的常量与公钥表、本清单），再改 secret。
4. 在 GitHub Actions 手动运行 `Release usage price catalog`，只能从 `jiji262/vibeone` 的受保护 `main` ref 发起，输入当前 latest release 的严格 `vX.Y.Z` tag，并通过 environment 审批。
5. workflow 先验证 tag 是 `main` 历史中的已有 latest application release，然后 checkout 该 tag，并使用 environment secrets 生成一个原子 generation：
   - `vibeone-usage-price-catalog.json`
   - `vibeone-usage-price-catalog.json.sig`
6. tag 不存在、不符合 `vX.Y.Z`、不在 `main` 历史中或不等于 `/releases/latest` 都 hard-fail；审批后把两个 asset 上传到同一 release。

## 发布后核验

```bash
TAG=vX.Y.Z
gh api "repos/jiji262/vibeone/releases/tags/$TAG" \
  --jq '.assets[] | select(.name | startswith("vibeone-usage-price-catalog.json")) | [.name, .digest] | @tsv'
```

两个 asset 都必须存在，GitHub API 的 digest 都必须是 `sha256:<64 lowercase hex>`。下载后再次计算 SHA-256，并用内嵌 current/next Ed25519 public key 验证 `.sig` envelope；key ID 只能是受信任轮换表中的值。

目录更新失败、签名不匹配、digest 不匹配、schema/有效期/alias 不兼容或版本回退时，保留本地旧目录。不要把该 workflow 改成定时任务，也不要在应用启动时调用精选目录的更新检查（社区价格表的每日拉取不经过这条签名通道）。

## LiteLLM 社区价格表

- 地址写死为 `https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json`；重定向只允许 https 的 githubusercontent 域；走应用内出站代理；请求只带通用 User-Agent 与 If-None-Match，超时 30 秒，响应上限 16 MiB。
- 自动拉取每天最多一次，失败后至少隔一小时再试；设置 › 用量的「自动更新社区价格」可关闭，「立即更新」随时手动拉取。两者经定价维护 hook 串行执行，不与补价并发；后台工作正在跑时「立即更新」直接提示「社区价格表正在更新」，不排队。
- 「立即更新」失败时界面只显示三句之一：「无法连接社区价格表」（网络或 HTTP 失败）、「社区价格表未通过校验，已保留上次的副本」、「社区价格表正在更新」；真实原因写进 app.log。
- 副本存放在 `~/.vibeone/data/usage/community-prices.json`，元数据 `community-prices.meta.json`，锁 `community-prices.lock`。可用条目少于 50 条，或少于上次好副本（没有时用内置副本）的一半，就不替换，只记 app.log。
- 内置副本 `internal/usage/pricing/community/litellm-subset.json` 随二进制发布，附 BerriAI 的 MIT 声明 `internal/usage/pricing/community/NOTICE`（上游 `enterprise/` 目录另行授权，原表不在其中）。NOTICE 同样嵌进二进制，显示在「设置 › 用量」价格部分底部的「查看许可声明」里；改 NOTICE 不用另做同步，`TestBundledCommunityNoticeIsEmbeddedVerbatim` 钉住嵌入内容与文件逐字节一致。下载的好副本优先于内置副本，内置副本永远不会写回磁盘。发版前刷新：

```bash
SUBSET_DIR=$(mktemp -d)
curl -fsSL https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json -o "$SUBSET_DIR/full.json"
go run ./scripts/litellm-subset -in "$SUBSET_DIR/full.json" -out internal/usage/pricing/community/litellm-subset.json
go test ./internal/usage/pricing -run 'TestBundledCommunity' -count=1
rm -r "$SUBSET_DIR"
```
