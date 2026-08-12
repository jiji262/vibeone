# Usage Durable Discovery and Streaming Append Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Codex must not use subagent-driven-development for this worktree.

**Goal:** Bound Claude high-cardinality duplicate indexing and Claude/Codex append memory without changing parity, raw bytes, or checkpoint semantics.

**Architecture:** SQLite stores paged discovery-record generations and an atomically activated winner projection. Collectors query winners by line page and use a Store append seed to stream owner-aligned chunks instead of retaining the whole append range.

**Tech Stack:** Go 1.26, `database/sql`, modernc SQLite, SHA-256, existing gzip CAS and paged collector pipeline.

## Global Constraints

- Work only in `~/.config/superpowers/worktrees/cursorhub/usage-dashboard` on `codex/usage-dashboard`.
- Follow `docs/superpowers/specs/2026-08-12-usage-durable-discovery-append-design.md` exactly.
- Functions stay at most 50 lines, files at most 300 lines, nesting at most 3, positional parameters at most 3, and cyclomatic complexity at most 10.
- Write and run each failing test before its production implementation.
- Keep source I/O outside long SQLite transactions and keep checkpoints final-page-only.
- Do not commit implementation WIP until final verification and independent review are available; the worktree already contains interdependent approved WIP.

---

### Task 1: Normalized discovery record contract and schema

**Files:**
- Modify: `internal/usage/collector/discovery_index.go`
- Create: `internal/usage/store/migrations/006_discovery_records.sql`
- Create: `internal/usage/store/discovery_records_test.go`
- Create: `internal/usage/store/discovery_record_repository.go`
- Create: `internal/usage/store/discovery_record_mutation.go`
- Create: `internal/usage/store/discovery_record_query.go`
- Modify: `internal/usage/store/discovery_index.go`
- Modify: `internal/usage/store/discovery_index_prune.go`

**Interfaces:**
- Produces the exact `DiscoveryRecord`, `DiscoveryRecordStage`, `DiscoveryRecordCommit`, `DiscoveryWinnerQuery`, and `DiscoveryRecordRepository` signatures from the approved spec.
- `store.DiscoveryIndexRepository` implements both `collector.DiscoveryIndexRepository` and `collector.DiscoveryRecordRepository`.

- [ ] **Step 1: Write failing schema and atomic activation tests**

Add tests with these externally visible assertions:

```go
func TestDiscoveryRecordStagesActivateAtomicallyAcrossRestart(t *testing.T) {
    first := openTestStore(t)
    repo := NewDiscoveryIndexRepository(first)
    old := stageDiscoveryRecords(t, repo, metadataFor("/a.jsonl", "old"), []collector.DiscoveryRecord{
        {Ordinal: 0, Key: "shared", EndOffset: 100, LineNumber: 1, Score: 5},
    })
    requireCommitStages(t, repo, old)
    requireWinner(t, repo, "/a.jsonl", "shared", 1, 5)
    reopenTestStore(t, first)
    requireWinner(t, NewDiscoveryIndexRepository(first), "/a.jsonl", "shared", 1, 5)
}

func TestDiscoveryRecordFailedRunKeepsEveryOldWinner(t *testing.T) {
    // Activate /a and /b, stage replacements, cancel before CommitRecordStages.
    // Both old active winners and compact discovery entries remain readable.
}
```

- [ ] **Step 2: Run RED**

Run:

```bash
go test ./internal/usage/store -run '^TestDiscoveryRecord' -count=1
```

Expected: compile failure because the normalized record API and migration do not exist.

- [ ] **Step 3: Add bounded DTO validation and migration 006**

Implement these constants and validation boundaries:

```go
const (
    MaxDiscoveryRecordPage = 4096
    MaxDiscoveryWinnerPage = 8192
    MaxDiscoveryRecordKeyBytes = 512
)
```

Create the four tables and indexes specified by the approved design. Finish the migration with `PRAGMA user_version = 6`.

- [ ] **Step 4: Implement staged page writes and atomic activation**

`BeginRecordStage` creates a random 32-character lowercase hexadecimal generation ID. `AppendRecordPage` validates ordering against the last stored ordinal/end/line. `CommitRecordStages` verifies stage metadata, upserts compact entries, switches active pointers, and rebuilds touched winner scopes with:

