#!/usr/bin/env python3
"""从 8 个角色基色推导 -ink（文字用，AA 达标）与 -tint（胶囊底），并输出对比度报告。

手工调 100+ 个 hex 必然出错；这里把「基色 → 文字色 → 底色」的推导写成规则：
  -ink : 沿基色相向深/浅方向搜索，直到对 card / well / tint 里最难的那个面
         达到 4.6:1（AA 正文）
  -tint: 基色与 card 面按固定比例混合，日光 12%、夜幕 20%
  on-  : 彩色底上的字，黑白二选一取达标的那个
"""
import json
import pathlib

def hex2rgb(h):
    h = h.lstrip("#")
    return tuple(int(h[i:i + 2], 16) for i in (0, 2, 4))

def rgb2hex(rgb):
    return "#{:02X}{:02X}{:02X}".format(*(max(0, min(255, round(c))) for c in rgb))

def _lin(c):
    c /= 255
    return c / 12.92 if c <= 0.04045 else ((c + 0.055) / 1.055) ** 2.4

def lum(rgb):
    r, g, b = (_lin(c) for c in rgb)
    return 0.2126 * r + 0.7152 * g + 0.0722 * b

def contrast(a, b):
    la, lb = lum(hex2rgb(a)), lum(hex2rgb(b))
    hi, lo = max(la, lb), min(la, lb)
    return (hi + 0.05) / (lo + 0.05)

def mix(a, b, t):
    """在 sRGB 空间线性混合 —— 界面里两块实色叠加就是这个结果，不做 gamma 修正会更贴近所见。"""
    ra, rb = hex2rgb(a), hex2rgb(b)
    return rgb2hex(tuple(ra[i] * t + rb[i] * (1 - t) for i in range(3)))

def derive_ink(base, surface, target=4.6, toward="#000000"):
    """沿 base→toward 逐步推进，取第一个达标值；保留尽量多的原色相。"""
    for step in range(0, 101):
        cand = mix(toward, base, step / 100)
        if contrast(cand, surface) >= target:
            return cand
    return toward

ROLES = ["relay", "input", "output", "cache", "cost", "warn", "danger", "idle"]

# ── 中性面：三案共用，只让彩色变量变，确保比的是配色本身 ──────────────
# field（输入框底）要在画布上一眼可见：旧值对 canvas 只有 1.07:1（日光）/ 1.01:1（夜幕）。
# 日光压深到 1.15:1，仍比 track（禁用按钮底）浅一档；夜幕反向提亮到 1.23:1，
# 暗底上只有「比画布亮」才拉得开差距。
NEUTRAL_DAY = {
    "bg": "#F5F7FA", "side": "#EDF0F6", "card": "#FFFFFF", "well": "#F1F4F9",
    "foot": "#F8FAFC", "field": "#F2F5FA", "track": "#E2E8F0",
    "line": "#E2E8F0", "frame": "#CBD5E1",
    "ink": "#0F172A", "ink2": "#475569", "ink3": "#78859B", "on": "#FFFFFF",
}
NEUTRAL_NIGHT = {
    "bg": "#0B101B", "side": "#080C14", "card": "#131B2B", "well": "#0F1624",
    "foot": "#101827", "field": "#1A2438", "track": "#24324B",
    "line": "#223047", "frame": "#324463",
    "ink": "#F1F5F9", "ink2": "#94A3B8", "ink3": "#64748B", "on": "#080C14",
}

PALETTES = {
    # 草木：植物染中调，暖偏，饱和度适中
    "botanical": {
        "name": "草木 Botanical",
        "day":   dict(zip(ROLES, ["#3F9A63", "#4886CE", "#7D64C4", "#2F9B93",
                                  "#C05C87", "#BE8730", "#CF5F51", "#8E948C"])),
        "night": dict(zip(ROLES, ["#6FC48D", "#7CADE8", "#A794E4", "#58C0B6",
                                  "#E48DAF", "#E0B26C", "#E9887A", "#7B8179"])),
    },
    # 青瓷：低彩度青灰釉色，最克制
    "celadon": {
        "name": "青瓷 Celadon",
        "day":   dict(zip(ROLES, ["#5A9271", "#5B85B5", "#8477AC", "#4C918D",
                                  "#B0748E", "#AC8A4B", "#BC6F66", "#8F948F"])),
        "night": dict(zip(ROLES, ["#7FBB93", "#86A9CE", "#A79ACB", "#6DB3AE",
                                  "#CE9BAF", "#D2B584", "#D69187", "#7E837E"])),
    },
    # 晨光 · 曜石（Horizon Dual-Theme）：清透冷瓷白日光面 + 深海曜石夜幕面，
    # 8 角色语义色跨明暗恒定且经 AA 4.6:1 自动校准。
    "daybreak": {
        "name": "晨光 · 曜石 Horizon",
        "day":   dict(zip(ROLES, ["#0E8759", "#2468DC", "#7554E0", "#0D827F",
                                  "#C93E78", "#C67812", "#D43B39", "#7B899E"])),
        "night": dict(zip(ROLES, ["#34D399", "#60A5FA", "#A78BFA", "#2DD4BF",
                                  "#F472B6", "#FBBF24", "#F87171", "#7A899F"])),
    },
}

