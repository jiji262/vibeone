#!/usr/bin/env python3
"""由 tokens.json 生成三案对比稿 —— hex 不手抄，字体 base64 内嵌保证单文件可移植。"""
import base64
import json
import pathlib

ROLES = ["relay", "input", "output", "cache", "cost", "warn", "danger", "idle"]
ROLE_CN = {"relay": "relay 绿", "input": "input 蓝", "output": "output 紫", "cache": "cache 青",
           "cost": "cost 品红", "warn": "warn 琥珀", "danger": "danger 红", "idle": "idle 灰"}
SURFACES = [("bg", "canvas"), ("side", "sidebar"), ("card", "card"),
            ("well", "well"), ("line", "line"), ("ink", "ink")]

REPO = pathlib.Path(__file__).resolve().parent.parent
FONT_SETS = {
    "public": [("Public Sans", REPO / "frontend/src/style/fonts/PublicSans-{w}.woff2"),
               ("Roboto Mono", REPO / "frontend/src/style/fonts/RobotoMono-{w}.woff2")],
    "source": [("Source Sans 3", pathlib.Path("/tmp/fontfetch/fontsource-source-sans-3-5.3.0/files/source-sans-3-latin-{w}-normal.woff2")),
               ("IBM Plex Mono", pathlib.Path("/tmp/fontfetch/fontsource-ibm-plex-mono-5.3.0/files/ibm-plex-mono-latin-{w}-normal.woff2"))],
}

def font_faces():
    out = []
    for pairs in FONT_SETS.values():
        for family, tmpl in pairs:
            for w in (400, 500, 600):
                data = pathlib.Path(str(tmpl).replace("{w}", str(w))).read_bytes()
                b64 = base64.b64encode(data).decode()
                out.append(f'@font-face{{font-family:"{family}";src:url(data:font/woff2;base64,{b64}) '
                           f'format("woff2");font-weight:{w};font-display:swap}}')
    return "\n".join(out)

def theme_vars(tok, is_night):
    """把 tokens.json 的一个主题摊平成 CSS 变量块。"""
    v = [f"--{k}:{val}" for k, val in tok.items()]
    # 结构性变量：A 控制台 = 零阴影 + 1px 发丝线
    v += [
        f"--rule:1px solid {tok['line']}",
        f"--btn-rule:1px solid {tok['frame']}",
        f"--inp-rule:1px solid {tok['line']}",
        f"--row-rule:1px solid {tok['line']}",
        "--shadow:none", "--nav-on-shadow:none",
        f"--nav-on-edge:2px solid {tok['relay']}",
        f"--side-rule:1px solid {tok['line']}",
        f"--live-edge:1px solid {tok['relay']}",
        "--kpi-edge:2px solid",
    ]
    return ";".join(v) + ";" + ("color-scheme:dark" if is_night else "color-scheme:light")

def _label_on(hex_bg):
    """色卡标签黑白二选一 —— 按背景亮度自动定，不手写就不会出现深字压深底。"""
    r, g, b = (int(hex_bg.lstrip("#")[i:i + 2], 16) for i in (0, 2, 4))
    def lin(c):
        c /= 255
        return c / 12.92 if c <= 0.04045 else ((c + 0.055) / 1.055) ** 2.4
    return "#101010" if 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b) > 0.32 else "#F4F4F0"

def swatches(tok, night):
    cells = "".join(
        f'<div class="sw" style="background:{tok[r]}"><i style="color:{_label_on(tok[r])}">'
        f'{tok[r][1:]}</i></div>' for r in ROLES)
    caps = "".join(f"<span>{r}</span>" for r in ROLES)
    scells = "".join(
        f'<div class="sw" style="background:{tok[k]}">'
        f'<i style="color:{_label_on(tok[k])}">'
        f'{tok[k][1:]}</i></div>' for k, _ in SURFACES)
    scaps = "".join(f"<span>{lab}</span>" for _, lab in SURFACES)
    title = "夜幕 Night" if night else "日光 Daylight"
    return (f'<div class="pal-col"><b>{title} · 角色色</b>'
            f'<div class="sw-row">{cells}</div><div class="sw-cap">{caps}</div>'
            f'<div class="sw-row surf" style="margin-top:14px">{scells}</div>'
            f'<div class="sw-cap surf">{scaps}</div></div>')

