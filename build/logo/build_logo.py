#!/usr/bin/env python3
"""VibeOne 品牌标记的唯一几何真源：「一呼百应」。

图形语义：一个 1，向外荡开两道波。
  · One  —— 那个 1，本机唯一的入口；
  · Vibe —— 从它身上荡开的波，一处发声、各家模型应答。
1 和弧都是等宽圆头笔画，底板用 Apple 图标网格（824/1024）与系统同款的连续圆角。

所有用到标记的地方都从这里生成，不手抄坐标：
  · build/logo/vibeone-icon.svg → build/appicon.png → icons.icns / icon.ico / DMG 背景
  · build/logo/vibeone-tray.svg → build/tray.png（菜单栏模板图，只取 alpha）
  · frontend/src/assets/brand/vibeone-icon.svg：裁到底板的应用图标，侧栏用
  · frontend/src/utils/brandMark.js：无底板的填充路径，年度分享图和报告落款用
"""
import math
import pathlib

C = 1024                  # 画布
PLATE = 824               # macOS 图标网格：824/1024
RADIUS = 185.4            # 底板圆角
EDGE = (C - PLATE) / 2
AXIS = C / 2              # 弧心所在的水平中线

# 颜色与 frontend/src/style/global.css 的夜幕同一族
PLATE_TOP, PLATE_BOTTOM = "#1B2740", "#0B101B"   # 底板上下渐变，下端 = 夜幕 canvas
PAPER = "#FFFFFF"                                # 1
NEAR = "#34D399"                                 # 内弧 = 夜幕 accent
FAR = "#17A06D"                                  # 外弧，同色压暗一档
RIM_OPACITY = 0.12                               # 侧栏版的细边：夜幕侧栏与底板都是深色，靠它分开
TRAY_INK = "#555555"      # 菜单栏：macOS 只取 alpha；Linux 走 SetIcon 用中灰

# 1：stem 竖笔的 x 与上下端；flag 旗角末端相对竖笔顶端的偏移；fillet 旗角与竖笔内角的圆角
# arcs：每道弧（半径，中线上下各张开的角度），圆心在竖笔上
ICON = dict(stem=402, top=330, bottom=694, width=124, flag=(-108, 80), fillet=22, arcs=((196, 40), (346, 38)), arc_width=88)
# 菜单栏只有 22pt，又挨着系统的音量图标：放大加粗，只留一道弧
TRAY = dict(stem=430, top=239, bottom=785, width=201, flag=(-174, 129), fillet=24, arcs=((354, 47),), arc_width=168)


def point(x, y):
    return f"{x:.2f} {y:.2f}"


def plate_path():
    """Apple 连续圆角：每个角三段贝塞尔，系数是系统圆角的通用近似。"""
    a, b, c, d, e, f, g = (k * RADIUS for k in (1.528665, 1.088493, 0.868407, 0.631494, 0.372824, 0.169060, 0.074911))
    corner = ((a, 0), (b, 0), (c, 0), (d, g), (e, f), (f, e), (g, d), (0, c), (0, b), (0, a))   # 距角的两个方向的距离
    low, high = EDGE, C - EDGE
    corners = (
        lambda along, inward: (high - along, low + inward),
        lambda along, inward: (high - inward, high - along),
        lambda along, inward: (low + along, high - inward),
        lambda along, inward: (low + inward, low + along),
    )
    segments = []
    for index, place in enumerate(corners):
        start, *curve = [point(*place(*offset)) for offset in corner]
        segments.append(("L" if index else "M") + start + "C" + " ".join(curve))
    return "".join(segments) + "Z"


def one_path(mark):
    """数字 1：竖笔和旗角同宽、共用顶端的圆头，旗角末端与竖笔之间倒一个内角。"""
    x, top, bottom, r, (dx, dy), fillet = mark["stem"], mark["top"], mark["bottom"], mark["width"] / 2, mark["flag"], mark["fillet"]
    length = math.hypot(dx, dy)
    nx, ny = -dy / length * r, dx / length * r      # 旗角上沿相对中线的偏移
    tip_x, tip_y = x + dx, top + dy
    # 旗角短，内角圆碰到的是旗角末端的圆头而不是直边：它贴着竖笔左沿，又与圆头外切
    center_x = x - r - fillet
    center_y = tip_y + math.sqrt((r + fillet) ** 2 - (center_x - tip_x) ** 2)
    share = r / (r + fillet)
    touch = point(tip_x + (center_x - tip_x) * share, tip_y + (center_y - tip_y) * share)
    return "".join([
        f"M{point(x + r, top)}V{bottom:.2f}A{r:g} {r:g} 0 0 1 {point(x - r, bottom)}V{center_y:.2f}",
        f"A{fillet:g} {fillet:g} 0 0 0 {touch}A{r:g} {r:g} 0 0 1 {point(tip_x + nx, tip_y + ny)}",
        f"L{point(x + nx, top + ny)}A{r:g} {r:g} 0 0 1 {point(x + r, top)}Z",
    ])


