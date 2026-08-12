export function readySettings() {
  return {
    sources: {
      claudeCode: { enabled: true, autoRoots: ["/detected/claude"], roots: ["/history/claude"] },
      codex: { enabled: true, autoRoots: ["/detected/codex"], roots: ["/history/codex"] },
    },
    otelEnabled: true,
    scanIntervalMinutes: 30,
    backfillDays: 90,
    pricing: {
      catalogVersion: "2026-08-09",
      effectiveAt: "2026-08-09T00:00:00Z",
      officialModels: [
        { provider: "anthropic", model: "claude-opus", billingSurface: "messages", region: "global", tier: "standard", value: "anthropic:messages:global:standard:claude-opus" },
        { provider: "anthropic", model: "claude-opus", billingSurface: "messages", region: "global", tier: "priority", value: "anthropic:messages:global:priority:claude-opus" },
      ],
      currentPrices: [{ provider: "anthropic", model: "claude-opus", effectiveAt: "2026-08-09T00:00:00Z", sourceUrl: "https://platform.claude.com/pricing", rates: { input: "3", cacheRead: "0.3", cacheWrite: "3.75", cacheWrite5m: "3.75", cacheWrite1h: "6", output: "15" } }],
      modelAliases: { legacy: "claude-opus" },
      unknownModels: [{ model: "future-model" }],
    },
  };
}
