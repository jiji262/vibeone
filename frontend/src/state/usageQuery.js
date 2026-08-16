const RANGE_DAYS = { "24h": 1, "7d": 7, "30d": 30, "90d": 90 };
const RANGE_VALUES = new Set(["today", ...Object.keys(RANGE_DAYS), "custom"]);
const FILTER_KEYS = ["tools", "models", "projects", "terminals", "captureLevels", "provenanceSources", "devices"];
const PRICING_MODES = new Set(["snapshot", "current"]);

function systemTimezone() {
  return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
}

function validTimezone(value) {
  try {
    new Intl.DateTimeFormat("en-US", { timeZone: value }).format();
    return value;
  } catch {
    return systemTimezone();
  }
}

function uniqueText(values) {
  const list = Array.isArray(values) ? values : values == null ? [] : [values];
  return [...new Set(list.filter((value) => typeof value === "string").map((value) => value.trim()).filter(Boolean))];
}

function utcISOString(value) {
  if (typeof value !== "string" || !value.trim()) return "";
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? "" : date.toISOString();
}

function localParts(now, timezone) {
  const parts = new Intl.DateTimeFormat("en-US", {
    timeZone: timezone, hourCycle: "h23", year: "numeric", month: "2-digit", day: "2-digit",
    hour: "2-digit", minute: "2-digit", second: "2-digit",
  }).formatToParts(now);
  return Object.fromEntries(parts.filter(({ type }) => type !== "literal").map(({ type, value }) => [type, Number(value)]));
}

function dateKey(parts) {
  return Date.UTC(parts.year, parts.month - 1, parts.day);
}

function firstInstantForLocalDate(parts, timezone, now) {
  const target = dateKey(parts);
  let low = now.getTime() - 48 * 60 * 60 * 1000;
  let high = now.getTime();
  while (low < high) {
    const middle = low + Math.floor((high - low) / 2);
    if (dateKey(localParts(new Date(middle), timezone)) >= target) high = middle;
    else low = middle + 1;
  }
  return new Date(low).toISOString();
}

function calculatedBounds(range, timezone, now) {
  const toUTC = now.toISOString();
  if (range === "today") return { fromUTC: firstInstantForLocalDate(localParts(now, timezone), timezone, now), toUTC };
  const days = RANGE_DAYS[range];
  return days ? { fromUTC: new Date(now.getTime() - days * 86400000).toISOString(), toUTC } : { fromUTC: "", toUTC: "" };
}

function routeValue(value) {
  if (Array.isArray(value)) return value;
  return typeof value === "string" ? value.split(",") : [];
}

function validCustomBounds(fromUTC, toUTC) {
  return fromUTC && toUTC && new Date(fromUTC).getTime() < new Date(toUTC).getTime();
}

export function normalizeUsageQuery(source = {}) {
  const input = source && typeof source === "object" ? source : {};
  let range = RANGE_VALUES.has(input.range) ? input.range : "7d";
  const timezone = validTimezone(String(input.timezone || systemTimezone()));
  const pricingMode = PRICING_MODES.has(input.pricingMode) ? input.pricingMode : "snapshot";
  const fromUTC = utcISOString(input.fromUTC);
  const toUTC = utcISOString(input.toUTC);
  if (range === "custom" && !validCustomBounds(fromUTC, toUTC)) range = "7d";
  const query = { range, timezone, pricingMode };
  for (const key of FILTER_KEYS) query[key] = uniqueText(routeValue(input[key]));
  return range === "custom" ? { ...query, fromUTC, toUTC } : query;
}

export function defaultUsageQuery(_now = new Date(), timezone = systemTimezone()) {
  return normalizeUsageQuery({ range: "7d", timezone });
}

export function rangeBounds(query, now = new Date()) {
  const normalized = normalizeUsageQuery(query);
  if (normalized.range === "custom") return { fromUTC: normalized.fromUTC, toUTC: normalized.toUTC };
  return calculatedBounds(normalized.range, normalized.timezone, now);
}

export function toUsageParams(query, now = new Date()) {
  const normalized = normalizeUsageQuery(query);
  return { ...normalized, ...rangeBounds(normalized, now) };
}

export function queryToRoute(query) {
  const normalized = normalizeUsageQuery(query);
  const route = { range: normalized.range, timezone: normalized.timezone, pricingMode: normalized.pricingMode };
  if (normalized.range === "custom") Object.assign(route, { fromUTC: normalized.fromUTC, toUTC: normalized.toUTC });
  for (const key of FILTER_KEYS) if (normalized[key].length) route[key] = normalized[key];
  return route;
}

export function queryFromRoute(routeQuery = {}) {
  return normalizeUsageQuery(routeQuery);
}

export function deleteScope(identities) {
  return { identities: uniqueText(identities) };
}

// customBoundsFromDates 把本地日期(YYYY-MM-DD)转成 [起日 00:00, 迄日次日 00:00)
// 的 UTC ISO 界——迄日按「包含当天」理解,与 vibecafe 的自定义范围语义一致。
export function customBoundsFromDates(fromDate, toDate) {
  const pattern = /^\d{4}-\d{2}-\d{2}$/;
  if (!pattern.test(fromDate || "") || !pattern.test(toDate || "")) return null;
  const from = new Date(`${fromDate}T00:00:00`);
  const to = new Date(`${toDate}T00:00:00`);
  if (Number.isNaN(from.getTime()) || Number.isNaN(to.getTime())) return null;
  to.setDate(to.getDate() + 1);
  if (!(from.getTime() < to.getTime())) return null;
  return { fromUTC: from.toISOString(), toUTC: to.toISOString() };
}

// datesFromCustomBounds 反向:把 UTC 界转回本地日期对,用于回填选择器。
export function datesFromCustomBounds(fromUTC, toUTC) {
  const from = new Date(fromUTC || "");
  const to = new Date(toUTC || "");
  if (Number.isNaN(from.getTime()) || Number.isNaN(to.getTime())) return null;
  to.setDate(to.getDate() - 1);
  const key = (date) =>
    `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, "0")}-${String(date.getDate()).padStart(2, "0")}`;
  return { fromDate: key(from), toDate: key(to) };
}
