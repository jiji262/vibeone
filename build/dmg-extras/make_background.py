#!/usr/bin/env python3
"""生成 DMG 安装窗口背景图（Atrium 设计语言，与应用界面同一套 token）。

产出 background.png(1x) + background@2x.png，再由 tiffutil 合成 background.tiff
供 create-dmg 使用（Retina 下不糊）。

⚠️ 这里的 WIN_W/WIN_H 与 ICON_* 坐标必须与 build/darwin/Taskfile.yml 里
   create-dmg 的 --window-size / --icon / --app-drop-link 参数保持一致。

字体用系统 PingFang / Menlo：界面里的 Public Sans 与 Roboto Mono 只 vendor 了
woff2，PIL 读不了，装机窗口用系统字重现同一种气质即可。
"""
import glob
import pathlib

from PIL import Image, ImageDraw, ImageFont

# create-dmg 的 --window-size 给的是窗口外框，Finder 标题栏占 28pt，
# 背景图必须按「内容区」尺寸出，否则图比可视区高，Finder 会出现纵向滚动。
WINDOW_H = 500                   # 对应 --window-size 的高度
TITLEBAR = 28
WIN_W, WIN_H = 640, WINDOW_H - TITLEBAR   # 背景图尺寸 = 内容区尺寸
ICON = 120                       # 图标边长，对应 --icon-size

# 图标中心坐标（逻辑点，原点为内容区左上角）
APP_XY = (170, 214)
DROP_XY = (470, 214)
FIX_XY = (150, 374)

# 与 frontend/src/style/global.css 的日光主题同值
CANVAS = (244, 248, 244)
WELL = (241, 245, 241)
INK = (29, 37, 31)
INK_2 = (92, 100, 94)
INK_3 = (136, 144, 138)
ACCENT = (78, 140, 92)

PANEL = (36, 300, 604, 464)      # 底部说明区的圆角凹陷块
DASH_STEP = 11                   # 与界面里流动虚线同一步进


def font(kind, size, s):
    """kind: mono / cjk / cjk-medium。s 为缩放倍数。"""
    px = round(size * s)
    if kind == "mono":
        return ImageFont.truetype("/System/Library/Fonts/Menlo.ttc", px, index=0)
    idx = 7 if kind == "cjk-medium" else 3
    for pat in ("/System/Library/AssetsV2/**/PingFang.ttc",
                "/System/Library/Fonts/**/PingFang.ttc"):
        hit = glob.glob(pat, recursive=True)
        if hit:
            return ImageFont.truetype(hit[0], px, index=idx)
    # 兜底：非本机构建时 PingFang 可能不在，退到系统自带黑体
    return ImageFont.truetype("/System/Library/Fonts/Hiragino Sans GB.ttc", px,
                              index=2 if kind == "cjk-medium" else 0)


def tracked(d, xy, text, f, fill, track):
    x, y = xy
    for ch in text:
        d.text((x, y), ch, font=f, fill=fill)
        x += d.textlength(ch, font=f) + track


def brand_mark(im, x, y, s):
    """页眉标记直接用应用图标缩图，保证与 Dock 里看到的是同一个形。"""
    icon_path = pathlib.Path(__file__).resolve().parents[1] / "appicon.png"
    if not icon_path.exists():
        return
    side = round(28 * s)
    icon = Image.open(icon_path).convert("RGBA").resize((side, side), Image.LANCZOS)
    im.paste(icon, (round(x), round(y)), icon)


def dashed_wire(d, x0, x1, y, s):
    """拖拽路径：与界面信号路径同一套流动虚线 + 实心箭头。"""
    thickness = max(1, round(2 * s))
    arrow = 9 * s
    x = x0
    while x < x1 - arrow - 2 * s:
        seg = min(DASH_STEP * 0.6 * s, x1 - arrow - 2 * s - x)
        d.rectangle([x, y - thickness / 2, x + seg, y + thickness / 2], fill=ACCENT)
        x += DASH_STEP * s
    d.polygon([(x1 - arrow, y - 5 * s), (x1, y), (x1 - arrow, y + 5 * s)], fill=ACCENT)


def render(s):
    """s=1 出 1x，s=2 出 @2x。全部尺寸乘 s，保证两版严格同构。"""
    im = Image.new("RGB", (round(WIN_W * s), round(WIN_H * s)), CANVAS)
    d = ImageDraw.Draw(im, "RGBA")

    brand_mark(im, 40 * s, 39 * s, s)
    d.text((78 * s, 39 * s), "CursorHub", font=font("cjk-medium", 16, s), fill=INK)
    tracked(d, (79 * s, 61 * s), "LOCAL RELAY", font("mono", 8.5, s), INK_3, 2.2 * s)
    tracked(d, ((WIN_W - 104) * s, 46 * s), "INSTALL", font("mono", 9, s), INK_3, 2.4 * s)

    dashed_wire(d, (APP_XY[0] + ICON / 2 + 18) * s, (DROP_XY[0] - ICON / 2 - 18) * s,
                APP_XY[1] * s, s)
    d.text((((APP_XY[0] + DROP_XY[0]) / 2) * s, (APP_XY[1] - 22) * s), "拖到这里",
           font=font("cjk", 11.5, s), fill=INK_2, anchor="ms")

    d.rounded_rectangle([PANEL[0] * s, PANEL[1] * s, PANEL[2] * s, PANEL[3] * s],
                        16 * s, fill=WELL)

    tx = 238 * s
    d.text((tx, (FIX_XY[1] - 30) * s), "打开时提示「已损坏」？",
           font=font("cjk-medium", 13, s), fill=INK)
    d.text((tx, (FIX_XY[1] - 4) * s), "先把 CursorHub 拖进「应用程序」，",
           font=font("cjk", 11.5, s), fill=INK_2)
    d.text((tx, (FIX_XY[1] + 20) * s), "再双击左边的脚本移除隔离属性。",
           font=font("cjk", 11.5, s), fill=INK_2)
    return im


if __name__ == "__main__":
    out = pathlib.Path(__file__).resolve().parent
    render(1).save(out / "background.png")
    render(2).save(out / "background@2x.png")
    print(f"wrote {out}/background.png, {out}/background@2x.png")
