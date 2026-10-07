// Provider 预设目录：前 58 条源自 EasyAIConfig provider-catalog（纯静态数据搬运），只追加、不改既有条目。
// 国内厂商的 Anthropic 协议地址与 keyURL 逐家对照官方文档补充（2026-10-07），核实不了的不收。
// baseURL 中的 {resource}/{host}/{workspace}/{account_id}/{WorkspaceId} 是厂商分配的占位符，
// 选中此类预设后必须提示用户替换再保存。region: global（国际）/ cn（国内）/ relay（中转）。
// 可选字段：keyURL 是厂商官方的 API Key 管理页（不带任何返利 / 邀请 / 追踪参数）；keyPlaceholder 是 Key 输入框占位；
// noModelList 表示官方文档确认该地址不提供 /v1/models，只能手工添加模型。
export const PROVIDER_PRESETS = [
  { id: "openai", name: "OpenAI", type: "openai", baseURL: "https://api.openai.com/v1", region: "global", keyURL: "https://platform.openai.com/api-keys" },
  { id: "anthropic", name: "Anthropic", type: "anthropic", baseURL: "https://api.anthropic.com", region: "global", keyURL: "https://platform.claude.com/settings/keys", keyPlaceholder: "sk-ant-..." },
  { id: "google-gemini", name: "Google Gemini (OpenAI-compatible)", type: "openai", baseURL: "https://generativelanguage.googleapis.com/v1beta/openai", region: "global" },
  { id: "azure-openai", name: "Azure OpenAI", type: "openai", baseURL: "https://{resource}.openai.azure.com/openai/v1", region: "global" },
  { id: "azure-ai-foundry", name: "Azure AI Foundry", type: "openai", baseURL: "https://{resource}.services.ai.azure.com/models", region: "global" },
  { id: "openrouter", name: "OpenRouter", type: "openai", baseURL: "https://openrouter.ai/api/v1", region: "global" },
  { id: "groq", name: "Groq", type: "openai", baseURL: "https://api.groq.com/openai/v1", region: "global" },
  { id: "together", name: "Together AI", type: "openai", baseURL: "https://api.together.xyz/v1", region: "global" },
  { id: "fireworks", name: "Fireworks AI", type: "openai", baseURL: "https://api.fireworks.ai/inference/v1", region: "global" },
  { id: "mistral", name: "Mistral AI", type: "openai", baseURL: "https://api.mistral.ai/v1", region: "global" },
  { id: "cohere", name: "Cohere", type: "openai", baseURL: "https://api.cohere.com/compatibility/v1", region: "global" },
  { id: "perplexity", name: "Perplexity", type: "openai", baseURL: "https://api.perplexity.ai", region: "global" },
  { id: "xai", name: "xAI", type: "openai", baseURL: "https://api.x.ai/v1", region: "global" },
  { id: "deepseek", name: "DeepSeek", type: "openai", baseURL: "https://api.deepseek.com/v1", region: "cn", keyURL: "https://platform.deepseek.com/api_keys" },
  { id: "siliconflow", name: "SiliconFlow", type: "openai", baseURL: "https://api.siliconflow.cn/v1", region: "cn" },
  { id: "zhipu", name: "Zhipu GLM", type: "openai", baseURL: "https://open.bigmodel.cn/api/paas/v4", region: "cn", keyURL: "https://bigmodel.cn/usercenter/proj-mgmt/apikeys" },
  { id: "moonshot", name: "Moonshot Kimi", type: "openai", baseURL: "https://api.moonshot.cn/v1", region: "cn", keyURL: "https://platform.kimi.com/console/api-keys" },
  { id: "volcengine-ark", name: "Volcengine Ark", type: "openai", baseURL: "https://ark.cn-beijing.volces.com/api/v3", region: "cn" },
  { id: "dashscope", name: "Alibaba DashScope", type: "openai", baseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1", region: "cn", keyURL: "https://bailian.console.aliyun.com/cn-beijing/model/settings/api-key" },
  { id: "tencent-hunyuan", name: "Tencent Hunyuan", type: "openai", baseURL: "https://api.hunyuan.cloud.tencent.com/v1", region: "cn" },
  { id: "baidu-qianfan", name: "Baidu Qianfan", type: "openai", baseURL: "https://qianfan.baidubce.com/v2", region: "cn" },
  { id: "baichuan", name: "Baichuan", type: "openai", baseURL: "https://api.baichuan-ai.com/v1", region: "cn" },
  { id: "yi", name: "01.AI Yi", type: "openai", baseURL: "https://api.lingyiwanwu.com/v1", region: "cn" },
  { id: "minimax", name: "MiniMax", type: "openai", baseURL: "https://api.minimax.chat/v1", region: "cn" },
  { id: "stepfun", name: "StepFun", type: "openai", baseURL: "https://api.stepfun.com/v1", region: "cn" },
  { id: "sensenova", name: "SenseNova", type: "openai", baseURL: "https://api.sensenova.cn/compatible-mode/v1", region: "cn" },
  { id: "modelscope", name: "ModelScope", type: "openai", baseURL: "https://api-inference.modelscope.cn/v1", region: "cn" },
  { id: "infiniai", name: "InfiniAI", type: "openai", baseURL: "https://cloud.infini-ai.com/maas/v1", region: "cn" },
  { id: "deepseek-anthropic", name: "DeepSeek (Anthropic)", type: "anthropic", baseURL: "https://api.deepseek.com/anthropic", region: "cn", keyURL: "https://platform.deepseek.com/api_keys" },
  { id: "zhipu-anthropic", name: "Zhipu GLM (Anthropic)", type: "anthropic", baseURL: "https://open.bigmodel.cn/api/anthropic", region: "cn", keyURL: "https://bigmodel.cn/usercenter/proj-mgmt/apikeys" },
  { id: "moonshot-anthropic", name: "Moonshot Kimi (Anthropic)", type: "anthropic", baseURL: "https://api.moonshot.cn/anthropic", region: "cn", keyURL: "https://platform.kimi.com/console/api-keys", noModelList: true },
  { id: "minimax-anthropic", name: "MiniMax (Anthropic)", type: "anthropic", baseURL: "https://api.minimax.cn/anthropic", region: "cn", keyURL: "https://platform.minimax.cn/user-center/basic-information/interface-key" },
  { id: "dashscope-anthropic", name: "Alibaba DashScope (Anthropic)", type: "anthropic", baseURL: "https://{WorkspaceId}.cn-beijing.maas.aliyuncs.com/apps/anthropic", region: "cn", keyURL: "https://bailian.console.aliyun.com/cn-beijing/model/settings/api-key", noModelList: true },
  { id: "aihubmix-openai", name: "AiHubMix (OpenAI)", type: "openai", baseURL: "https://aihubmix.com/v1", region: "relay" },
  { id: "aihubmix-anthropic", name: "AiHubMix (Anthropic)", type: "anthropic", baseURL: "https://aihubmix.com/v1", region: "relay" },
  { id: "newapi-openai", name: "New API (OpenAI)", type: "openai", baseURL: "https://{host}/v1", region: "relay" },
  { id: "newapi-anthropic", name: "New API (Anthropic)", type: "anthropic", baseURL: "https://{host}/v1", region: "relay" },
  { id: "one-api", name: "One API", type: "openai", baseURL: "https://{host}/v1", region: "relay" },
  { id: "litellm-openai", name: "LiteLLM Proxy (OpenAI)", type: "openai", baseURL: "https://{host}/v1", region: "relay" },
  { id: "litellm-anthropic", name: "LiteLLM Proxy (Anthropic)", type: "anthropic", baseURL: "https://{host}/v1", region: "relay" },
  { id: "portkey-openai", name: "Portkey (OpenAI)", type: "openai", baseURL: "https://api.portkey.ai/v1", region: "relay" },
  { id: "portkey-anthropic", name: "Portkey (Anthropic)", type: "anthropic", baseURL: "https://api.portkey.ai/v1", region: "relay" },
  { id: "helicone-openai", name: "Helicone AI Gateway (OpenAI)", type: "openai", baseURL: "https://oai.helicone.ai/v1", region: "relay" },
  { id: "helicone-anthropic", name: "Helicone AI Gateway (Anthropic)", type: "anthropic", baseURL: "https://oai.helicone.ai/v1", region: "relay" },
  { id: "requesty", name: "Requesty", type: "openai", baseURL: "https://router.requesty.ai/v1", region: "relay" },
  { id: "novita", name: "Novita AI", type: "openai", baseURL: "https://api.novita.ai/v3/openai", region: "global" },
  { id: "lepton", name: "Lepton AI", type: "openai", baseURL: "https://{workspace}.lepton.run/api/v1", region: "global" },
  { id: "replicate", name: "Replicate", type: "openai", baseURL: "https://api.replicate.com/v1", region: "global" },
  { id: "huggingface", name: "Hugging Face Inference", type: "openai", baseURL: "https://router.huggingface.co/v1", region: "global" },
  { id: "cerebras", name: "Cerebras", type: "openai", baseURL: "https://api.cerebras.ai/v1", region: "global" },
  { id: "sambanova", name: "SambaNova Cloud", type: "openai", baseURL: "https://api.sambanova.ai/v1", region: "global" },
  { id: "nebius", name: "Nebius AI Studio", type: "openai", baseURL: "https://api.studio.nebius.ai/v1", region: "global" },
  { id: "lambda", name: "Lambda Cloud", type: "openai", baseURL: "https://api.lambda.ai/v1", region: "global" },
  { id: "nvidia-nim", name: "NVIDIA NIM", type: "openai", baseURL: "https://integrate.api.nvidia.com/v1", region: "global" },
  { id: "friendli", name: "FriendliAI", type: "openai", baseURL: "https://api.friendli.ai/serverless/v1", region: "global" },
  { id: "deepinfra", name: "DeepInfra", type: "openai", baseURL: "https://api.deepinfra.com/v1/openai", region: "global" },
  { id: "anyscale", name: "Anyscale Endpoints", type: "openai", baseURL: "https://api.endpoints.anyscale.com/v1", region: "global" },
  { id: "hyperbolic", name: "Hyperbolic", type: "openai", baseURL: "https://api.hyperbolic.xyz/v1", region: "global" },
  { id: "parasail", name: "Parasail", type: "openai", baseURL: "https://api.parasail.io/v1", region: "global" },
  { id: "crusoe", name: "Crusoe Cloud", type: "openai", baseURL: "https://api.crusoe.ai/v1", region: "global" },
  { id: "github-models", name: "GitHub Models", type: "openai", baseURL: "https://models.github.ai/inference", region: "global" },
  { id: "vercel-ai-gateway", name: "Vercel AI Gateway", type: "openai", baseURL: "https://ai-gateway.vercel.sh/v1", region: "relay" },
  { id: "cloudflare-workers-ai", name: "Cloudflare Workers AI", type: "openai", baseURL: "https://api.cloudflare.com/client/v4/accounts/{account_id}/ai/v1", region: "global" },
];

function normalizeURLKey(value) {
  return String(value || "").trim().replace(/\/+$/, "").toLowerCase();
}

// findPresetByBaseURL 按 BaseURL 反查预设（服务收录流程的命名预填）。
// 传 type 时优先取同类型那条（同一地址有 OpenAI / Anthropic 两条时才有区别）；没有同类型再退回按地址取第一条。
export function findPresetByBaseURL(baseURL, type = "") {
  const key = normalizeURLKey(baseURL);
  if (!key) return null;
  const matches = PROVIDER_PRESETS.filter((preset) => normalizeURLKey(preset.baseURL) === key);
  return matches.find((preset) => preset.type === type) ?? matches[0] ?? null;
}

// presetHasPlaceholder 判断预设 baseURL 是否含厂商占位符（需要用户手工替换）。
export function presetHasPlaceholder(preset) {
  return Boolean(preset && preset.baseURL.includes("{"));
}

const URL_PLACEHOLDER_PATTERN = /\{[^{}]*\}/;

// findURLPlaceholder 返回地址里第一个 {xxx} 占位符，没有返回空串。
// 后端 url.Parse 只拒绝 host 里的花括号，path 里的会被放行后原样打到上游，所以保存前要在前端拦下。
export function findURLPlaceholder(value) {
  return String(value || "").match(URL_PLACEHOLDER_PATTERN)?.[0] ?? "";
}

export const DEFAULT_KEY_PLACEHOLDER = "sk-...";

// presetKeyPlaceholder 给 Key 输入框的占位：预设有专属写法就用它，否则保持原来的 sk-...。
// 传 type 时只在预设协议与之一致时用专属写法（选完预设又手动切协议，就退回 sk-...）。
export function presetKeyPlaceholder(preset, type = "") {
  if (type && preset?.type !== type) return DEFAULT_KEY_PLACEHOLDER;
  return preset?.keyPlaceholder || DEFAULT_KEY_PLACEHOLDER;
}