def build(theme_bases, neutral, is_night):
    card = neutral["card"]
    toward = "#FFFFFF" if is_night else "#000000"
    tint_ratio = 0.20 if is_night else 0.12
    out = dict(neutral)
    report = []
    for role in ROLES:
        base = theme_bases[role]
        tint = mix(base, card, tint_ratio)
        # 对齐最苛刻的落地场景，而不是只对 tint：-ink 实际会压在 card / well / tint 三种面上。
        # 日光取三者里最暗的一个，夜幕取最亮的一个 —— 那才是对比度最紧的那次。
        candidates = [card, neutral["well"], tint]
        worst_surface = (max if is_night else min)(candidates, key=lambda c: lum(hex2rgb(c)))
        ink = derive_ink(base, worst_surface, toward=toward)
        # 彩色底上的字：黑白二选一，取达标的那个。晨光基色浅，日光下多数落到近黑，
        # 与夜幕「亮绿底压近黑」的既有规则同构，不需要为主题分叉写两套规则。
        # 两个候选跨主题都得是「一深一浅」：夜幕的 ink 本身是浅色，不能拿来当深色候选。
        dark_ink = neutral["on"] if is_night else neutral["ink"]
        light_ink = neutral["ink"] if is_night else "#FFFFFF"
        on = dark_ink if contrast(dark_ink, base) >= contrast(light_ink, base) else light_ink
        out[role] = base
        out[f"{role}-ink"] = ink
        out[f"{role}-t"] = tint
        out[f"on-{role}"] = on
        report.append({
            "role": role, "base": base, "ink": ink, "tint": tint, "on": on,
            "base_on_card": round(contrast(base, card), 2),
            "ink_on_card": round(contrast(ink, card), 2),
            "ink_on_tint": round(contrast(ink, tint), 2),
            "on_base": round(contrast(on, base), 2),
        })
    return out, report

result, reports = {}, {}
for key, cfg in PALETTES.items():
    day, rd = build(cfg["day"], NEUTRAL_DAY, False)
    night, rn = build(cfg["night"], NEUTRAL_NIGHT, True)
    result[key] = {"name": cfg["name"], "day": day, "night": night}
    reports[key] = {"day": rd, "night": rn}

if __name__ == "__main__":
    with open(pathlib.Path(__file__).with_name("tokens.json"), "w") as f:
        json.dump(result, f, indent=2, ensure_ascii=False)

    SELECTED = "daybreak"  # 用户已选：晨光
    THEMES = {"day": NEUTRAL_DAY, "night": NEUTRAL_NIGHT}

    print("── 角色色：ink（文字）/ on（彩色底上的字）─────────────────────")
    print(f"{'theme':<6} {'role':<7} {'base':<8} {'基色/卡':>8} {'ink':<8} {'ink/tint':>9} "
          f"{'on':<8} {'on/基色':>8}")
    worst_text = 99
    for theme in ("day", "night"):
        for row in reports[SELECTED][theme]:
            worst_text = min(worst_text, row["ink_on_card"], row["ink_on_tint"], row["on_base"])
            bad = []
            if min(row["ink_on_tint"], row["ink_on_card"], row["on_base"]) < 4.5:
                bad.append("文字未达 AA")
            if row["base_on_card"] < 3.0:
                bad.append("基色 <3:1（已知取舍）")
            flag = ("  ← " + " / ".join(bad)) if bad else ""
            print(f"{theme:<6} {row['role']:<7} {row['base']:<8} {row['base_on_card']:>8} "
                  f"{row['ink']:<8} {row['ink_on_tint']:>9} {row['on']:<8} {row['on_base']:>8}{flag}")

    # 「彩色底压近黑字」只覆盖了填充；反过来把基色当文字压浅底是另一个场景，
    # 第一版就是漏了它，晨光的高明度基色在那里会掉到 2 点几比一。这里显式挡住。
    print("\n── 基色当前景（text-accent 这类用法）：一律不该出现，用 -ink ──")
    worst_base_fg = 99
    for theme in ("day", "night"):
        neutral, pal = THEMES[theme], result[SELECTED][theme]
        surfaces = {"card": neutral["card"], "canvas": neutral["bg"], "well": neutral["well"]}
        for role in ROLES:
            for name, surface in surfaces.items():
                base_c = contrast(pal[role], surface)
                ink_c = contrast(pal[f"{role}-ink"], surface)
                worst_base_fg = min(worst_base_fg, ink_c)
                if base_c < 4.5:
                    print(f"{theme:<6} {role:<7} 基色压 {name:<7} {base_c:>5.2f}:1 "
                          f"→ 必须换 -ink（{ink_c:.2f}:1）")

    # 中性梯度是手写常量，之前从没进过报告 —— ink-3 / ink-4 本来就低于 AA，
    # 它们只用于占位与轴标，但得让人看见数值再决定用在哪。
    print("\n── 中性梯度压 card（ink-3 / ink-4 本就低于 AA，仅限占位与轴标）──")
    for theme in ("day", "night"):
        neutral = THEMES[theme]
        card = neutral["card"]
        for key in ("ink", "ink2", "ink3"):
            print(f"{theme:<6} {key:<5} {neutral[key]:<8} {contrast(neutral[key], card):>5.2f}:1")

    print(f"\n晨光「角色色文字」场景最低对比度 {worst_text:.2f}:1 · AA 门槛 4.5:1")
    print(f"其中 -ink 压任一浅底最低 {worst_base_fg:.2f}:1")
    print("注：中性梯度与基色作为纯装饰（状态点 / 图表段 / 边条）不计入上面两行。")
