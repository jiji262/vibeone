#!/usr/bin/env python3
"""生成应用图标 appicon.png（Atrium 设计语言）。

图形讲的就是产品本身：一个客户端接进来 → 本机中继节点 → 分发给多条渠道。
颜色取界面的鼠尾草绿强调色，形状取 Atrium 的圆角语言，不用旧的朱红与方角。

改完跑 `task common:generate:icons` 重新生成 icons.icns 与 icon.ico。
"""
import pathlib

from PIL import Image, ImageDraw

SIZE = 1024
MARGIN = 100                     # Big Sur 图标栅格：1024 画布里图形占 824
BODY = SIZE - MARGIN * 2
BODY_RADIUS = 184

# 界面 accent 是 oklch(0.585 0.098 150) → #4E8C5C，这里上下各挪一档做极轻的渐变
TOP = (104, 172, 118)
BOTTOM = (62, 126, 80)
GLYPH = (246, 251, 247)

STROKE = 40                      # 线宽
PAD = 92                         # 端点焊盘边长
PAD_RADIUS = 26
CENTER_Y = SIZE // 2


def vertical_gradient(size, top, bottom):
    gradient = Image.new("RGB", (1, size), top)
    pixels = gradient.load()
    for y in range(size):
        ratio = y / max(1, size - 1)
        pixels[0, y] = tuple(round(top[i] + (bottom[i] - top[i]) * ratio) for i in range(3))
    return gradient.resize((size, size))


def pad(draw, cx, cy, fill=255):
    half = PAD / 2
    draw.rounded_rectangle([cx - half, cy - half, cx + half, cy + half], PAD_RADIUS, fill=fill)


def bar(draw, x0, x1, cy, fill=255):
    draw.rounded_rectangle([x0, cy - STROKE / 2, x1, cy + STROKE / 2], STROKE / 2, fill=fill)


def build_glyph_mask():
    """白色线路的 alpha 遮罩：255 = 画线，0 = 挖空（露出底色）。"""
    mask = Image.new("L", (SIZE, SIZE), 0)
    draw = ImageDraw.Draw(mask)

    # 左：客户端焊盘 + 引线
    pad(draw, 216, CENTER_Y)
    bar(draw, 262, 384, CENTER_Y)

    # 中：中继节点，描边方框（内部挖空露出绿底）
    draw.rounded_rectangle([376, 408, 584, 616], 58, fill=255)
    draw.rounded_rectangle([416, 448, 544, 576], 28, fill=0)

    # 右：出线主干 + 三条支路，对应「一个中继分发多条渠道」
    bar(draw, 576, 684, CENTER_Y)
    draw.rounded_rectangle([664, 352, 704, 672], STROKE / 2, fill=255)
    for y in (372, CENTER_Y, 652):
        bar(draw, 684, 756, y)
        pad(draw, 796, y)
    return mask


def build_body_mask():
    mask = Image.new("L", (SIZE, SIZE), 0)
    ImageDraw.Draw(mask).rounded_rectangle(
        [MARGIN, MARGIN, MARGIN + BODY, MARGIN + BODY], BODY_RADIUS, fill=255,
    )
    return mask


def render():
    icon = Image.new("RGBA", (SIZE, SIZE), (0, 0, 0, 0))
    body = vertical_gradient(SIZE, TOP, BOTTOM).convert("RGBA")
    icon.paste(body, (0, 0), build_body_mask())

    glyph = Image.new("RGBA", (SIZE, SIZE), GLYPH + (255,))
    icon.paste(glyph, (0, 0), build_glyph_mask())
    return icon




# ── 托盘图标 ────────────────────────────────────────────────────────────
# 菜单栏尺寸只有 ~18px，出线细节会糊成一团，只保留「节点 + 一进一出」的轮廓。
TRAY_SIZE = 512
TRAY_GREY = (85, 85, 85)         # 与旧图标同一灰度，交给系统按明暗菜单栏反色


def render_tray():
    mask = Image.new("L", (TRAY_SIZE, TRAY_SIZE), 0)
    draw = ImageDraw.Draw(mask)
    stroke = 46

    draw.rounded_rectangle([150, 150, 362, 362], 62, fill=255)
    draw.rounded_rectangle([150 + stroke, 150 + stroke, 362 - stroke, 362 - stroke], 26, fill=0)
    draw.rounded_rectangle([56, 256 - stroke / 2, 150, 256 + stroke / 2], stroke / 2, fill=255)
    draw.rounded_rectangle([362, 256 - stroke / 2, 456, 256 + stroke / 2], stroke / 2, fill=255)

    tray = Image.new("RGBA", (TRAY_SIZE, TRAY_SIZE), (0, 0, 0, 0))
    tray.paste(Image.new("RGBA", (TRAY_SIZE, TRAY_SIZE), TRAY_GREY + (255,)), (0, 0), mask)
    return tray


if __name__ == "__main__":
    out = pathlib.Path(__file__).resolve().parent
    render().save(out / "appicon.png")
    render_tray().save(out / "tray.png")
    print(f"wrote {out}/appicon.png, {out}/tray.png")
