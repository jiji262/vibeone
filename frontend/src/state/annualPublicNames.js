// 年度回顾会发给别人看,模型名只显示公开的。价格表只收 Anthropic 与 OpenAI,用 DeepSeek、GLM、Kimi、
// Qwen 的人会只剩一行「其他模型」,所以再认一次名字本身:拆开后每一段都是公开模型名里常见的词或短版本号才算。
// 有一段不认识(内部代号、客户名、渠道名)就不算,因此能显示出来的只有下面这些词和短数字。

const words = (text) => new Set(text.trim().split(/\s+/));

const FAMILIES = words(`
  claude gpt chatgpt codex o gemini gemma grok deepseek qwen qwq glm kimi moonshot minimax doubao seed hunyuan hy
  ernie mimo step baichuan yi llama mistral mixtral ministral codestral devstral magistral command sonar
`);
const SUFFIXES = words(`
  opus sonnet haiku fable mythos instant sol terra luna astra helium neon argon carbon hydrogen maverick scout nemo
  mini nano small medium large lite air airx flash flashx fast turbo plus pro prime max ultra spark lightning highspeed ultraspeed
  high low xhigh long chat code coder coding for instruct it base oss cyber reasoner reasoning non thinking distill
  vision vl omni image audio search deep research multi agent auto review exp beta preview latest next speciale terminus
  versatile cloud free r a
`);
// 数字只认版本号(5.6、4o、3p1)、参数量(235b、8x7b)、日期(0324、2508、250615)和两个上下文长度,别的可能是电话、端口、编号。
// 恰好写得成日期的数字分不出来:gpt-5-0324 里的 0324 也可能是谁的生日。
const SHORT = "\\d{1,2}(?:[.p]\\d{1,2})?";
const MONTH = "(?:0[1-9]|1[0-2])";
const DATE = `20\\d{2}|2\\d${MONTH}|(?:2\\d)?${MONTH}(?:0[1-9]|[12]\\d|3[01])`;
const NUMBER = new RegExp(`^(?:[a-z]?${SHORT}[a-z]?|\\d{3}[a-z]|\\d{1,2}x\\d{1,3}b|00\\d|${DATE}|8192|32768)$`);
const FAMILY = new RegExp(`^([a-z]+)(?:${SHORT}[a-z]?)?$`);
// 连着三段短数字像内网地址,冒号后面的纯数字像端口。
const ADDRESS = /(?:[-_:]\d{1,2}){3}(?![\w.])|:\d+(?![\w.])/;

const isFamily = (part) => FAMILIES.has(FAMILY.exec(part)?.[1]);

// isPublicModelName 只接受小写、不带路径前缀的名字。
export function isPublicModelName(name) {
  const [head, ...rest] = name.split(/[-_:]/);
  return isFamily(head) && !ADDRESS.test(name) && rest.every((part) => SUFFIXES.has(part) || NUMBER.test(part) || isFamily(part));
}
