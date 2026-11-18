#!/usr/bin/env python3
"""生成 DMG 安装窗口背景图（晨光 Daybreak 设计语言，与 frontend/src/style/global.css 同源 token）。

产出 background.png(1x) + background@2x.png，再由 tiffutil 合成 background.tiff
供 create-dmg 使用（Retina 下不糊）。

⚠️ 这里的 WIN_W / WINDOW_H 与 ICON / *_XY 坐标必须与 build/darwin/Taskfile.yml 里
   create-dmg 的 --window-size / --icon-size / --icon / --app-drop-link 严格一致。
"""
import glob
import math
import pathlib

from PIL import Image, ImageDraw, ImageFilter, ImageFont

# create-dmg 的 --window-size 给的是窗口外框，macOS 新版 Finder 无工具栏标题栏高 34pt，
# 背景图按「内容区」(570 - 34 = 536pt) 出，避免图比可视区高触发纵向滚动条。
WINDOW_H = 570
TITLEBAR = 34
WIN_W, WIN_H = 660, WINDOW_H - TITLEBAR  # 660 x 536 内容区
ICON = 104                               # 对应 --icon-size 104

# 图标中心坐标（逻辑点，原点为内容区左上角）
APP_XY = (164, 222)
DROP_XY = (496, 222)
FIX_XY = (128, 418)

# 晨光 Daybreak 日光主题 token（与 frontend/src/style/global.css 一致）
CANVAS = (245, 247, 250)          # #F5F7FA
CARD = (255, 255, 255)            # #FFFFFF
WELL = (241, 244, 249)            # #F1F4F9
WELL_2 = (248, 250, 252)          # #F8FAFC
HAIRLINE = (226, 232, 240)        # #E2E8F0
DIVIDER = (235, 239, 244)         # #EBEFF4
INK = (15, 23, 42)                # #0F172A
INK_2 = (71, 85, 105)             # #475569
INK_3 = (120, 133, 155)           # #78859B
ACCENT = (14, 135, 89)            # #0E8759
ACCENT_INK = (12, 120, 79)        # #0C784F
ACCENT_TINT = (226, 241, 235)     # #E2F1EB
ACCENT_SEL = (243, 249, 247)      # #F3F9F7
ACCENT_BORDER = (167, 218, 198)   # 柔和绿描边
WARN_INK = (154, 94, 14)          # #9A5E0E
WARN_TINT = (248, 239, 227)       # #F8EFE3
WARN_BORDER = (237, 212, 178)


def font(kind, size, s):
    """kind: mono / cjk / cjk-medium / cjk-semibold。s 为缩放倍数。"""
    px = round(size * s)
    if kind == "mono":
        return ImageFont.truetype("/System/Library/Fonts/Menlo.ttc", px, index=0)
    idx_map = {"cjk": 3, "cjk-medium": 7, "cjk-semibold": 11}
    idx = idx_map.get(kind, 3)
    for pat in ("/System/Library/AssetsV2/**/PingFang.ttc",
                "/System/Library/Fonts/**/PingFang.ttc"):
        hit = glob.glob(pat, recursive=True)
        if hit:
            return ImageFont.truetype(hit[0], px, index=idx)
    return ImageFont.truetype("/System/Library/Fonts/Hiragino Sans GB.ttc", px,
                              index=2 if kind != "cjk" else 0)


def tracked(d, xy, text, f, fill, track):
    x, y = xy
    for ch in text:
        d.text((x, y), ch, font=f, fill=fill)
        x += d.textlength(ch, font=f) + track


def brand_mark(im, x, y, side_pt, s):
    """页眉品牌图标：直接取 build/appicon.png 缩图，与 Dock 图标一致。"""
    icon_path = pathlib.Path(__file__).resolve().parents[1] / "appicon.png"
    if not icon_path.exists():
        return
    side = round(side_pt * s)
    icon = Image.open(icon_path).convert("RGBA").resize((side, side), Image.LANCZOS)
    im.paste(icon, (round(x * s), round(y * s)), icon)


def draw_soft_card_shadow(im, box_pt, radius_pt, s):
    """为主卡片绘制极柔和的环境投影，保持晨光主题通透感。"""
    shadow = Image.new("RGBA", im.size, (0, 0, 0, 0))
    sd = ImageDraw.Draw(shadow)
    x0, y0, x1, y1 = [round(v * s) for v in box_pt]
    sd.rounded_rectangle([x0, y0 + round(3 * s), x1, y1 + round(4 * s)],
                         round(radius_pt * s), fill=(15, 23, 42, 13))
    shadow = shadow.filter(ImageFilter.GaussianBlur(radius=6 * s))
    im.alpha_composite(shadow)


