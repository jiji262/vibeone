# 用量价格目录发布

价格目录只随**已有 VibeOne 应用 release** 手动发布。应用启动、后台 agent 和计价纯函数均不联网；用户只有点击“检查价格表更新”时才访问固定的 `jiji262/vibeone` latest-release API。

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

目录更新失败、签名不匹配、digest 不匹配、schema/有效期/alias 不兼容或版本回退时，保留本地旧目录。不要把该 workflow 改成定时任务，也不要在应用启动时调用更新检查。