tokens = json.loads(pathlib.Path("tokens.json").read_text())

theme_css = "\n".join(
    f".t-{key}-{theme}{{{theme_vars(tokens[key][theme], theme == 'night')}}}"
    for key in tokens for theme in ("day", "night"))

palette_sections = []
META = {
    "botanical": ("草木 Botanical",
                  "植物染的中调色：叶绿、天青、藤紫、湖青、茜红、蜜黄、赤陶。饱和度收在中段，颜色有体温但不喧哗。",
                  "8 个角色基色全部 ≥3:1，文字变体最低 4.61:1 —— 三案里唯一没有任何可访问性妥协的。",
                  "推荐"),
    "celadon": ("青瓷 Celadon",
                "釉色系：整组往青灰方向压，彩度比草木再低一档，像瓷器上的窑变色。最克制，长时间盯着最不累。",
                "基色全部 ≥3:1；代价是八个色之间的区分度变窄，四序列堆叠柱要靠明度而不只是色相。",
                ""),
    "daybreak": ("晨光 Daybreak",
                 "明度最高的一组，色彩最通透最跳，最接近「清新」的字面意思。",
                 "7 个基色在白卡上低于 3:1 —— 状态点和图表段作为唯一信息载体时偏弱，需要额外加描边或标签补偿。",
                 "有代价"),
}
for key in ("botanical", "celadon", "daybreak"):
    name, pitch, note, tag = META[key]
    tag_html = f'<span class="tag">{tag}</span>' if tag else ""
    palette_sections.append(f"""
  <section class="dir">
    <div class="dir-hd">
      <div>
        <div class="school">配色 {"ABC"[list(tokens).index(key)]} · A 控制台 结构不变，只换彩色</div>
        <h2>{name}{tag_html}</h2>
        <p class="pitch">{pitch}</p>
      </div>
      <div class="means"><b>可访问性</b>{note}</div>
    </div>
    <div class="pal">{swatches(tokens[key]['day'], False)}{swatches(tokens[key]['night'], True)}</div>
    <div class="mock-lab">{name} · 日光 Daylight</div>
    <div class="mock-scroll"><div class="app t-{key}-day f-public" data-mock></div></div>
    <div class="mock-lab">{name} · 夜幕 Night</div>
    <div class="mock-scroll"><div class="app t-{key}-night f-public" data-mock></div></div>
  </section>""")

SPECIMEN = """
  <section class="dir">
    <div class="dir-hd">
      <div>
        <div class="school">附加议题 · 字体</div>
        <h2>换不换字体</h2>
        <p class="pitch">现状 Public Sans 是 Franklin Gothic 谱系的美式哥特体 —— 骨架方正、字腔封闭，偏机械。
        humanist（人文主义）的 Source Sans 3 字腔更开、笔画收尾更松，跟「清新自然」是同一套语言。
        等宽从 Roboto Mono 换成 IBM Plex Mono，小字号下的数字辨识度更好。</p>
      </div>
      <div class="means"><b>成本</b>两个字体都是 OFL，各 15K/字重，共 6 个 woff2 文件 vendor 进 <code>frontend/src/style/fonts/</code>，
      不接 CDN，离线可用。中文仍回退 PingFang SC。</div>
    </div>
    <div class="spec">
      <div class="spec-col f-public">
        <b>现状 · Public Sans + Roboto Mono</b>
        <div class="s-h1">中继</div>
        <div class="s-body">本机服务的开关与连通情况。Provider 是权威状态，模型数直接由它数。</div>
        <div class="s-kick">SECTION · UPSTREAM CHANNEL</div>
        <div class="s-num">1.24<em>M</em> · $4.28 · 892K</div>
        <div class="s-mono">127.0.0.1:18080 · claude-sonnet-4-5 · 0123456789</div>
        <div class="s-latin">Handgloves rendering quality — 13.5px body copy</div>
      </div>
      <div class="spec-col f-source">
        <b>候选 · Source Sans 3 + IBM Plex Mono</b>
        <div class="s-h1">中继</div>
        <div class="s-body">本机服务的开关与连通情况。Provider 是权威状态，模型数直接由它数。</div>
        <div class="s-kick">SECTION · UPSTREAM CHANNEL</div>
        <div class="s-num">1.24<em>M</em> · $4.28 · 892K</div>
        <div class="s-mono">127.0.0.1:18080 · claude-sonnet-4-5 · 0123456789</div>
        <div class="s-latin">Handgloves rendering quality — 13.5px body copy</div>
      </div>
    </div>
    <div class="mock-lab">草木 · 日光 · 换成 Source Sans 3 + IBM Plex Mono</div>
    <div class="mock-scroll"><div class="app t-botanical-day f-source" data-mock></div></div>
  </section>
"""