```sql
ROW_NUMBER() OVER (
  PARTITION BY record_key
  ORDER BY score DESC, path ASC, line_number ASC
)
```

All activation work occurs in one mutation transaction. Stage page writes remain separate short transactions.

- [ ] **Step 5: Implement winner pagination, digest, prune, and invalidate**

`LoadWinnerPage` returns the winning records for one path ordered by line number. `WinnerDigest` writes `claude-winners-v2\x00`, line, key, and score with NUL separators. Existing prune/invalidate operations remove active pointers and rebuild affected winner scopes in the same mutation.

- [ ] **Step 6: Verify Task 1 GREEN**

Run:

```bash
go test ./internal/usage/store -run 'TestDiscovery(Index|Record)' -count=1
go test -race ./internal/usage/store -run '^TestDiscoveryRecord' -count=1
go vet ./internal/usage/store ./internal/usage/collector
```

Expected: all PASS.

---

### Task 2: Claude staged inspection and paged winner lookup

**Files:**
- Modify: `internal/usage/collector/claude/roots.go`
- Modify: `internal/usage/collector/claude/inspection.go`
- Modify: `internal/usage/collector/claude/planning.go`
- Modify: `internal/usage/collector/claude/planning_persist.go`
- Modify: `internal/usage/collector/claude/parser.go`
- Modify: `internal/usage/collector/claude/paged_cursor.go`
- Modify: `internal/usage/collector/claude/paged_final.go`
- Modify: `internal/usage/collector/claude/state.go`
- Create: `internal/usage/collector/claude/discovery_records.go`
- Create: `internal/usage/collector/claude/winner_cursor.go`
- Create: `internal/usage/collector/claude/discovery_dense_test.go`

**Interfaces:**
- Consumes `collector.DiscoveryRecordRepository` from Task 1.
- Produces `PrepareScanRun(context.Context, []collector.Candidate) error` and keeps `PrepareScan` for direct callers.
- `discoveryIndexVersion` becomes `claude-discovery-v2`; checkpoint state version becomes 2.

- [ ] **Step 1: Write failing dense/restart/winner tests**

Generate JSONL incrementally rather than building a giant string:

```go
func TestDenseClaudeDiscoveryUsesPagedDurableWinners(t *testing.T) {
    path := writeDenseClaudeUsage(t, 65<<20, 400_000)
    before := retainedHeap(t)
    candidates := discoverAndPrepareRun(t, newPersistentClaude(t), path)
    runtime.GC()
    if growth := retainedHeap(t) - before; growth > 64<<20 {
        t.Fatalf("retained heap growth = %d, want <= 64 MiB", growth)
    }
    assertClaudeWinnerParity(t, candidates)
}
```

Add a restart test that prepares with Store instance one, reopens Store, constructs a fresh collector, and asserts `observeInspection` is never called for unchanged metadata.

- [ ] **Step 2: Run RED**

```bash
go test ./internal/usage/collector/claude -run 'Test(DenseClaude|ClaudeDiscoveryRestart)' -count=1
```

Expected: retained heap exceeds the bound or the normalized record repository is unused.

- [ ] **Step 3: Stage normalized records during inspection**

Remove `winnerRefs` and `winners` from `fileInspection`, `fileMeta`, `sourceFile`, and `Collector`. During `streamInspection`, append only positive-score UUID usage records to a 4,096-row buffer. Abort the stage on parse, verification, or context failure. Compact payload version 2 contains only snapshot/file stamp/head/tail/partial summary fields.

- [ ] **Step 4: Activate a complete PrepareScanRun**

Implement run planning so every candidate supplied by Coordinator is inspected or loaded, all new stages activate together, and prepared candidates become visible only after activation. Direct `PrepareScan` delegates to the same run planner for its candidate. Existing active indexes for candidates outside the preflighted run remain unchanged.

- [ ] **Step 5: Replace winner maps with an 8,192-row cursor**

`winnerCursor` loads one page, advances by line number, and implements:

```go
func (cursor *winnerCursor) Wins(line int64, uuid string, score int64) (bool, error)
```

Empty UUID continues to win locally. UUID records win only on exact line/key/score match. Cursor and final winner digests call Store `WinnerDigest`; v1 checkpoints rebuild safely.

