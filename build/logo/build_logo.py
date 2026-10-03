#!/usr/bin/env python3
"""VibeOne 品牌标记的唯一几何真源：「一道脉冲」。

图形语义：一条信号线（本机中继链路）上只有一个方波脉冲。
  · Vibe —— 脉冲本身；
  · One  —— 只有一个脉冲、一条链路、一台中继。
全部由轴对齐矩形拼成：零圆角、零渐变、零描边，与「晨光 Daybreak · 控制台」的
方角发丝线语言同源。底板用 Apple 图标网格（824/1024）的超椭圆。

三处消费方共用这里的数字，改几何只改本文件：
  · vibeone-icon.svg → rsvg-convert → build/appicon.png → wails3 generate icons
  · vibeone-tray.svg → rsvg-convert → build/tray.png（菜单栏模板图，只取 alpha）
  · frontend/src/components/BrandMark.vue（按 MARK 段落里的坐标手抄，viewBox 1024）
  · build/dmg-extras/make_background.py 直接贴 appicon.png，不另画
"""
import math

C = 1024                  # 画布
PLATE = 824               # macOS 图标网格：824/1024
CX = C / 2

# 颜色取 frontend/src/style/global.css 的日光 token
INK = "#1D211C"           # --atr-ink      底板
PAPER = "#F7F7F3"         # --atr-canvas   信号线
ACCENT = "#4CB177"        # --atr-accent   脉冲（relay 绿 = 界面里「中继」的语义色）
TRAY_INK = "#555555"      # 菜单栏：macOS 只取 alpha；Linux 走 SetIcon 用中灰

# ── 脉冲几何（应用图标）──
T = 56                    # 线宽
BASE_Y = 592              # 基线中心 y（略低于几何中心，让脉冲的视觉重心居中）
X0, X1 = 168, 856         # 基线左右端
RISE_X, FALL_X = 396, 628 # 脉冲上升沿 / 下降沿的中心 x
TOP_Y = 392               # 脉冲顶边中心 y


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
    return (f'<rect x="{x0:g}" y="{y0:g}" width="{x1 - x0:g}" height="{y1 - y0:g}" '
            f'fill="{fill}"/>')


def hbar(x0, x1, yc, thick, fill):
    return rect(x0, yc - thick / 2, x1, yc + thick / 2, fill)


def vbar(y0, y1, xc, thick, fill):
    return rect(xc - thick / 2, y0, xc + thick / 2, y1, fill)


def pulse(base_color, pulse_color, t=T, base_y=BASE_Y, x0=X0, x1=X1,
          rise_x=RISE_X, fall_x=FALL_X, top_y=TOP_Y):
    """一条基线 + 一个方波脉冲。基线在脉冲处断开，脉冲的两条竖边与基线端头对齐成直角。"""
    h = t / 2
    return "".join([
        hbar(x0, rise_x - h, base_y, t, base_color),        # 基线 · 左段
        hbar(fall_x + h, x1, base_y, t, base_color),        # 基线 · 右段
        vbar(top_y - h, base_y + h, rise_x, t, pulse_color),  # 上升沿
        hbar(rise_x - h, fall_x + h, top_y, t, pulse_color),  # 顶边
        vbar(top_y - h, base_y + h, fall_x, t, pulse_color),  # 下降沿
    ])


def icon_svg():
    return f'''<svg xmlns="http://www.w3.org/2000/svg" width="{C}" height="{C}" viewBox="0 0 {C} {C}">
  <path d="{superellipse(PLATE)}" fill="{INK}"/>
  {pulse(PAPER, ACCENT)}
</svg>
'''


# ── 菜单栏模板图 ──
# 22pt 里只放脉冲本体：基线缩短、线更粗，保证 1x 下三段都还是实心像素。
TT = 132
T_BASE_Y = 640
T_X0, T_X1 = 96, 928
T_RISE, T_FALL = 356, 668
T_TOP = 316


def tray_svg():
    return f'''<svg xmlns="http://www.w3.org/2000/svg" width="{C}" height="{C}" viewBox="0 0 {C} {C}">
  {pulse(TRAY_INK, TRAY_INK, t=TT, base_y=T_BASE_Y, x0=T_X0, x1=T_X1,
         rise_x=T_RISE, fall_x=T_FALL, top_y=T_TOP)}
</svg>
'''


if __name__ == "__main__":
    import pathlib
    out = pathlib.Path(__file__).resolve().parent
    (out / "vibeone-icon.svg").write_text(icon_svg())
    (out / "vibeone-tray.svg").write_text(tray_svg())
    print(f"wrote {out}/vibeone-icon.svg, {out}/vibeone-tray.svg")
