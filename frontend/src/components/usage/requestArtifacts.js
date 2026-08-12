const EVIDENCE_STAGES = [
  ["client_request", "客户端请求"], ["upstream_request", "上游请求"],
  ["upstream_response", "上游响应"], ["client_response", "客户端响应"],
];
const EVIDENCE_FIELDS = [
  ["headers", ["header"]], ["auth", ["auth", "authorization"]], ["body", ["body"]],
  ["sse", ["sse", "stream"]], ["ws", ["websocket", "ws"]],
];
export const ARTIFACT_PAGE_BYTES = 256 << 10;

function validID(id) {
  return typeof id === "string" && id.trim() !== "";
}

function bytes(value) {
  if (value instanceof Uint8Array) return value;
  if (Array.isArray(value)) return Uint8Array.from(value);
  return null;
}

function base64Bytes(value) {
  const compact = value.trim().replace(/\s/g, "").replace(/-/g, "+").replace(/_/g, "/");
  if (!/^[A-Za-z0-9+/]*={0,2}$/.test(compact)) return new TextEncoder().encode(value);
  try {
    const decoded = atob(compact.padEnd(Math.ceil(compact.length / 4) * 4, "="));
    return Uint8Array.from(decoded, (char) => char.charCodeAt(0));
  } catch {
    return new TextEncoder().encode(value);
  }
}

function observationStage(kind) {
  const value = String(kind || "").toLowerCase();
  const side = value.includes("upstream") ? "upstream" : value.includes("client") || value.includes("downstream") ? "client" : "";
  const direction = value.includes("request") ? "request" : value.includes("response") ? "response" : "";
  return side && direction ? `${side}_${direction}` : "";
}

function fieldState(stage, keywords, observations) {
  return observations.some((item) => observationStage(item.kind) === stage && keywords.some((word) => String(item.kind || "").toLowerCase().includes(word)))
    ? "captured" : "unknown";
}

export function artifactText(content) {
  return new TextDecoder().decode(artifactBytes(content));
}

export function artifactBytes(content) {
  return bytes(content) || (typeof content === "string" ? base64Bytes(content) : new Uint8Array());
}

export function artifactEvidenceStages(detail, artifactID) {
  const observations = (detail?.observations || []).filter((item) => item.artifactId === artifactID);
  return EVIDENCE_STAGES.map(([key, label]) => ({
    key,
    label,
    fields: Object.fromEntries(EVIDENCE_FIELDS.map(([field, words]) => [field, fieldState(key, words, observations)])),
  }));
}

export function createArtifactLoader(loadArtifact, pageBytes = ARTIFACT_PAGE_BYTES) {
	const cache = new Map();
	if (!Number.isSafeInteger(pageBytes) || pageBytes < 1) throw new TypeError("artifact page size must be positive");

	function query(id, offset) {
		return { id, offset, limit: pageBytes };
	}

	async function open(id) {
    if (!validID(id)) return null;
    const key = id.trim();
    if (!cache.has(key)) {
      cache.clear();
		const pending = Promise.resolve(loadArtifact(query(key, 0))).catch((error) => {
        cache.delete(key);
        throw error;
      });
      cache.set(key, pending);
    }
		return cache.get(key);
	}

	async function download(id, options = {}) {
		if (!validID(id)) return null;
		const key = id.trim();
		const parts = [];
		let offset = 0;
		let total = null;
		let metadata = null;
		for (;;) {
			throwIfAborted(options.signal);
			const page = await loadPage(loadArtifact, query(key, offset), options.signal);
			throwIfAborted(options.signal);
			const bytes = validatePage(page, key, offset, total);
			total = page.totalBytes;
			metadata ||= page.artifact;
			parts.push(bytes);
			offset += bytes.length;
			options.onProgress?.(offset, total);
			if (!page.truncated) {
				if (offset !== total) throw new Error("artifact page total mismatch");
				return { ...page, artifact: metadata, parts, offset: 0, totalBytes: total, truncated: false };
			}
		}
	}

	return {
		open,
		download,
    peek: (id) => (validID(id) ? cache.get(id.trim()) : undefined),
    clear: (id) => { if (validID(id)) cache.delete(id.trim()); },
    clearAll: () => cache.clear(),
  };
}

function validatePage(page, id, offset, expectedTotal) {
	if (!page || page.offset !== offset || !Number.isSafeInteger(page.totalBytes) || page.totalBytes < offset) throw new Error("artifact page offset or total mismatch");
	if (expectedTotal !== null && page.totalBytes !== expectedTotal) throw new Error("artifact page total changed");
	if (page.artifact?.id && page.artifact.id !== id) throw new Error("artifact page identity mismatch");
	const content = artifactBytes(page.content);
	if (offset + content.length > page.totalBytes || (page.truncated && !content.length)) throw new Error("artifact page content mismatch");
	return content;
}

function throwIfAborted(signal) {
	if (!signal?.aborted) return;
	const error = new Error("Artifact download aborted");
	error.name = "AbortError";
	throw error;
}

async function loadPage(loadArtifact, pageQuery, signal) {
	throwIfAborted(signal);
	const pending = loadArtifact(pageQuery);
	const cancel = () => pending?.cancel?.();
	signal?.addEventListener("abort", cancel, { once: true });
	try {
		return await pending;
	} finally {
		signal?.removeEventListener("abort", cancel);
	}
}

export function artifactIDs(detail) {
  const seen = new Set();
  return (detail?.artifacts || []).flatMap((artifact) => {
    const id = typeof artifact?.id === "string" ? artifact.id.trim() : "";
    if (!id || seen.has(id)) return [];
    seen.add(id);
    return [id];
  });
}