CSS_STATIC = """
:root{
  --pg-bg:#EFEFEA; --pg-card:#FFFFFF; --pg-ink:#1D211C; --pg-ink2:#5A6058; --pg-ink3:#8C9189; --pg-line:#DEDED6;
}
*{box-sizing:border-box}
body{margin:0;background:var(--pg-bg);color:var(--pg-ink);
  font-family:"Public Sans","PingFang SC",system-ui,sans-serif;font-size:14px;line-height:1.6;-webkit-font-smoothing:antialiased}
.wrap{max-width:1280px;margin:0 auto;padding:56px 24px 120px}
h1,h2,h3{margin:0;font-weight:600;letter-spacing:-.02em}
p{margin:0}
code{font-family:"Roboto Mono",monospace;font-size:.92em;background:#E4E4DC;padding:1px 5px}

.hd{border-top:3px solid var(--pg-ink);padding-top:18px;margin-bottom:44px}
.hd .eyebrow{font-family:"Roboto Mono",monospace;font-size:11.5px;letter-spacing:.18em;text-transform:uppercase;color:var(--pg-ink3)}
.hd h1{font-size:34px;margin:8px 0 10px}
.hd .sub{color:var(--pg-ink2);font-size:15px;max-width:70ch}

.blk{background:var(--pg-card);border:1px solid var(--pg-line);padding:22px 24px;margin-bottom:24px}
.blk h3{font-size:15px;margin-bottom:12px}
.blk h3 .n{font-family:"Roboto Mono",monospace;color:var(--pg-ink3);margin-right:8px;font-weight:500}
ul.tight{margin:0;padding-left:18px;color:var(--pg-ink2);font-size:13.5px}
ul.tight li{margin-bottom:5px}
ul.tight b{color:var(--pg-ink)}

.dir{margin-top:60px}
.dir-hd{border-top:3px solid var(--pg-ink);padding-top:16px;display:grid;grid-template-columns:1fr 330px;gap:32px;align-items:start;margin-bottom:22px}
.dir-hd h2{font-size:26px;display:flex;align-items:center;gap:10px}
.dir-hd .tag{font-family:"Roboto Mono",monospace;font-size:11px;letter-spacing:.1em;border:1px solid var(--pg-ink);padding:2px 8px;font-weight:500}
.dir-hd .school{font-family:"Roboto Mono",monospace;font-size:11.5px;letter-spacing:.14em;text-transform:uppercase;color:var(--pg-ink3);margin-bottom:6px}
.dir-hd .pitch{color:var(--pg-ink2);font-size:14.5px;margin-top:10px;max-width:62ch}
.means{background:var(--pg-card);border:1px solid var(--pg-line);padding:14px 16px;font-size:13px;color:var(--pg-ink2)}
.means b{display:block;font-family:"Roboto Mono",monospace;font-size:10.5px;letter-spacing:.14em;text-transform:uppercase;color:var(--pg-ink3);margin-bottom:6px;font-weight:500}

.pal{display:grid;grid-template-columns:repeat(2,1fr);gap:20px;margin-bottom:24px}
.pal-col{background:var(--pg-card);border:1px solid var(--pg-line);padding:16px}
.pal-col > b{display:block;font-family:"Roboto Mono",monospace;font-size:10.5px;letter-spacing:.16em;text-transform:uppercase;color:var(--pg-ink3);margin-bottom:12px;font-weight:500}
.sw-row{display:grid;grid-template-columns:repeat(8,1fr);gap:4px;margin-bottom:10px}
.sw{height:52px;display:flex;flex-direction:column;justify-content:flex-end;padding:5px}
.sw i{font-family:"Roboto Mono",monospace;font-size:9px;font-style:normal;line-height:1.25}
.sw-row.surf{grid-template-columns:repeat(6,1fr)}
.sw-row.surf .sw{height:40px;border:1px solid var(--pg-line)}
.sw-cap{display:grid;grid-template-columns:repeat(8,1fr);gap:4px}
.sw-cap span{font-family:"Roboto Mono",monospace;font-size:9.5px;color:var(--pg-ink3);text-align:center}
.sw-cap.surf{grid-template-columns:repeat(6,1fr)}

.mock-lab{font-family:"Roboto Mono",monospace;font-size:10.5px;letter-spacing:.16em;text-transform:uppercase;color:var(--pg-ink3);margin:20px 0 8px}
.mock-scroll{overflow-x:auto;padding-bottom:4px}

.spec{display:grid;grid-template-columns:repeat(2,1fr);gap:20px;margin-bottom:8px}
.spec-col{background:var(--pg-card);border:1px solid var(--pg-line);padding:20px 22px}
.spec-col > b{display:block;font-family:"Roboto Mono",monospace;font-size:10.5px;letter-spacing:.14em;color:var(--pg-ink3);margin-bottom:16px;font-weight:500}
.spec-col .s-h1{font-family:var(--sans);font-size:26px;font-weight:600;letter-spacing:-.02em}
.spec-col .s-body{font-family:var(--sans);font-size:14px;color:var(--pg-ink2);margin-top:8px}
.spec-col .s-kick{font-family:var(--mono);font-size:11px;letter-spacing:.16em;color:var(--pg-ink3);margin-top:16px}
.spec-col .s-num{font-family:var(--mono);font-size:26px;font-weight:500;letter-spacing:-.02em;margin-top:8px}
.spec-col .s-num em{font-size:15px;font-style:normal;color:var(--pg-ink3)}
.spec-col .s-mono{font-family:var(--mono);font-size:12.5px;color:var(--pg-ink2);margin-top:10px}
.spec-col .s-latin{font-family:var(--sans);font-size:13.5px;color:var(--pg-ink2);margin-top:10px}

/* ══ 走查稿：A 控制台结构，一套 markup 复用 ══ */
.f-public{--sans:"Public Sans","PingFang SC",system-ui,sans-serif;--mono:"Roboto Mono",ui-monospace,Menlo,monospace}
.f-source{--sans:"Source Sans 3","PingFang SC",system-ui,sans-serif;--mono:"IBM Plex Mono",ui-monospace,Menlo,monospace}

.app{width:1180px;height:780px;display:flex;overflow:hidden;background:var(--bg);color:var(--ink);
  border:1px solid var(--frame);font-family:var(--sans)}
.app *{box-sizing:border-box}
.side{width:212px;flex-shrink:0;background:var(--side);padding:16px 12px;display:flex;flex-direction:column;border-right:var(--side-rule)}
.brand{display:flex;align-items:center;gap:10px;padding:2px 6px 20px}
.logo{width:30px;height:30px;background:var(--relay);color:var(--on);font-family:var(--mono);font-size:12px;font-weight:600;display:grid;place-items:center}
.brand b{display:block;font-size:15px;font-weight:600;letter-spacing:-.01em}
.brand em{display:block;font-family:var(--mono);font-size:10px;font-style:normal;letter-spacing:.14em;color:var(--ink3);margin-top:1px}
.grp{display:flex;align-items:center;gap:8px;padding:0 8px 6px;margin-top:8px}
.grp span{font-family:var(--mono);font-size:10px;letter-spacing:.18em;color:var(--ink3)}
.grp i{flex:1;height:1px;background:var(--line);display:block}
.nav{display:flex;align-items:center;gap:10px;height:34px;padding:0 8px;font-size:13.5px;color:var(--ink2);margin-bottom:2px}
.nav.on{background:var(--card);color:var(--ink);font-weight:600;border-left:var(--nav-on-edge)}
.nav .tail{margin-left:auto;font-family:var(--mono);font-size:11px;color:var(--ink3)}
.nav .tail.hi{color:var(--relay-ink);font-weight:500}
.dot{width:6px;height:6px;flex-shrink:0;display:block}
.d-relay{background:var(--relay)} .d-out{background:var(--output)} .d-idle{background:var(--idle)} .d-warn{background:var(--warn)}
.spacer{flex:1}

.main{flex:1;min-width:0;padding:22px 26px;display:flex;flex-direction:column;gap:14px;background:var(--bg)}
.top{display:flex;align-items:flex-end;gap:16px}
.top h1{margin:0;font-size:23px;font-weight:600;letter-spacing:-.02em}
.top p{margin:3px 0 0;font-size:13px;color:var(--ink2)}
.top .acts{margin-left:auto;display:flex;gap:8px}

.card{background:var(--card);border:var(--rule);box-shadow:var(--shadow)}
.card-top{display:flex;align-items:center;gap:10px;padding:13px 18px 0}
.card-top .meta{font-family:var(--mono);font-size:11.5px;color:var(--ink3)}
.badge{display:inline-flex;align-items:center;gap:6px;height:22px;padding:0 9px;font-size:12px;font-weight:600;line-height:1}
.badge i{width:6px;height:6px;display:block}
.b-relay{background:var(--relay-t);color:var(--relay-ink)} .b-relay i{background:var(--relay)}
.b-warn{background:var(--warn-t);color:var(--warn-ink)} .b-warn i{background:var(--warn)}
.b-danger{background:var(--danger-t);color:var(--danger-ink)} .b-danger i{background:var(--danger)}
.b-idle{background:var(--well);color:var(--ink2)} .b-idle i{background:var(--idle)}

.path{display:flex;align-items:center;padding:14px 18px 18px}
.node{background:var(--well);padding:12px 14px;min-width:0;border:1px solid transparent}
.node.a{flex:1.15} .node.b{flex:.9;background:var(--relay-t);border:var(--live-edge)} .node.c{flex:1}
.kick{font-family:var(--mono);font-size:10px;letter-spacing:.16em;color:var(--ink3);display:block}
.node.b .kick{color:var(--relay-ink)}
.big{display:block;font-size:18px;font-weight:600;margin-top:8px;letter-spacing:-.01em}
.node.b .big{color:var(--relay-ink)}
.port{display:block;font-family:var(--mono);font-size:11px;color:var(--ink2);margin-top:5px}
.rows{margin-top:8px;display:flex;flex-direction:column;gap:3px}
.row{display:flex;align-items:center;gap:8px;background:var(--card);padding:5px 9px;font-size:12.5px;border:var(--row-rule)}
.row .nm{flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.row .st{font-size:11.5px}
.st.ok{color:var(--relay-ink)} .st.off{color:var(--ink3)}
.wire{width:52px;height:2px;flex-shrink:0;background-image:repeating-linear-gradient(90deg,var(--relay) 0 7px,transparent 7px 11px)}
.chips{display:flex;gap:4px;margin-top:8px;flex-wrap:wrap}
.chip{width:26px;height:22px;display:grid;place-items:center;background:var(--card);font-family:var(--mono);font-size:10px;color:var(--ink2);border:var(--row-rule)}
.chip.w{width:auto;padding:0 8px}
.chip.an{background:var(--output-t);color:var(--output-ink);border-color:transparent}
.chip.oa{background:var(--input-t);color:var(--input-ink);border-color:transparent}
.foot{display:flex;align-items:center;gap:20px;padding:9px 18px;border-top:1px solid var(--line);background:var(--foot);font-size:12px;color:var(--ink2)}
.foot b{font-family:var(--mono);font-weight:500;color:var(--ink)}
.foot .lk{margin-left:auto;color:var(--relay-ink);font-weight:500}

.kpis{display:grid;grid-template-columns:repeat(4,1fr);gap:10px}
.kpi{background:var(--card);border:var(--rule);padding:11px 13px;border-top:var(--kpi-edge)}
.kpi .lb{display:flex;align-items:center;font-size:12px;color:var(--ink2)}
.kpi .dl{margin-left:auto;font-family:var(--mono);font-size:10.5px;font-weight:500;padding:1px 5px}
.dl.up{background:var(--relay-t);color:var(--relay-ink)} .dl.cost{background:var(--cost-t);color:var(--cost-ink)}
.kpi .vl{font-family:var(--mono);font-size:22px;font-weight:500;letter-spacing:-.02em;margin-top:7px;display:flex;align-items:flex-end;gap:2px}
.kpi .vl em{font-size:13px;font-style:normal;color:var(--ink3);margin-bottom:2px}
.spark{display:flex;align-items:flex-end;gap:1px;height:20px;margin-top:6px}
.spark i{flex:1;display:block;min-height:2px}
.bar{height:6px;background:var(--well);margin-top:11px;display:block}
.bar i{display:block;height:100%}
.k1{border-top-color:var(--cost)} .k2{border-top-color:var(--input)} .k3{border-top-color:var(--cache)} .k4{border-top-color:var(--output)}
.s1 i{background:var(--cost)} .s2 i{background:var(--input)} .s4 i{background:var(--output)}

.chart{background:var(--card);border:var(--rule);padding:13px 16px 12px;flex:1;display:flex;flex-direction:column;min-height:140px}
.chart-hd{display:flex;align-items:center;gap:14px;margin-bottom:10px}
.chart-hd .ti{font-size:13px;font-weight:600}
.legend{display:flex;gap:12px;margin-left:auto}
.legend span{display:flex;align-items:center;gap:5px;font-size:11px;color:var(--ink2)}
.legend i{width:8px;height:8px;display:block}
.plot{flex:1;display:flex;align-items:flex-end;gap:9px;min-height:0;border-bottom:1px solid var(--line)}
.col{flex:1;display:flex;flex-direction:column;justify-content:flex-end;height:100%}
.col i{display:block;width:100%}
.sg-cache{background:var(--cache)} .sg-in{background:var(--input)} .sg-out{background:var(--output)} .sg-cw{background:var(--cache-2)}
.xaxis{display:flex;gap:9px;margin-top:5px}
.xaxis span{flex:1;text-align:center;font-family:var(--mono);font-size:9.5px;color:var(--ink3)}

.atoms{display:flex;align-items:center;gap:9px;flex-wrap:wrap;background:var(--card);border:var(--rule);padding:11px 14px}
.btn{height:30px;padding:0 14px;font-size:13px;font-weight:600;display:inline-flex;align-items:center;gap:6px;border:1px solid transparent}
.btn.pri{background:var(--relay);color:var(--on)}
.btn.sec{background:var(--card);color:var(--ink);border:var(--btn-rule)}
.btn.dgr{background:var(--danger);color:var(--on)}
.btn.gho{background:transparent;color:var(--ink2)}
.inp{height:30px;min-width:150px;background:var(--field);border:var(--inp-rule);padding:0 10px;display:flex;align-items:center;font-family:var(--mono);font-size:12px;color:var(--ink3)}
.inp.foc{background:var(--card);border:1.5px solid var(--input);box-shadow:0 0 0 3px var(--input-t);color:var(--ink)}
.seg{display:flex;background:var(--well);padding:2px;height:30px}
.seg span{padding:0 11px;font-size:12.5px;display:grid;place-items:center;color:var(--ink2)}
.seg span.on{background:var(--card);color:var(--ink);font-weight:600}
.sw-ui{width:34px;height:19px;background:var(--relay);padding:2px;display:flex;justify-content:flex-end}
.sw-ui i{width:15px;height:15px;background:var(--on);display:block}
.sw-ui.off{background:var(--track);justify-content:flex-start}
.sw-ui.off i{background:var(--card)}
.divx{width:1px;height:22px;background:var(--line)}
"""