- [ ] **Step 6: Verify Task 2 GREEN**

```bash
go test ./internal/usage/collector/claude -count=1
go test -race ./internal/usage/collector/claude -run 'Test(DenseClaude|ClaudeDiscovery|Paged)' -count=1
go test ./internal/usage/collector -count=1
```

Expected: all PASS, dense retained heap within 64 MiB.

---

### Task 3: Store append seed contract

**Files:**
- Modify: `internal/usage/artifact_manifest.go`
- Modify: `internal/usage/store/artifact_append.go`
- Modify: `internal/usage/store/artifact_append_test.go`
- Create: `internal/usage/store/artifact_append_seed.go`

**Interfaces:**
- Produces `usage.ArtifactAppendRequest` and `usage.ArtifactAppendSeed` exactly as approved.
- Produces `(*Store).PrepareLineArtifactAppend(context.Context, usage.ArtifactAppendRequest) (usage.ArtifactAppendSeed, error)`.
- Removes the whole-range `Delta` requirement from Store append planning after collector migration.

- [ ] **Step 1: Write failing bounded-tail tests**

```go
func TestPrepareLineArtifactAppendReturnsOnlyReusableMetadataAndOneTail(t *testing.T) {
    root := ingestMultiSegmentManifest(t, db, 4)
    seed, err := db.PrepareLineArtifactAppend(ctx, usage.ArtifactAppendRequest{
        PreviousRootID: root.ID, StreamID: "stream", Generation: 1, ObservationID: "observation",
    })
    if err != nil { t.Fatal(err) }
    if len(seed.TailContent) > int(usage.ArtifactSegmentTargetBytes) {
        t.Fatalf("tail bytes = %d", len(seed.TailContent))
    }
    assertSegmentsContainNoContent(t, seed.Reusable)
}
```

- [ ] **Step 2: Run RED**

Run `go test ./internal/usage/store -run '^TestPrepareLineArtifactAppend' -count=1`.

Expected: compile failure for the missing request/seed API.

- [ ] **Step 3: Implement seed preparation**

Validate active stream identity, generation, previous root, observation, manifest, and previous artifact metadata. Return all segment metadata with content removed plus only the final tail content and ownership. Cap tail reads at `max(1 MiB, existing singleton segment length)` and reject anything above the 8 MiB line limit.

- [ ] **Step 4: Verify Task 3 GREEN**

```bash
go test ./internal/usage/store -run 'Test(PrepareLineArtifactAppend|LineArtifactAppend)' -count=10
go test -race ./internal/usage/store -run '^TestPrepareLineArtifactAppend' -count=1
```

Expected: all PASS.

---

### Task 4: Claude streaming append

**Files:**
- Modify: `internal/usage/collector/claude/raw_stream.go`
- Modify: `internal/usage/collector/claude/paged_scan.go`
- Modify: `internal/usage/collector/claude/paged_parse.go`
- Modify: `internal/usage/collector/claude/paged_segments.go`
- Modify: `internal/usage/collector/claude/paged_final.go`
- Modify: `internal/app/usage_agent_collection.go`
- Modify: `internal/usage/collector/claude/paged_segmented_test.go`
- Create: `internal/usage/collector/claude/paged_append_memory_test.go`

**Interfaces:**
- Claude planner becomes `PrepareClaudeRawAppend(context.Context, usage.ArtifactAppendRequest) (usage.ArtifactAppendSeed, error)`.
- `claudePagedParse` no longer contains `delta` or `lines`.

- [ ] **Step 1: Write failing 128 MiB append test**

Create the fixture by repeatedly writing bounded valid JSONL lines. Capture every emitted chunk page and assert byte-exact reconstruction, final checkpoint, maximum chunk page, and retained heap below 96 MiB. The fake planner records that it receives no appended body.

- [ ] **Step 2: Run RED**

Run `go test ./internal/usage/collector/claude -run '^TestClaudePagedAppendStreams128MiB$' -count=1`.

Expected: old `claudePagedParse.delta` retains the append range and exceeds the bound.

- [ ] **Step 3: Seed the segment builder before append parsing**

Prepare the seed immediately after cursor restoration. On `ErrRawAppendRequiresRebuild`, reset offset/state/hash and parse from zero. Add a builder method that either adopts the compatible tail or leaves it in the reuse prefix before accepting the first new line.