def draw_dashed_rounded_rect(d, box_pt, radius_pt, color, width_pt, dash_pt, gap_pt, s):
    """在 Applications 落点周围绘制圆角虚线框，明确传达「拖入此处」语义。"""
    x0, y0, x1, y1 = [v * s for v in box_pt]
    r = radius_pt * s
    w = max(1, round(width_pt * s))
    dash = dash_pt * s
    gap = gap_pt * s

    # 采样圆角矩形周长点集再按 dash/gap 切分线段
    pts = []
    steps_arc = 16

    def add_line(ax, ay, bx, by):
        dist = math.hypot(bx - ax, by - ay)
        n = max(2, int(dist / (1.5 * s)))
        for i in range(n):
            t = i / n
            pts.append((ax + (bx - ax) * t, ay + (by - ay) * t))

    def add_arc(cx, cy, start_deg, end_deg):
        for i in range(steps_arc):
            ang = math.radians(start_deg + (end_deg - start_deg) * (i / steps_arc))
            pts.append((cx + r * math.cos(ang), cy + r * math.sin(ang)))

    add_line(x0 + r, y0, x1 - r, y0)
    add_arc(x1 - r, y0 + r, -90, 0)
    add_line(x1, y0 + r, x1, y1 - r)
    add_arc(x1 - r, y1 - r, 0, 90)
    add_line(x1 - r, y1, x0 + r, y1)
    add_arc(x0 + r, y1 - r, 90, 180)
    add_line(x0, y1 - r, x0, y0 + r)
    add_arc(x0 + r, y0 + r, 180, 270)
    pts.append(pts[0])

    acc = 0.0
    cycle = dash + gap
    for i in range(len(pts) - 1):
        p0, p1 = pts[i], pts[i + 1]
        seg_len = math.hypot(p1[0] - p0[0], p1[1] - p0[1])
        if (acc % cycle) < dash:
            d.line([p0, p1], fill=color, width=w)
        acc += seg_len


def draw_pill(d, center_xy_pt, text, f, bg, fg, border, pad_x_pt, pad_y_pt, s):
    cx, cy = center_xy_pt[0] * s, center_xy_pt[1] * s
    bbox = d.textbbox((0, 0), text, font=f)
    tw, th = bbox[2] - bbox[0], bbox[3] - bbox[1]
    pw = tw + pad_x_pt * 2 * s
    ph = th + pad_y_pt * 2 * s
    x0, y0, x1, y1 = cx - pw / 2, cy - ph / 2, cx + pw / 2, cy + ph / 2
    d.rounded_rectangle([x0, y0, x1, y1], ph / 2, fill=bg,
                        outline=border, width=max(1, round(1 * s)) if border else 0)
    d.text((cx, cy), text, font=f, fill=fg, anchor="mm")


def draw_left_pill(d, xy_pt, text, f, bg, fg, border, pad_x_pt, pad_y_pt, s):
    x0, y0 = xy_pt[0] * s, xy_pt[1] * s
    bbox = d.textbbox((0, 0), text, font=f)
    tw, th = bbox[2] - bbox[0], bbox[3] - bbox[1]
    pw = tw + pad_x_pt * 2 * s
    ph = th + pad_y_pt * 2 * s
    d.rounded_rectangle([x0, y0, x0 + pw, y0 + ph], ph / 2, fill=bg,
                        outline=border, width=max(1, round(1 * s)) if border else 0)
    d.text((x0 + pw / 2, y0 + ph / 2), text, font=f, fill=fg, anchor="mm")
    return (pw / s, ph / s)


def draw_drag_arrow(d, x0_pt, x1_pt, y_pt, s):
    """居中信号流拖拽箭头：呼应 VibeOne 脉冲图形，渐进虚线 + 实心箭头。"""
    x0, x1, y = x0_pt * s, x1_pt * s, y_pt * s
    h = max(2, round(2.5 * s))
    head_len = 11 * s
    head_half = 6.5 * s
    end_line = x1 - head_len + 1 * s

    # 左侧起点圆点
    r_dot = 3.2 * s
    d.ellipse([x0 - r_dot, y - r_dot, x0 + r_dot, y + r_dot], fill=ACCENT)

    # 信号虚线段
    cur = x0 + 8 * s
    step = 12 * s
    dash_w = 7 * s
    while cur < end_line - 3 * s:
        seg_end = min(cur + dash_w, end_line - 2 * s)
        d.rounded_rectangle([cur, y - h / 2, seg_end, y + h / 2], h / 2, fill=ACCENT)
        cur += step

    # 右侧箭头头部
    d.polygon([
        (x1, y),
        (x1 - head_len, y - head_half),
        (x1 - head_len + 2.5 * s, y),
        (x1 - head_len, y + head_half),
    ], fill=ACCENT)


