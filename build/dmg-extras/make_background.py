#!/usr/bin/env python3
"""生成 DMG 安装窗口背景图（纸墨工程图纸风，与应用界面同一套 token）。

产出 background.png(1x) + background@2x.png，再由 tiffutil 合成 background.tiff
供 create-dmg 使用（Retina 下不糊）。

⚠️ 这里的 WIN_W/WIN_H 与 ICON_* 坐标必须与 build/darwin/Taskfile.yml 里
   create-dmg 的 --window-size / --icon / --app-drop-link 参数保持一致。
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

PAPER = (245, 242, 235)
INK = (26, 25, 19)
ORANGE = (240, 74, 0)

GRID = 20                        # 图纸网格
DIVIDER_Y = 300


def ink(alpha):
    return INK + (int(255 * alpha),)


def font(kind, size, s):
    """kind: mono / mono-bold / cjk / cjk-medium。s 为缩放倍数。"""
    px = round(size * s)
    if kind.startswith("mono"):
        return ImageFont.truetype("/System/Library/Fonts/Menlo.ttc", px,
                                  index=1 if kind == "mono-bold" else 0)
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
    """逐字加字距，等宽字做标题时更像印刷排版。"""
    x, y = xy
    for ch in text:
        d.text((x, y), ch, font=f, fill=fill)
        x += d.textlength(ch, font=f) + track


def node_mark(d, cx, cy, s):
    """页眉小标：logo 的枢纽节点 + 橙色出口，简化版。"""
    r, w = 9 * s, 3 * s
    d.rectangle([cx - r, cy - r, cx + r, cy - r + w], fill=ink(0.85))
    d.rectangle([cx - r, cy + r - w, cx + r, cy + r], fill=ink(0.85))
    d.rectangle([cx - r, cy - r, cx - r + w, cy + r], fill=ink(0.85))
    d.rectangle([cx + r - w, cy - r, cx + r, cy + r], fill=ink(0.85))
    d.rectangle([cx - r - 7 * s, cy - w / 2, cx - r, cy + w / 2], fill=ink(0.85))
    d.rectangle([cx + r, cy - w / 2, cx + r + 10 * s, cy + w / 2], fill=ORANGE)


def route(d, x0, x1, y, s):
    """两个图标之间的「拖拽 = 接入」路由线：墨线 + 橙色箭头。"""
    t = max(1, round(2 * s))
    pad = 5 * s
    d.rectangle([x0, y - pad, x0 + 2 * pad, y + pad], fill=ink(0.34))   # 起点焊盘，呼应 logo
    d.rectangle([x0 + 2 * pad, y - t / 2, x1 - 22 * s, y + t / 2], fill=ink(0.34))
    d.polygon([(x1 - 26 * s, y - 8 * s), (x1, y), (x1 - 26 * s, y + 8 * s)], fill=ORANGE)


def corner_marks(d, s):
    """四角定位十字，工程图纸味。"""
    m, ln = 26 * s, 9 * s
    for cx in (m, WIN_W * s - m):
        for cy in (m, WIN_H * s - m):
            d.line([cx - ln, cy, cx + ln, cy], fill=ink(0.20), width=max(1, round(s)))
            d.line([cx, cy - ln, cx, cy + ln], fill=ink(0.20), width=max(1, round(s)))


def render(s):
    """s=1 出 1x，s=2 出 @2x。全部尺寸乘 s，保证两版严格同构。"""
    im = Image.new("RGB", (round(WIN_W * s), round(WIN_H * s)), PAPER)
    d = ImageDraw.Draw(im, "RGBA")

    for x in range(0, WIN_W, GRID):
        heavy = x % (GRID * 5) == 0
        d.line([x * s, 0, x * s, WIN_H * s], fill=ink(0.075 if heavy else 0.04), width=1)
    for y in range(0, WIN_H, GRID):
        heavy = y % (GRID * 5) == 0
        d.line([0, y * s, WIN_W * s, y * s], fill=ink(0.075 if heavy else 0.04), width=1)

    d.rectangle([14 * s, 14 * s, (WIN_W - 14) * s - 1, (WIN_H - 14) * s - 1],
                outline=ink(0.22), width=max(1, round(s)))
    corner_marks(d, s)

    node_mark(d, 54 * s, 56 * s, s)
    tracked(d, (78 * s, 46 * s), "CURSORHUB", font("mono-bold", 15, s), ink(0.92), 1.6 * s)
    tracked(d, (79 * s, 66 * s), "LOCAL RELAY", font("mono", 8.5, s), ink(0.45), 2.2 * s)
    tracked(d, ((WIN_W - 108) * s, 52 * s), "INSTALL", font("mono", 9, s),
            ink(0.34), 2.4 * s)

    route(d, (APP_XY[0] + ICON / 2 + 16) * s, (DROP_XY[0] - ICON / 2 - 16) * s,
          APP_XY[1] * s, s)
    d.text((((APP_XY[0] + DROP_XY[0]) / 2) * s, (APP_XY[1] - 26) * s), "拖到这里",
           font=font("cjk", 11, s), fill=ink(0.5), anchor="ms")

    d.line([40 * s, DIVIDER_Y * s, (WIN_W - 40) * s, DIVIDER_Y * s],
           fill=ink(0.16), width=max(1, round(s)))

    tx = 236 * s
    d.text((tx, (FIX_XY[1] - 26) * s), "打开时提示「已损坏」？",
           font=font("cjk-medium", 12, s), fill=ink(0.85))
    d.text((tx, (FIX_XY[1] - 2) * s), "先把 CursorHub 拖进「应用程序」，",
           font=font("cjk", 11, s), fill=ink(0.55))
    d.text((tx, (FIX_XY[1] + 20) * s), "再双击左边的脚本移除隔离属性。",
           font=font("cjk", 11, s), fill=ink(0.55))
    return im


if __name__ == "__main__":
    out = pathlib.Path(__file__).resolve().parent
    render(1).save(out / "background.png")
    render(2).save(out / "background@2x.png")
    print(f"wrote {out}/background.png, {out}/background@2x.png")