- [ ] **Step 4: Publish sealed append chunks incrementally**

Route every append line through the same builder used for full scans. The final manifest concatenates reusable metadata and created segment metadata; prepublished chunks have content stripped in the final manifest.

- [ ] **Step 5: Verify Task 4 GREEN**

```bash
go test ./internal/usage/collector/claude ./internal/app -run 'Test(ClaudePaged|UsageCollectors)' -count=1
go test -race ./internal/usage/collector/claude -run '^TestClaudePagedAppendStreams128MiB$' -count=1
```

Expected: all PASS.

---

### Task 5: Codex streaming append

**Files:**
- Modify: `internal/usage/collector/codex/raw_stream.go`
- Modify: `internal/usage/collector/codex/paged_scan.go`
- Modify: `internal/usage/collector/codex/raw_segments.go`
- Modify: `internal/usage/collector/codex/paged_final.go`
- Modify: `internal/app/usage_agent_collection.go`
- Modify: `internal/usage/collector/codex/paged_append_test.go`
- Create: `internal/usage/collector/codex/paged_append_memory_test.go`

**Interfaces:**
- Codex planner becomes `PrepareCodexRawAppend(context.Context, usage.ArtifactAppendRequest) (usage.ArtifactAppendSeed, error)`.
- `pagedParseResult` no longer contains `delta` or `lines`.

- [ ] **Step 1: Write and run the failing 128 MiB append test**

Run:

```bash
go test ./internal/usage/collector/codex -run '^TestCodexPagedAppendStreams128MiB$' -count=1
```

Expected: retained append body exceeds the bound.

- [ ] **Step 2: Apply the same append seed state machine**

Prepare before reading appended bytes, rebuild from zero on seed mismatch, feed every complete line through `rawSegmentBuilder`, and construct the final manifest from reuse metadata plus created segments.

- [ ] **Step 3: Verify Task 5 GREEN**

```bash
go test ./internal/usage/collector/codex ./internal/app -run 'Test(CodexPaged|UsageCollectors)' -count=1
go test -race ./internal/usage/collector/codex -run '^TestCodexPagedAppendStreams128MiB$' -count=1
```

Expected: all PASS.

---

### Task 6: Integration, limits, and delivery gates

**Files:**
- Modify: `internal/app/usage_agent_indexing_test.go`
- Modify only when a new regression requires it: focused test files from Tasks 1–5

**Interfaces:**
- No new public API beyond the approved discovery and append contracts.

- [ ] **Step 1: Add production restart integration**

Use a real Store, `newUsageCollectors`, Coordinator paged ingestion, Store close/reopen, and fresh collectors. Assert unchanged dense discovery performs no full inspection, append reconstructs exact bytes, immediate FTS finds the appended request, and no duplicate facts appear.

- [ ] **Step 2: Run focused integration and parity**

```bash
go test ./internal/app ./internal/usage/store ./internal/usage/collector/claude ./internal/usage/collector/codex -count=1
VIBE_USAGE_REPO=~/codes/vibe-usage go test ./internal/usage/integration -run '^TestFrozen' -count=1 -v
```

- [ ] **Step 3: Enforce source limits and static gates**

Run `gofmt`, verify every changed source file is at most 300 lines, run `git diff --check`, and run:

```bash
go vet ./internal/usage/... ./internal/app ./internal/appdata ./internal/bridge ./internal/backend/relay ./internal/client ./internal/updater
```

- [ ] **Step 4: Run complete automatic gates**

```bash
go test -race ./internal/app ./internal/bridge ./internal/usage/collector ./internal/usage/collector/claude ./internal/usage/collector/codex ./internal/usage/runtime ./internal/usage/store -count=1
go build ./...
go test ./... -count=1
(cd frontend && node --import ./tests/wailsSetup.mjs --test ./tests/*.test.mjs)
(cd frontend && yarn build)
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build ./...
```

- [ ] **Step 5: Record external acceptance blockers honestly**

Run `TestPerformance` and report SKIP unless the checksummed 8.87 GB fixture variables are present. Keep Windows native smoke, Wails manual smoke, and independent final review open until their required environment/review channel is available.