def render(s):
    """s=1 出 1x，s=2 出 @2x。"""
    im = Image.new("RGBA", (round(WIN_W * s), round(WIN_H * s)), CANVAS + (255,))
    d = ImageDraw.Draw(im, "RGBA")

    # ── 1. 顶部品牌页眉 ────────────────────────────────────────────────
    brand_mark(im, 34, 21, 32, s)
    d.text((75 * s, 21 * s), "VibeOne", font=font("cjk-semibold", 16.5, s), fill=INK)
    tracked(d, (76 * s, 42 * s), "LOCAL AI WORKSPACE", font("mono", 8.5, s), INK_3, 1.6 * s)

    f_badge = font("mono", 9, s)
    draw_pill(d, (WIN_W - 76, 37), "MACOS DMG", f_badge,
              WELL, INK_2, HAIRLINE, 10, 4.5, s)

    # ── 2. 主安装舞台卡片（明确指引拖动到 Applications） ─────────────────
    stage_box = (32, 68, 628, 336)
    draw_soft_card_shadow(im, stage_box, 18, s)
    d.rounded_rectangle([v * s for v in stage_box], 18 * s, fill=CARD,
                        outline=HAIRLINE, width=max(1, round(1 * s)))

    # 卡片顶部步骤说明栏
    step_cx, step_cy, step_r = 58 * s, 102 * s, 11 * s
    d.ellipse([step_cx - step_r, step_cy - step_r, step_cx + step_r, step_cy + step_r], fill=ACCENT)
    d.text((step_cx, step_cy), "1", font=font("mono", 11, s), fill=(255, 255, 255), anchor="mm")

    d.text((78 * s, 102 * s),
           "将左侧 VibeOne 拖动到右侧 Applications 文件夹完成安装",
           font=font("cjk-semibold", 14, s), fill=INK, anchor="lm")
    d.text((606 * s, 102 * s), "按住拖入 →",
           font=font("cjk-medium", 11.5, s), fill=ACCENT_INK, anchor="rm")

    # 卡片内部分割线
    d.line([(50 * s, 132 * s), (610 * s, 132 * s)], fill=DIVIDER, width=max(1, round(1 * s)))

    # 左右图标落位底座（包住 104pt 图标 + Finder 下方文件名标签）
    pad_half_w = 74
    pad_top, pad_bottom = 150, 316
    app_pad = (APP_XY[0] - pad_half_w, pad_top, APP_XY[0] + pad_half_w, pad_bottom)
    drop_pad = (DROP_XY[0] - pad_half_w, pad_top, DROP_XY[0] + pad_half_w, pad_bottom)

    d.rounded_rectangle([v * s for v in app_pad], 16 * s, fill=WELL_2,
                        outline=HAIRLINE, width=max(1, round(1 * s)))
    d.rounded_rectangle([v * s for v in drop_pad], 16 * s, fill=ACCENT_SEL)
    draw_dashed_rounded_rect(d, drop_pad, 16, ACCENT_BORDER, 1.5, 6, 4.5, s)

    # 中间拖拽引导胶囊 + 脉冲箭头 + 副文案
    mid_x = (APP_XY[0] + DROP_XY[0]) / 2
    draw_pill(d, (mid_x, 190), "拖到 Applications",
              font("cjk-medium", 11.5, s), ACCENT_TINT, ACCENT_INK, ACCENT_BORDER, 11, 4.5, s)
    draw_drag_arrow(d, APP_XY[0] + pad_half_w + 16, DROP_XY[0] - pad_half_w - 16, 224, s)
    d.text((mid_x * s, 254 * s), "松开即可拷入「应用程序」",
           font=font("cjk", 11, s), fill=INK_3, anchor="mm")

    # ── 3. 底部排障辅助说明卡（左侧放 提示损坏？点我 脚本） ─────────────
    help_box = (32, 352, 628, 514)
    d.rounded_rectangle([v * s for v in help_box], 16 * s, fill=WELL,
                        outline=HAIRLINE, width=max(1, round(1 * s)))

    # 左侧脚本槽位与右侧说明之间的竖向分割线
    d.line([(212 * s, 372 * s), (212 * s, 494 * s)], fill=HAIRLINE, width=max(1, round(1 * s)))

    tx = 232
    pill_w, _ = draw_left_pill(d, (tx, 372), "备用排障",
                               font("cjk-medium", 10.5, s), WARN_TINT, WARN_INK, WARN_BORDER, 8, 3, s)
    d.text(((tx + pill_w + 8) * s, 382 * s),
           "首次打开提示「已损坏，无法打开」？",
           font=font("cjk-semibold", 13, s), fill=INK, anchor="lm")

    d.text((tx * s, 415 * s),
           "① 先按上方步骤把 VibeOne 拖进 Applications（应用程序）",
           font=font("cjk", 11.5, s), fill=INK_2, anchor="lm")
    d.text((tx * s, 441 * s),
           "② 再双击左侧「提示损坏？点我」脚本，自动移除隔离属性",
           font=font("cjk", 11.5, s), fill=INK_2, anchor="lm")
    d.text((tx * s, 472 * s),
           "原理：执行 xattr -cr /Applications/VibeOne.app（正常打开则无需运行）",
           font=font("cjk", 10.5, s), fill=INK_3, anchor="lm")

    return im.convert("RGB")


if __name__ == "__main__":
    out = pathlib.Path(__file__).resolve().parent
    render(1).save(out / "background.png")
    render(2).save(out / "background@2x.png")
    print(f"wrote {out}/background.png, {out}/background@2x.png")
