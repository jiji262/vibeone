#!/usr/bin/env python3
"""把晨光配色摊成 global.css 的 --atr-* token 块。

沿用仓库既有的 token 命名（accent / danger / info / chart-in …），只换值并补新角色 ——
重命名会波及 40 个 Vue 文件里 400+ 处 class，不是主题改版该付的代价。

推导一律复用 build_palette.build() 的结果，这里只做「角色 → 既有 token 名」的映射
与几个额外面色（danger 的三档底、accent 选中行）。不重新推 ink / tint，否则
build_palette 打印的对比度报告描述的就不是真正落盘的值了。

用法（必须在本目录下跑，tokens.json 与 tokens.css 都写在这里）：
    python3 emit_css.py > tokens.css
"""
import pathlib

from build_palette import PALETTES, hex2rgb, mix, result

PICK = "daybreak"
ROLE_TO_TOKEN = {
    "relay": "accent",   # relay 绿沿用 accent 命名
    "input": "info",     # input 蓝沿用 info 命名
    "output": "output",
    "cache": "cache",
    "cost": "cost",
    "warn": "warn",
    "danger": "danger",
}

def channels(h):
    return " ".join(str(c) for c in hex2rgb(h))

def build_tokens(pal, is_night):
    """pal 是 build_palette.result[PICK][theme]，已含 base / -ink / -t / on- 与中性面。"""
    card = pal["card"]
    t = lambda c, r: mix(c, card, r)
    tok = {
        # ── 面 ──────────────────────────────────────────────
        "canvas": pal["bg"], "sidebar": pal["side"], "card": card,
        "well": pal["well"], "well-2": mix(pal["well"], card, 0.5),
        "field": pal["field"],
        "chip": mix(pal["well"], pal["line"], 0.45) if not is_night else mix(pal["well"], pal["frame"], 0.55),
        "foot": pal["foot"],
        "hairline": pal["line"], "hairline-strong": pal["frame"],
        "grid": mix(pal["line"], card, 0.7),
        "axis": mix(pal["frame"], card, 0.75 if not is_night else 0.8),
        "dot": pal["idle"],
        "dash": mix(pal["frame"], card, 0.85 if not is_night else 0.9),
        "track": pal["track"], "track-2": mix(pal["track"], card, 0.6),
        # ── 字 ──────────────────────────────────────────────
        "ink": pal["ink"], "ink-1": mix(pal["ink"], pal["ink2"], 0.55),
        "ink-2": pal["ink2"], "ink-3": pal["ink3"],
        "ink-4": mix(pal["ink3"], card, 0.8),
        "nav-idle": mix(pal["ink2"], pal["ink"], 0.75) if not is_night else pal["ink2"],
    }

    # ── 七个角色 → 既有 token 名，值全部取自已校验的推导结果 ──
    for role, name in ROLE_TO_TOKEN.items():
        tok[name] = pal[role]
        tok[f"{name}-ink"] = pal[f"{role}-ink"]
        tok[f"{name}-tint"] = pal[f"{role}-t"]
        tok[f"on-{name}"] = pal[f"on-{role}"]

    # ── 各角色的额外面色：只是更浅/更深的同相底，不参与文字对比度校验 ──
    deepen = "#FFFFFF" if is_night else "#000000"
    tok["accent-ink-deep"] = mix(pal["relay-ink"], deepen, 0.82)
    tok["accent-sel"] = t(pal["relay"], 0.10 if is_night else 0.05)
    tok["accent-deep"] = pal["relay"]
    tok["danger-ink-deep"] = mix(pal["danger-ink"], deepen, 0.82)
    tok["danger-ink-soft"] = mix(pal["danger-ink"], pal["ink2"], 0.55)
    tok["danger-surface"] = t(pal["danger"], 0.14 if is_night else 0.08)
    tok["danger-code"] = t(pal["danger"], 0.09 if is_night else 0.04)
    tok["danger-edge"] = t(pal["danger"], 0.45 if is_night else 0.38)

    # ── 图表三段：缓存读 青 / 输入 蓝 / 输出 紫 ──
    tok["chart-cache"] = pal["cache"]
    tok["chart-in"] = pal["input"]
    tok["chart-out"] = pal["output"]
    # 模型分布环用自己的序数梯度，不借角色色 —— 同一屏里紫既表示「输出」
    # 又表示「第三个模型」的话，语义分色就不成立了。
    # 绿三档 + 中性三档，靠明度而不是色相区分；每档对 card 的对比度都在 2:1 以上，
    # 单纯往 card 方向淡化会让第三档糊在白底上（实测 1.4:1）。
    if is_night:
        series = [pal["relay"], t(pal["relay"], 0.62), t(pal["relay"], 0.34),
                  pal["ink2"], pal["ink3"], mix(pal["ink3"], card, 0.55)]
    else:
        series = [pal["relay"], pal["relay-ink"], t(pal["relay"], 0.55),
                  pal["ink2"], pal["ink3"], mix(pal["ink3"], card, 0.55)]
    for i, value in enumerate(series, start=1):
        tok[f"series-{i}"] = value

    # ── 反相面（悬停气泡 / Toast）：日光深底浅字，夜幕反过来 ──
    day = result[PICK]["day"]
    tok["inverse"] = "#262A24" if not is_night else "#EAEDE7"
    tok["inverse-ink"] = "#F2F4F0" if not is_night else day["ink"]
    tok["inverse-ink-2"] = "#A8ADA5" if not is_night else day["ink2"]
    tok["inverse-line"] = "#3A3F38" if not is_night else day["frame"]
    tok["shadow"] = pal["ink"] if not is_night else "#000000"
    return tok

def emit(tok, is_night):
    lines = [f"  --atr-{k}: {channels(v)}; /* {v} */" for k, v in tok.items()]
    # 阴影：内联面零阴影，用 1px 发丝线顶替；只有浮层保留最小投影
    lines += [
        "",
        "  /* 直角面上打模糊柔影会糊成脏边：内联层级改由 1px 发丝线承担，",
        "     只有真正浮在遮罩之上的抽屉 / 弹窗 / 气泡保留最小投影。 */",
        "  --atr-shadow-card: 0 0 0 1px rgb(var(--atr-hairline));",
        "  --atr-shadow-raise: 0 0 0 1px rgb(var(--atr-hairline-strong));",
        "  --atr-shadow-pop: 0 0 0 1px rgb(var(--atr-hairline-strong)), "
        f"0 8px 20px -14px rgb(var(--atr-shadow) / {0.65 if is_night else 0.22});",
        "  --atr-shadow-drawer: -1px 0 0 0 rgb(var(--atr-hairline-strong)), "
        f"-20px 0 44px -28px rgb(var(--atr-shadow) / {0.7 if is_night else 0.26});",
        "  --atr-shadow-modal: 0 0 0 1px rgb(var(--atr-hairline-strong)), "
        f"0 20px 48px -24px rgb(var(--atr-shadow) / {0.7 if is_night else 0.26});",
        f"  --atr-scrim: rgb(var(--atr-shadow) / {0.62 if is_night else 0.2});",
        f"  color-scheme: {'dark' if is_night else 'light'};",
    ]
    return "\n".join(lines)

if __name__ == "__main__":
    assert PICK in PALETTES
    print(":root {")
    print(emit(build_tokens(result[PICK]["day"], False), False))
    print("}")
    print()
    print('[data-theme="night"] {')
    print(emit(build_tokens(result[PICK]["night"], True), True))
    print("}")