MOCK = """
  <aside class="side">
    <div class="brand"><span class="logo">CH</span><span><b>CursorHub</b><em>LOCAL RELAY</em></span></div>
    <div class="grp"><span>共用</span><i></i></div>
    <div class="nav on"><i class="dot d-relay"></i>中继<span class="tail hi">ON</span></div>
    <div class="nav"><i class="dot d-out"></i>模型<span class="tail">12</span></div>
    <div class="grp"><span>客户端</span><i></i></div>
    <div class="nav"><i class="dot d-relay"></i>Cursor</div>
    <div class="nav"><i class="dot d-relay"></i>Claude Code</div>
    <div class="nav"><i class="dot d-idle"></i>Codex</div>
    <div class="spacer"></div>
    <div class="nav"><i class="dot d-warn"></i>设置</div>
  </aside>
  <div class="main">
    <div class="top">
      <div><h1>中继</h1><p>本机服务的开关与连通情况</p></div>
      <div class="acts"><span class="btn sec">已识别系统代理</span><span class="btn pri">停止服务</span></div>
    </div>
    <div class="card">
      <div class="card-top"><span class="badge b-relay"><i></i>转发中</span><span class="meta">2 / 3 个客户端已接入</span></div>
      <div class="path">
        <div class="node a">
          <span class="kick">客户端</span>
          <div class="rows">
            <div class="row"><i class="dot d-relay"></i><span class="nm">Cursor</span><span class="st ok">转发中</span></div>
            <div class="row"><i class="dot d-relay"></i><span class="nm">Claude Code</span><span class="st ok">已接管</span></div>
            <div class="row"><i class="dot d-idle"></i><span class="nm">Codex</span><span class="st off">未接管</span></div>
          </div>
        </div>
        <span class="wire"></span>
        <div class="node b"><span class="kick">本地服务</span><b class="big">运行中</b><span class="port">127.0.0.1:18080</span></div>
        <span class="wire"></span>
        <div class="node c">
          <span class="kick">上游渠道</span><b class="big">3 个渠道</b>
          <span class="chips"><i class="chip an">AN</i><i class="chip oa">OA</i><i class="chip">DS</i><i class="chip w">12 模型</i></span>
        </div>
      </div>
      <div class="foot">
        <span>代理 <b>127.0.0.1:18080</b> Cursor</span>
        <span>中继 <b>127.0.0.1:18081</b> Claude / Codex</span>
        <span class="lk">管理客户端 →</span>
      </div>
    </div>
    <div class="kpis">
      <div class="kpi k1"><div class="lb">总成本<span class="dl cost">+12%</span></div><div class="vl">$4.28</div>
        <div class="spark s1">{SP1}</div></div>
      <div class="kpi k2"><div class="lb">输入 tokens</div><div class="vl">1.24<em>M</em></div>
        <div class="spark s2">{SP2}</div></div>
      <div class="kpi k3"><div class="lb">缓存命中<span class="dl up">78%</span></div><div class="vl">892<em>K</em></div>
        <div class="bar"><i style="width:78%;background:var(--cache)"></i></div></div>
      <div class="kpi k4"><div class="lb">输出 tokens</div><div class="vl">86<em>K</em></div>
        <div class="spark s4">{SP4}</div></div>
    </div>
    <div class="chart">
      <div class="chart-hd"><span class="ti">近 7 日 token 构成</span>
        <span class="legend"><span><i class="sg-cache"></i>缓存读</span><span><i class="sg-cw"></i>缓存写</span>
        <span><i class="sg-in"></i>输入</span><span><i class="sg-out"></i>输出</span></span></div>
      <div class="plot">{COLS}</div>
      <div class="xaxis"><span>08-13</span><span>08-14</span><span>08-15</span><span>08-16</span><span>08-17</span><span>08-18</span><span>08-19</span></div>
    </div>
    <div class="atoms">
      <span class="btn pri">保存并生效</span><span class="btn sec">测试连通</span>
      <span class="btn dgr">删除渠道</span><span class="btn gho">取消</span>
      <span class="divx"></span>
      <span class="inp">https://api.example.com/v1</span><span class="inp foc">sk-••••••••••••</span>
      <span class="divx"></span>
      <span class="seg"><span class="on">今天</span><span>近 7 天</span><span>全部</span></span>
      <span class="sw-ui"><i></i></span><span class="sw-ui off"><i></i></span>
      <span class="divx"></span>
      <span class="badge b-warn"><i></i>已旁路</span><span class="badge b-danger"><i></i>测试失败</span>
      <span class="badge b-idle"><i></i>未接管</span>
    </div>
  </div>
"""