def arc_path(mark, radius, degrees):
    """一道圆头粗弧，圆心在竖笔与水平中线的交点，开口朝右。"""
    cap = mark["arc_width"] / 2
    sin, cos = math.sin(math.radians(degrees)), math.cos(math.radians(degrees))
    outer, inner = radius + cap, radius - cap
    at = lambda distance, side: point(mark["stem"] + distance * cos, AXIS + side * distance * sin)
    return (f"M{at(outer, -1)}A{outer:g} {outer:g} 0 0 1 {at(outer, 1)}A{cap:g} {cap:g} 0 0 1 {at(inner, 1)}"
            f"A{inner:g} {inner:g} 0 0 0 {at(inner, -1)}A{cap:g} {cap:g} 0 0 1 {at(outer, -1)}Z")


def mark_paths(mark):
    return [one_path(mark)] + [arc_path(mark, *arc) for arc in mark["arcs"]]


def bounds(mark):
    """图形外接框 x, y, 宽, 高，向外取整。"""
    r, cap = mark["width"] / 2, mark["arc_width"] / 2
    reach = max(radius * math.sin(math.radians(degrees)) + cap for radius, degrees in mark["arcs"])
    left, right = mark["stem"] + mark["flag"][0] - r, mark["stem"] + max(radius for radius, _ in mark["arcs"]) + cap
    top, bottom = min(mark["top"] - r, AXIS - reach), max(mark["bottom"] + r, AXIS + reach)
    x, y = math.floor(left), math.floor(top)
    return x, y, math.ceil(right) - x, math.ceil(bottom) - y


def fill(paths, colors):
    return "\n  ".join(f'<path d="{path}" fill="{color}"/>' for path, color in zip(paths, colors))


def icon_svg(box=(0, 0, C, C), defs="", extra=""):
    x, y, width, height = box
    return f'''<svg xmlns="http://www.w3.org/2000/svg" width="{width:g}" height="{height:g}" viewBox="{x:g} {y:g} {width:g} {height:g}">
  <defs><linearGradient id="plate" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="{PLATE_TOP}"/><stop offset="1" stop-color="{PLATE_BOTTOM}"/></linearGradient>{defs}</defs>
  <path d="{plate_path()}" fill="url(#plate)"/>
  {fill(mark_paths(ICON), (PAPER, NEAR, FAR))}{extra}
</svg>
'''


def sidebar_svg():
    """裁到底板边缘，沿内侧描一圈细边：描边按底板裁掉外面一半，36px 时约半个像素。"""
    rim = (f'\n  <path d="{plate_path()}" fill="none" stroke="{PAPER}" stroke-opacity="{RIM_OPACITY}" '
           f'stroke-width="{PLATE / 36:.1f}" clip-path="url(#edge)"/>')
    return icon_svg((EDGE, EDGE, PLATE, PLATE), f'<clipPath id="edge"><path d="{plate_path()}"/></clipPath>', rim)


def tray_svg():
    return f'''<svg xmlns="http://www.w3.org/2000/svg" width="{C}" height="{C}" viewBox="0 0 {C} {C}">
  {fill(mark_paths(TRAY), (TRAY_INK,) * 2)}
</svg>
'''


def brand_mark_js():
    one, near, far = mark_paths(ICON)
    return f'''// 由 build/logo/build_logo.py 生成,不要手改。
// 品牌标记「一呼百应」去掉底板的图形:一个 1 和向外荡开的两道弧。都是填充路径,svg 和画布可以直接用。
export const BRAND_BOX = {{ x: {bounds(ICON)[0]}, y: {bounds(ICON)[1]}, width: {bounds(ICON)[2]}, height: {bounds(ICON)[3]} }};
export const BRAND_PATHS = {{
  one: "{one}",
  near: "{near}",
  far: "{far}",
}};
'''


if __name__ == "__main__":
    logo = pathlib.Path(__file__).resolve().parent
    frontend = logo.parents[1] / "frontend" / "src"
    for target, text in {
        logo / "vibeone-icon.svg": icon_svg(),
        logo / "vibeone-tray.svg": tray_svg(),
        frontend / "assets" / "brand" / "vibeone-icon.svg": sidebar_svg(),
        frontend / "utils" / "brandMark.js": brand_mark_js(),
    }.items():
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(text, encoding="utf-8")
        print(f"wrote {target}")
