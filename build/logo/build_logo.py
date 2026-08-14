#!/usr/bin/env python3
"""生成 CursorHub logo 的 SVG 矢量正稿（中继枢纽方案）。

图形语义：左侧三路渠道汇入中心枢纽节点，右侧一路橙色出口直连 Cursor。
几何全部参数化，画布 1024，底板按 macOS 图标网格 824/1024。

线宽相对概念稿整体加粗（概念稿线宽仅 8/1024，缩到 32px 会完全消失）。

输出：cursorhub-icon.svg（应用图标）/ cursorhub-tray.svg（菜单栏单色模板图）
"""
import math

C = 1024                  # 画布
PLATE = 824               # macOS 图标网格：824/1024
CX = C / 2

INK = "#171610"
PAPER = "#f0ede1"
ORANGE = "#f04a00"
# 托盘图：macOS 走 SetTemplateIcon 只取 alpha，颜色无关；Linux 走 SetIcon，
# 沿用原 tray.png 的中灰，深浅面板下都可见。
TRAY_INK = "#555555"

# ── 枢纽节点 ──
NODE = 210                # 外框边长
NODE_W = 34               # 描边
N0 = CX - NODE / 2        # 407
N1 = CX + NODE / 2        # 617

# ── 左侧三路入口 ──
LINE = 26                 # 线宽
PAD = 74                  # 方形焊盘
PAD_X = 178               # 焊盘左边缘
Y_TOP, Y_MID, Y_BOT = 336, 512, 688   # 三条线的中心 y

# ── 右侧橙色出口 ──
O_LINE = 52               # 出口线宽
O_PAD = 96                # 出口焊盘
O_PAD_X = 750             # 出口焊盘左边缘


def superellipse(size, n=5.0, steps=360):
    """Apple 风 squircle：以超椭圆 |x|^n+|y|^n=1 逼近，返回居中于画布的 path。"""
    a = size / 2
    pts = []
    for i in range(steps):
        t = 2 * math.pi * i / steps
        ct, st = math.cos(t), math.sin(t)
        x = a * math.copysign(abs(ct) ** (2 / n), ct)
        y = a * math.copysign(abs(st) ** (2 / n), st)
        pts.append((CX + x, CX + y))
    head = "M %.2f %.2f " % pts[0]
    return head + " ".join("L %.2f %.2f" % p for p in pts[1:]) + " Z"


def rect(x0, y0, x1, y1, fill):
    return (f'<rect x="{x0}" y="{y0}" width="{x1 - x0}" height="{y1 - y0}" '
            f'fill="{fill}"/>')


def hbar(x0, x1, yc, thick, fill):
    return rect(x0, yc - thick / 2, x1, yc + thick / 2, fill)


def vbar(y0, y1, xc, thick, fill):
    return rect(xc - thick / 2, y0, xc + thick / 2, y1, fill)


def pad(x0, yc, size, fill):
    return rect(x0, yc - size / 2, x0 + size, yc + size / 2, fill)


def node(color):
    """空心方节点。用四条实心边拼，避免描边在缩放时半像素发虚。"""
    return "".join([
        rect(N0, N0, N1, N0 + NODE_W, color),          # 上
        rect(N0, N1 - NODE_W, N1, N1, color),          # 下
        rect(N0, N0, N0 + NODE_W, N1, color),          # 左
        rect(N1 - NODE_W, N0, N1, N1, color),          # 右
    ])


def inlets(color):
    """左侧三路：上下两路先水平后拐直角接入节点顶/底边，中间一路直入左边。"""
    px = PAD_X + PAD                      # 焊盘右边缘
    parts = [pad(PAD_X, y, PAD, color) for y in (Y_TOP, Y_MID, Y_BOT)]
    parts += [
        hbar(px, CX + LINE / 2, Y_TOP, LINE, color),
        vbar(Y_TOP - LINE / 2, N0 + NODE_W, CX, LINE, color),
        hbar(px, N0 + NODE_W, Y_MID, LINE, color),
        hbar(px, CX + LINE / 2, Y_BOT, LINE, color),
        vbar(N1 - NODE_W, Y_BOT + LINE / 2, CX, LINE, color),
    ]
    return "".join(parts)


def outlet(color):
    """右侧单路出口（活跃通道）。"""
    return (hbar(N1 - NODE_W, O_PAD_X, Y_MID, O_LINE, color)
            + pad(O_PAD_X, Y_MID, O_PAD, color))


def icon_svg():
    return f'''<svg xmlns="http://www.w3.org/2000/svg" width="{C}" height="{C}" viewBox="0 0 {C} {C}">
  <path d="{superellipse(PLATE)}" fill="{INK}"/>
  <path d="{superellipse(PLATE - 52)}" fill="none" stroke="{PAPER}" stroke-width="4.5" opacity="0.55"/>
  {node(PAPER)}
  {inlets(PAPER)}
  {outlet(ORANGE)}
</svg>
'''


# ── 托盘图专用几何 ──
# 应用图标是横向构图，直接缩进 22pt 的方形里只剩一条细线；托盘另做近方形构图，
# 只保留「枢纽节点 + 活跃出口」两个识别要素。
T_NODE, T_NODE_W = 620, 120     # 节点外框 / 描边
T_BAR, T_PAD = 80, 120          # 出口线长 / 出口焊盘边长
T_X0 = (C - (T_NODE + T_BAR + T_PAD)) / 2   # 整体水平居中


def tray_mark(color):
    n0, n1 = T_X0, T_X0 + T_NODE
    y0, y1 = CX - T_NODE / 2, CX + T_NODE / 2
    return "".join([
        rect(n0, y0, n1, y0 + T_NODE_W, color),
        rect(n0, y1 - T_NODE_W, n1, y1, color),
        rect(n0, y0, n0 + T_NODE_W, y1, color),
        rect(n1 - T_NODE_W, y0, n1, y1, color),
        hbar(n1, n1 + T_BAR, CX, T_NODE_W, color),      # 出口线
        pad(n1 + T_BAR, CX, T_PAD, color),              # 出口焊盘
    ])


def tray_svg():
    """菜单栏模板图：单色 + 透明、无底板。"""
    return f'''<svg xmlns="http://www.w3.org/2000/svg" width="{C}" height="{C}" viewBox="0 0 {C} {C}">
  <g transform="translate({CX},{CX}) scale(1.12) translate({-CX},{-CX})">
    {tray_mark(TRAY_INK)}
  </g>
</svg>
'''


if __name__ == "__main__":
    import pathlib
    out = pathlib.Path(__file__).resolve().parent
    (out / "cursorhub-icon.svg").write_text(icon_svg())
    (out / "cursorhub-tray.svg").write_text(tray_svg())
    print(f"wrote {out}/cursorhub-icon.svg, {out}/cursorhub-tray.svg")
