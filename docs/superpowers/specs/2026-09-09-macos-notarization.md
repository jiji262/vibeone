# macOS 公证（notarization）落地方案

**状态**：未开始，阻塞在「还没有 Developer ID Application 证书」。
**优先级**：P0 —— 这是新用户装完打不开的唯一原因。

## 问题

`build/darwin/Taskfile.yml` 的 `package` 只做 ad-hoc 签名：

```yaml
codesign:adhoc:
  cmds:
    - codesign --force --deep --sign - "{{.BIN_DIR}}/{{.APP_BUNDLE}}"
```

全仓没有 `notarytool`、`stapler`、`Developer ID` 的任何调用（`grep -rn "notarytool\|stapler" .` 为空）。
ad-hoc 签名 + 下载带上的 `com.apple.quarantine` 属性 → Gatekeeper 判定为
「VibeOne 已损坏，无法打开」，弹窗上只有「移到废纸篓」一个按钮。

DMG 里附带的 `build/dmg-extras/提示损坏？点我.command` 是当前的绕过手段，但它自己也在隔离区里，
双击同样被拦；macOS 15 起右键「打开」也不再提供绕过入口。所以现状是：
**下载的用户默认打不开，必须先懂得去终端敲 `xattr -cr`。**

## 前置：证书

1. Apple Developer Program 会员（个人 99 USD/年）。
2. 在 developer.apple.com 创建 **Developer ID Application** 证书（不是 Apple Distribution，
   那是 App Store 用的；也不是 Developer ID Installer，那是 .pkg 用的）。
3. 导出为 `.p12`（带密码），本地导入登录钥匙串；CI 用 base64 后存 secret。
4. 记下 Team ID（10 位）与证书 Common Name，形如
   `Developer ID Application: <Name> (TEAMID)` —— 这个字符串就是 `codesign --sign` 的参数。

## 签名（替换 codesign:adhoc）

Wails/Go 产物是 CGO 二进制，必须开 hardened runtime 才能过公证：

```bash
codesign --force --deep \
  --sign "Developer ID Application: <Name> (TEAMID)" \
  --options runtime \
  --timestamp \
  "bin/VibeOne.app"
codesign --verify --deep --strict --verbose=2 "bin/VibeOne.app"
```

注意事项：

- `--options runtime`（hardened runtime）与 `--timestamp`（可信时间戳）缺一不可，公证会直接拒。
- `--deep` 对嵌套内容不可靠。本 app bundle 目前只有一个可执行文件
  （`Contents/MacOS/VibeOne`，见 `build/darwin/Taskfile.yml` 的 `package`），暂时够用；
  日后若塞进 helper / framework，改成从内向外逐个签。
- entitlements：当前不需要额外 entitlements 文件。若将来 hardened runtime 拦住某项能力
  （如加载未签名动态库），再加 `--entitlements build/darwin/entitlements.plist` 并在此记录原因。
- `build:universal` 用 `lipo` 合并 amd64/arm64，签名必须在 lipo **之后**、打 DMG 之前。

## 公证与装订

```bash
# 1) 打成可提交的容器：zip（notarytool 接受 .zip / .dmg / .pkg）
ditto -c -k --keepParent "bin/VibeOne.app" "bin/VibeOne.zip"

# 2) 提交并等待结果（几分钟）
xcrun notarytool submit "bin/VibeOne.zip" \
  --apple-id "$APPLE_ID" \
  --team-id "$APPLE_TEAM_ID" \
  --password "$APPLE_APP_SPECIFIC_PASSWORD" \
  --wait

# 3) 把票据装订进 .app（离线也能验证）
xcrun stapler staple "bin/VibeOne.app"
xcrun stapler validate "bin/VibeOne.app"
```

DMG 也要单独走一遍：`create:dmg` 生成后对 DMG 再 `codesign --sign` + `notarytool submit --wait`
+ `stapler staple`。**只公证 .app 不公证 DMG 的话，用户下载的仍是未公证容器。**
`--wait` 失败时用 `xcrun notarytool log <submission-id>` 看具体被拒原因，别猜。

失败时最常见的三条：没开 hardened runtime、没打时间戳、bundle 里有未签名的嵌套二进制。

## Taskfile 改动点

全部在 `build/darwin/Taskfile.yml`：

1. `codesign:adhoc` → 拆成 `codesign:adhoc`（保留给 `run` 这个开发路径）
   与 `codesign:release`（读环境变量拿证书名，未设置时 fail-fast 而不是静默降级到 ad-hoc）。
2. `package` 的 `- task: codesign:adhoc` 改为按 `RELEASE` 变量分流。
3. 新增 `notarize:app` / `notarize:dmg` 两个 internal task，`create:dmg` 之后串上。
4. `create:archive`（updater 用的 tar.gz）打包的是已装订的 .app —— 顺序必须是
   sign → notarize → staple → tar，否则自动更新装下去的还是未公证版本。

## CI secrets

若把签名搬进 GitHub Actions（参考 `.github/workflows/release-usage-catalog.yml`
用受保护 environment + required reviewers 的做法）：

| secret | 内容 |
|---|---|
| `MACOS_CERTIFICATE_P12_BASE64` | Developer ID Application 证书 `.p12` 的 base64 |
| `MACOS_CERTIFICATE_PASSWORD` | 导出 `.p12` 时设的密码 |
| `MACOS_SIGNING_IDENTITY` | `Developer ID Application: <Name> (TEAMID)` |
| `APPLE_ID` | 开发者账号邮箱 |
| `APPLE_TEAM_ID` | 10 位 Team ID |
| `APPLE_APP_SPECIFIC_PASSWORD` | appleid.apple.com 生成的 app 专用密码（不是账号密码） |

runner 上需要先 `security create-keychain` 建一个临时钥匙串导入证书，
job 结束时删掉；不要往默认登录钥匙串里装。
（另一条路是 `notarytool` 的 App Store Connect API key：`--key/--key-id/--issuer`，
三个 secret 换掉上面后三个，好处是可撤销、不绑个人 Apple ID。）

## 落地后要删的东西

1. `build/dmg-extras/提示损坏？点我.command` —— 删文件。
2. `build/darwin/Taskfile.yml` `create:dmg` 里所有 `FIX_SCRIPT` / `FIX_X` / `FIX_Y` 相关逻辑。
3. `build/dmg-extras/make_background.py` 里给该脚本留的图标位置常量，
   并重新生成 `background.png` / `background@2x.png`。
4. `README.md` 的「macOS 首次运行」整节。

## 验收

在一台没装过 VibeOne 的 Mac 上：`curl -L` 下载 release DMG → 双击挂载 → 拖进「应用程序」→ 直接双击打开，
**不出现任何 Gatekeeper 弹窗**。再补一条离线验证：断网后 `spctl -a -vvv -t install /Applications/VibeOne.app`
应输出 `accepted / source=Notarized Developer ID`。