def spark(vs):
    return "".join(f'<i style="height:{v}%"></i>' for v in vs)

BARS = [(8, 16, 9, 24), (11, 21, 12, 34), (7, 14, 8, 22), (14, 26, 13, 41),
        (12, 23, 15, 38), (17, 31, 14, 32), (19, 34, 17, 30)]
cols = "".join(
    f'<div class="col"><i class="sg-out" style="height:{o}%"></i><i class="sg-in" style="height:{i}%"></i>'
    f'<i class="sg-cw" style="height:{w}%"></i><i class="sg-cache" style="height:{c}%"></i></div>'
    for o, i, w, c in BARS)

mock = (MOCK
        .replace("{SP1}", spark([28, 41, 33, 52, 44, 38, 61, 49, 57, 72, 64, 80, 71, 95]))
        .replace("{SP2}", spark([44, 38, 52, 47, 62, 55, 50, 68, 60, 80, 72, 66, 84, 95]))
        .replace("{SP4}", spark([52, 58, 46, 64, 55, 48, 71, 63, 58, 76, 67, 83, 74, 66]))
        .replace("{COLS}", cols))

HTML = f"""<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>CursorHub 主题 · A 控制台 × 清新自然配色</title>
<style>
{font_faces()}
{CSS_STATIC}
{theme_css}
</style>
</head>
<body>
<div class="wrap">
  <div class="hd">
    <div class="eyebrow">CursorHub · 方向 A 控制台 · 配色第二轮</div>
    <h1>清新自然配色 · 三组候选</h1>
    <p class="sub">A 的结构一个字没改：<b>零阴影 · 1px 发丝线 · radius 全归零 · 8 个语义角色色</b>。
    这轮只把彩色从上一版的「深饱和油墨」换成中调自然色，另附一个字体对照。三组共用同一套中性面，
    确保你比较的是颜色本身。</p>
  </div>

  <div class="blk">
    <h3><span class="n">01</span>怎么调的</h3>
    <ul class="tight">
      <li><b>基色下沉、明度上抬。</b>上一版 relay 是 <code>#157F3C</code>（近墨绿），这版是 <code>#3F9A63</code>（叶绿）。八个角色统一往中调走，去掉「油墨感」。</li>
      <li><b>中性面调暖。</b>canvas <code>#F7F7F3</code>、ink <code>#1D211C</code>（带一点绿的炭黑，不是纯黑），底子先自然了颜色才自然。</li>
      <li><b>-ink / -tint 是算出来的，不是调出来的。</b><code>build_palette.py</code> 沿基色相搜索到 4.5:1 才停手，对齐最苛刻场景（徽标 = tint 底 + ink 字）。</li>
      <li><b>实测最低对比度 4.60:1</b>，48 个文字色全部过 AA。基色 ≥3:1 的检查也跑了 —— 草木与青瓷全清，晨光有 7 个不过。</li>
      <li><b>渐变仍然零。</b>所有色块实心，唯一的 <code>repeating-linear-gradient</code> 是信号路径的硬边虚线，无色彩过渡。</li>
    </ul>
  </div>
{"".join(palette_sections)}
{SPECIMEN}

  <div class="blk" style="margin-top:56px;border-top:3px solid var(--pg-ink)">
    <h3><span class="n">02</span>要你定的</h3>
    <ul class="tight">
      <li><b>配色</b>：草木 / 青瓷 / 晨光，或指个方向我再调（比如「草木但绿再淡一点」）。</li>
      <li><b>字体</b>：留 Public Sans + Roboto Mono，还是换 Source Sans 3 + IBM Plex Mono。</li>
    </ul>
    <p style="font-size:13px;color:var(--pg-ink3);margin-top:14px">
      定下来我改：<code>frontend/src/style/global.css</code> 的 token 块、<code>tailwind.config.cjs</code> 的
      <code>borderRadius</code> 与 <code>colors</code>、清掉柔和阴影（换 1px 线）。稿里的 hex 即最终 token 值。
    </p>
  </div>
</div>
<script>
const MOCK = {json.dumps(mock)};
document.querySelectorAll("[data-mock]").forEach((el) => {{ el.innerHTML = MOCK; }});
</script>
</body>
</html>
"""

out = pathlib.Path("CursorHub 主题 · A 控制台 × 清新自然配色.html")
out.write_text(HTML, encoding="utf-8")
print(f"写出 {out} · {len(HTML) // 1024} KB")
