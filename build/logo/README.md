# Logo 矢量源

几何和配色的真源只有一处：`build_logo.py`。`build/appicon.png`、`build/tray.png`、`build/darwin/icons.icns`、
`build/windows/icon.ico`、`build/dmg-extras/background*.png` 以及下面列出的文件全部是**生成物**，不要手改。

品牌标记叫「一呼百应」：一个 1，向外荡开两道波。One = 那个 1，本机唯一的入口；Vibe = 从它身上荡开的波，
一处发声、各家模型应答。1 和弧都是等宽圆头笔画，底板是 Apple 图标网格（824/1024）加系统同款的连续圆角。
颜色与界面夜幕主题同一族：底板 `#1B2740 → #0B101B`、1 纯白、内弧 `#34D399`（夜幕 accent）、外弧 `#17A06D`。

- `vibeone-icon.svg` — 应用图标（1024 画布，含底板）
- `vibeone-tray.svg` — 菜单栏模板图：放大加粗、只留一道弧，避免在 22pt 下糊掉，也避免被看成音量图标。
  无底板；macOS 走 `SetTemplateIcon` 只取 alpha，Linux 走 `SetIcon` 用中灰 `#555555`
- `frontend/src/assets/brand/vibeone-icon.svg` — 裁到底板的应用图标，`BrandMark.vue`（侧栏）直接引用
- `frontend/src/utils/brandMark.js` — 无底板的填充路径，年度分享图和年度报告落款用

## 改动后重新出图

```bash
python3 build/logo/build_logo.py       # 两个 SVG + 前端的图标与路径
rsvg-convert -w 1024 -h 1024 build/logo/vibeone-icon.svg -o build/appicon.png
rsvg-convert -w 512  -h 512  build/logo/vibeone-tray.svg -o build/tray.png
cd build && task generate:icons        # → darwin/icons.icns + windows/icon.ico
cd .. && python3 build/dmg-extras/make_background.py   # DMG 背景直接贴 appicon.png
```

另有两处是画进图片里的，换图形时要单独处理：指南插画 `frontend/src/assets/illustrations/relay-tools.png`
（中继盒子的正面印着标记）和 `docs/screenshots/` 的界面截图（侧栏左上角）。
