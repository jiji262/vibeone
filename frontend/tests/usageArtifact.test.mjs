import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { artifactBytes, artifactEvidenceStages, artifactText, createArtifactLoader } from "../src/components/usage/requestArtifacts.js";

test("raw 标签激活前不读取 artifact，且同 ID 只读取一次", async () => {
	let calls = 0;
	const load = createArtifactLoader(async (query) => {
		calls += 1;
		assert.deepEqual(query, { id: "a1", offset: 0, limit: 262144 });
		return { content: "secret", offset: 0, totalBytes: 6 };
	});

  assert.equal(calls, 0);
  await load.open("a1");
  await load.open("a1");
  assert.equal(calls, 1);
});

test("同一 artifact 的并发打开复用进行中的读取", async () => {
  let resolve;
  let calls = 0;
	const load = createArtifactLoader(() => {
    calls += 1;
    return new Promise((done) => { resolve = done; });
  });

  const first = load.open("a1");
  const second = load.open("a1");
  assert.equal(calls, 1);
  resolve({ content: "secret" });
  assert.equal((await first).content, "secret");
  assert.equal((await second).content, "secret");
});

test("raw 只按用户选中的 artifact ID 读取，而不是逻辑请求 ID", async () => {
  const { artifactIDs } = await import("../src/components/usage/requestArtifacts.js");
  const detail = { summary: { request: { id: "r1" } }, artifacts: [{ id: "a1" }, { id: "a2" }] };
	const calls = [];
	const load = createArtifactLoader(async (query) => { calls.push(query); return { content: query.id, offset: query.offset, totalBytes: 2 }; });

  assert.deepEqual(artifactIDs(detail), ["a1", "a2"]);
  assert.deepEqual(calls, []);
  await load.open(artifactIDs(detail)[0]);
	assert.deepEqual(calls, [{ id: "a1", offset: 0, limit: 262144 }]);
});

test("下载按页拼回 2MiB artifact 的精确 bytes，并报告进度", async () => {
	const content = Uint8Array.from({ length: (2 << 20) + 19 }, (_, index) => index % 251);
	const calls = [];
	const progress = [];
	const load = createArtifactLoader(async ({ id, offset, limit }) => {
		calls.push({ id, offset, limit });
		const page = content.slice(offset, offset + limit);
		return { artifact: { id }, content: page, offset, totalBytes: content.length, truncated: offset + page.length < content.length };
	}, 64 << 10);
	const preview = await load.open("a1");
	assert.equal(artifactBytes(preview.content).length, 64 << 10);
	const complete = await load.download("a1", { onProgress: (current, total) => progress.push([current, total]) });
	assert.deepEqual([...new Uint8Array(await new Blob(complete.parts).arrayBuffer())], [...content]);
	assert.equal(complete.truncated, false);
	assert.deepEqual(calls[0], { id: "a1", offset: 0, limit: 64 << 10 });
	assert.equal(calls.filter(({ offset }) => offset === 0).length, 2);
	assert.deepEqual(progress.at(-1), [content.length, content.length]);
});

test("下载检测分页元数据漂移，并在取消后停止下一页", async () => {
	let calls = 0;
	const load = createArtifactLoader(async ({ offset }) => {
		calls += 1;
		return { content: Uint8Array.of(1), offset: offset + 1, totalBytes: 2, truncated: true };
	}, 1);
	await assert.rejects(() => load.download("a1"), /offset/);
	const controller = new AbortController();
	controller.abort();
	await assert.rejects(() => load.download("a1", { signal: controller.signal }), /Abort/);
	assert.equal(calls, 1);
});

test("取消会中断进行中的可取消 Wails artifact 请求", async () => {
	let cancelCalls = 0;
	let rejectPage;
	const load = createArtifactLoader(() => {
		const pending = new Promise((_, reject) => { rejectPage = reject; });
		pending.cancel = () => {
			cancelCalls += 1;
			const error = new Error("cancelled");
			error.name = "AbortError";
			rejectPage(error);
		};
		return pending;
	});
	const controller = new AbortController();
	const downloading = load.download("a1", { signal: controller.signal });
	controller.abort();
	await assert.rejects(() => downloading, { name: "AbortError" });
	assert.equal(cancelCalls, 1);
});


