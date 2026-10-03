# Logo 矢量源

`build/appicon.png`、`build/tray.png`、`build/darwin/icons.icns`、`build/windows/icon.ico`、
`build/dmg-extras/background*.png` 全部是**生成物**，几何真源只有一处：`build_logo.py`。

品牌标记叫「一道脉冲」：一条信号线上只有一个方波脉冲。Vibe = 脉冲，One = 唯一。
全部由轴对齐矩形拼成，零圆角、零渐变、零描边；底板是 Apple 图标网格（824/1024）的超椭圆。
颜色取界面日光 token：底板 ink `#1D211C`、信号线 canvas `#F7F7F3`、脉冲 accent `#4CB177`
（accent 在界面里就是「中继」的语义色，图标与控制台一色一义）。

- `vibeone-icon.svg` — 应用图标（1024 画布，含底板）
- `vibeone-tray.svg` — 菜单栏模板图：只有脉冲本体，线更粗、基线缩短，22pt 下三段仍是实心像素。
  无底板；macOS 走 `SetTemplateIcon` 只取 alpha，Linux 走 `SetIcon` 用中灰 `#555555`
- `frontend/src/components/BrandMark.vue` — 界面内标记，五个矩形坐标从 `vibeone-icon.svg` 原样抄入

## 改动后重新出图

```bash
python3 build/logo/build_logo.py
rsvg-convert -w 1024 -h 1024 build/logo/vibeone-icon.svg -o build/appicon.png
rsvg-convert -w 512  -h 512  build/logo/vibeone-tray.svg -o build/tray.png
cd build && task generate:icons        # → darwin/icons.icns + windows/icon.ico
cd .. && python3 build/dmg-extras/make_background.py   # DMG 背景直接贴 appicon.png
```

改完几何记得把 `vibeone-icon.svg` 里五个 `<rect>` 的坐标同步进 `BrandMark.vue`。
