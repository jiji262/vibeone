# Logo 矢量源

`build/appicon.png` 与 `build/tray.png` 是**生成物**，源头在这里。

- `cursorhub-icon.svg` — 应用图标：左侧三路渠道汇入中心枢纽节点，右侧一路橙色出口。1024 画布，底板按 macOS 图标网格 824/1024
- `cursorhub-tray.svg` — 菜单栏图标：**另一套近方形构图**（只留枢纽节点 + 出口块）。应用图标是横向构图，缩进 22pt 方形里只剩一条细线，所以不能直接复用。无底板；macOS 走 `SetTemplateIcon` 只取 alpha，Linux 走 `SetIcon` 用中灰 `#555555`
- `build_logo.py` — 两份 SVG 的参数化生成脚本，几何改这里

配色沿用界面 token：墨黑 `#171610`、纸白 `#f0ede1`、信号橙 `#f04a00`。

## 改动后重新出图

```bash
python3 build/logo/build_logo.py
rsvg-convert -w 1024 -h 1024 build/logo/cursorhub-icon.svg -o build/appicon.png
rsvg-convert -w 512  -h 512  build/logo/cursorhub-tray.svg -o build/tray.png
cd build && wails3 generate icons -input appicon.png -macfilename darwin/icons.icns -windowsfilename windows/icon.ico
```

`appicon.png` 必须是 1024，否则 `icons.icns` 缺 `512x512@2x`，Retina Dock 下会糊。