test("真实 Wails ArtifactContent 的 base64 内容保留 bytes、文本与截断元数据", () => {
  const artifact = { content: "aGVsbG8g4piD", offset: 1024, totalBytes: 4096, truncated: true };
  assert.deepEqual([...artifactBytes(artifact.content)], [...new TextEncoder().encode("hello ☃")]);
  assert.equal(artifactText(artifact.content), "hello ☃");
  assert.deepEqual({ offset: artifact.offset, totalBytes: artifact.totalBytes, truncated: artifact.truncated }, {
    offset: 1024, totalBytes: 4096, truncated: true,
  });
});

test("证据阶段按关联 observation 判断，未知不冒充未捕获", () => {
  const detail = {
    artifacts: [{ id: "a1", filename: "upstream_body.json" }],
    observations: [
      { artifactId: "a1", kind: "relay_client_request_headers" },
      { artifactId: "a1", kind: "relay_upstream_response_sse" },
    ],
  };
  const stages = artifactEvidenceStages(detail, "a1");
  const clientRequest = stages.find((stage) => stage.key === "client_request");
  const upstreamResponse = stages.find((stage) => stage.key === "upstream_response");
  assert.equal(clientRequest.fields.headers, "captured");
  assert.equal(clientRequest.fields.body, "unknown");
  assert.equal(upstreamResponse.fields.sse, "captured");
  assert.equal(upstreamResponse.fields.ws, "unknown");
});

test("详情源码仅在原始数据标签激活时挂载 Raw 组件", async () => {
  const source = await readFile(new URL("../src/views/UsageRequestDetail.vue", import.meta.url), "utf8");
  assert.match(source, /<RequestRaw v-else-if="activeTab === 'raw'"/);
  assert.doesNotMatch(source, /<RequestRaw v-if="detail"/);
});

test("Raw 源码展示分段范围与截断状态，且只用 observation 映射证据阶段", async () => {
  const source = await readFile(new URL("../src/components/usage/RequestRaw.vue", import.meta.url), "utf8");
  assert.match(source, /artifactEvidenceStages/);
  assert.match(source, /offset/);
  assert.match(source, /totalBytes/);
  assert.match(source, /truncated/);
	assert.match(source, /完整 artifact/);
});

test("raw loader 只保留当前 artifact，clearAll 释放所有缓存", async () => {
  const calls = [];
	const load = createArtifactLoader(async ({ id, offset }) => { calls.push([id, offset]); return { content: id, offset, totalBytes: 2 }; });

  await load.open("a1");
  await load.open("a2");
  await load.open("a1");
  load.clearAll();
  await load.open("a1");
	assert.deepEqual(calls, [["a1", 0], ["a2", 0], ["a1", 0], ["a1", 0]]);
});

test("Raw 下载和 tabs 具备 Safari 清理与可访问性源码契约", async () => {
  const raw = await readFile(new URL("../src/components/usage/RequestRaw.vue", import.meta.url), "utf8");
  const detail = await readFile(new URL("../src/views/UsageRequestDetail.vue", import.meta.url), "utf8");
  assert.match(raw, /document\.body\.append/);
  assert.match(raw, /setTimeout/);
	assert.match(raw, /loader\.clearAll/);
	assert.match(raw, /downloadProgress/);
  assert.match(raw, /role="tablist"/);
  assert.match(raw, /role="tab"/);
  assert.match(raw, /role="tabpanel"/);
  assert.match(detail, /role="tablist"/);
  assert.match(detail, /aria-selected/);
  assert.match(detail, /aria-controls/);
  assert.match(detail, /role="tabpanel"/);
});
