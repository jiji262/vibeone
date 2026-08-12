# Usage Durable Discovery and Streaming Append Design

**Status:** Approved on 2026-08-12

## 1. Goal

Close the two remaining bounded-memory gaps in historical usage ingestion:

1. Claude discovery must not retain every UUID reference and winner in Go heap or in one 1 MiB JSON payload.
2. Claude and Codex append scans must not accumulate the complete appended byte range before creating a segmented raw manifest.

The change must preserve frozen parity, deterministic duplicate selection, crash-safe checkpoints, exact raw-byte reconstruction, and the existing fixed 16-method Wails API.

## 2. Non-goals

- Do not change Dashboard, filter, pricing, Relay, or OTel semantics.
- Do not introduce a second database, sidecar index, or collector-specific file outside the Usage SQLite database.
- Do not keep a SQLite transaction open while reading a source JSONL file.
- Do not change the 1 MiB target chunk size or the 8 MiB maximum accepted JSONL line.
- Do not make a checkpoint visible before every fact page, CAS chunk, manifest, and discovery generation required by that checkpoint is durable.

## 3. Chosen architecture

Use SQLite-normalized discovery records with staged generations, plus a Store-provided append seed consumed by the existing owner-aligned segment builders.

- Discovery records are written in pages of at most 4,096 rows using short transactions.
- A complete set of staged files becomes active in one transaction. Until that transaction commits, the previous active generations and winner projection remain authoritative.
- Claude scans read winning lines in pages of at most 8,192 rows instead of cloning a process-wide UUID map.
- Append scans load at most the previous 1 MiB tail chunk, reuse immutable prefix metadata, and publish each new owner-aligned chunk as soon as it seals.

## 4. Migration 006

Create `internal/usage/store/migrations/006_discovery_records.sql` with four tables.

### 4.1 `discovery_record_generations`

One immutable staged or complete generation for one source file:

```sql
CREATE TABLE IF NOT EXISTS discovery_record_generations (
    generation_id TEXT PRIMARY KEY,
    source_id TEXT NOT NULL,
    index_version TEXT NOT NULL,
    parser_version TEXT NOT NULL,
    path TEXT NOT NULL,
    file_id TEXT NOT NULL,
    size_bytes INTEGER NOT NULL CHECK(size_bytes >= 0),
    modified_at INTEGER NOT NULL,
    change_token TEXT NOT NULL,
    state TEXT NOT NULL CHECK(state IN ('staging', 'complete')),
    created_at INTEGER NOT NULL,
    completed_at INTEGER
);
```

`generation_id` is a random 128-bit lowercase hexadecimal identifier created by Store. It is opaque to collectors.

### 4.2 `discovery_record_entries`

Normalized Claude usage candidates:

```sql
CREATE TABLE IF NOT EXISTS discovery_record_entries (
    generation_id TEXT NOT NULL REFERENCES discovery_record_generations(generation_id) ON DELETE CASCADE,
    ordinal INTEGER NOT NULL CHECK(ordinal >= 0),
    record_key TEXT NOT NULL,
    end_offset INTEGER NOT NULL CHECK(end_offset > 0),
    line_number INTEGER NOT NULL CHECK(line_number > 0),
    score INTEGER NOT NULL CHECK(score > 0),
    PRIMARY KEY(generation_id, ordinal)
);
```

Only non-empty UUID assistant-usage records with a validated positive score are stored. Session metadata, malformed lines, and records that never participate in duplicate selection remain outside this table.

### 4.3 `discovery_active_generations`

The authoritative generation pointer for each source path:

```sql
CREATE TABLE IF NOT EXISTS discovery_active_generations (
    source_id TEXT NOT NULL,
    index_version TEXT NOT NULL,
    parser_version TEXT NOT NULL,
    path TEXT NOT NULL,
    generation_id TEXT NOT NULL REFERENCES discovery_record_generations(generation_id),
    PRIMARY KEY(source_id, index_version, parser_version, path)
);
```

### 4.4 `discovery_record_winners`

The materialized deterministic winner projection:

```sql
CREATE TABLE IF NOT EXISTS discovery_record_winners (
    source_id TEXT NOT NULL,
    index_version TEXT NOT NULL,
    parser_version TEXT NOT NULL,
    record_key TEXT NOT NULL,
    generation_id TEXT NOT NULL REFERENCES discovery_record_generations(generation_id),
    path TEXT NOT NULL,
    line_number INTEGER NOT NULL,
    end_offset INTEGER NOT NULL,
    score INTEGER NOT NULL,
    PRIMARY KEY(source_id, index_version, parser_version, record_key)
);
```

Winner order remains exactly: higher score, then lexicographically smaller cleaned path, then lower line number.

Required indexes cover generation entry order, record-key ranking, active path lookup, and winner path/line pagination.
The migration ends with `PRAGMA user_version = 6`.

## 5. Shared discovery contract

Add these bounded DTOs to `internal/usage/collector`:

```go
const (
    MaxDiscoveryRecordPage = 4096
    MaxDiscoveryWinnerPage = 8192
)

type DiscoveryRecord struct {
    Ordinal    int64
    Key        string
    EndOffset  int64
    LineNumber int64
    Score      int64
}

type DiscoveryRecordStage struct {
    ID       string
    Metadata DiscoveryIndexMetadata
}

type DiscoveryRecordCommit struct {
    Stage DiscoveryRecordStage
    Entry DiscoveryIndexEntry
}

type DiscoveryWinnerQuery struct {
    DiscoveryIndexScope
    Path      string
    AfterLine int64
    EndOffset int64
    Limit     int
}

type DiscoveryRecordRepository interface {
    BeginRecordStage(context.Context, DiscoveryIndexMetadata) (DiscoveryRecordStage, error)
    AppendRecordPage(context.Context, DiscoveryRecordStage, []DiscoveryRecord) error
    CommitRecordStages(context.Context, []DiscoveryRecordCommit) error
    AbortRecordStages(context.Context, []DiscoveryRecordStage) error
    LoadWinnerPage(context.Context, DiscoveryWinnerQuery) ([]DiscoveryRecord, error)
    WinnerDigest(context.Context, DiscoveryWinnerQuery) (string, error)
}
```

`store.DiscoveryIndexRepository` implements both the existing compact index and this optional normalized-record interface. Codex keeps using the compact payload. Claude production construction requires both interfaces from the same repository.

Validation rules:

- Pages contain 1–4,096 records with strictly increasing ordinal, end offset, and line number.
- Keys are non-empty UTF-8 strings bounded to 512 bytes.
- A stage and commit entry must have byte-for-byte equal metadata.
- Winner queries use limits 1–8,192 and the same cleaned non-empty path accepted by discovery metadata validation.
- Context cancellation wins before random ID creation, row mutation, or result return.

## 6. Discovery write and activation flow

1. `PrepareScanRun` receives only candidates that passed history filtering and disk preflight.
2. For each changed or missing candidate, Claude starts a generation without holding the Store mutation lock across file I/O.
3. `streamInspection` computes the snapshot digest and compact file summary while appending normalized records every 4,096 rows.
4. Prefix verification runs after the final byte is inspected. Failure or cancellation aborts the stage and keeps the old active generation.
5. After every eligible candidate is staged, `CommitRecordStages` performs one transaction:
   - mark each stage complete;
   - upsert its compact `discovery_index` summary;
   - switch its active pointer;
   - rebuild the winner projection for each touched source/index/parser scope using SQLite ranking;
   - commit all pointers and winners together.
6. Only after commit does the collector expose prepared candidates to Scan.

If a run fails before activation, all previously active metadata and winners remain readable. Staging generations older than 24 hours and complete generations no longer referenced by an active pointer are reclaimed in bounded 4,096-row maintenance passes. Cleanup failure is recoverable and never invalidates the active generation.

Prune and invalidate remove the matching active pointer, compact entry, and winner projection in the same mutation. Record generations become maintenance garbage after the pointer change.

## 7. Winner read and cursor semantics

Claude no longer stores `winnerRefs []winnerReference` or `map[string]usageWinner` in `fileInspection`, `fileMeta`, or `Collector`.

Before scanning a path, the collector creates a paged winner cursor backed by `LoadWinnerPage`. While parsing line N:

- an assistant record without UUID follows existing local validation and is accepted;
- a record with UUID is accepted only when the next winning row has the same path, line number, UUID, and score;
- all other valid duplicate records increment `Deduplicated` without creating a request or adding token totals.

The cursor winner digest becomes versioned and path-local:

```text
sha256("claude-winners-v2\0" || line || "\0" || key || "\0" || score || "\0" ...)
```

Rows are ordered by line number and limited to `end_offset <= checkpoint.Offset`. A path-local digest changes exactly when that path gains, loses, or changes a winning record inside the checkpoint prefix. Existing v1 cursor state is treated as a safe rebuild, not as unchanged data.

## 8. Streaming append contract

Replace `Delta []byte` append planning with a metadata seed.

```go
type ArtifactAppendRequest struct {
    PreviousRootID string
    StreamID       string
    Generation     uint64
    ObservationID  string
}

type ArtifactAppendSeed struct {
    PreviousRootID string
    PreviousBytes  int64
    Reusable       []ArtifactSegment
    TailContent    []byte
    TailLines      []ArtifactLineOwnership
}
```

`Store.PrepareLineArtifactAppend` verifies the active stream, previous root, generation, manifest, and metadata. It returns metadata for every reusable segment and content for at most the final segment. The final segment is no larger than 1 MiB except for an already accepted singleton line, which is bounded by 8 MiB.

Claude and Codex append planners expose the same request/seed semantics without importing Store. Application wiring only translates DTOs.

## 9. Append data flow

1. Restore and verify the source cursor and running SHA-256 state.
2. Request an append seed before reading appended bytes.
3. On the first complete new line:
   - if it has the same owner as the reusable tail and the combined size fits 1 MiB, remove that tail from the reuse prefix and seed the segment builder with its bytes and ownership;
   - otherwise keep the tail reusable and start a new segment at `PreviousBytes`.
4. Feed each complete line directly into the owner-aligned builder.
5. Seal a segment on owner change, at 1 MiB, or at EOF. An accepted line larger than 1 MiB is a bounded singleton segment.
6. Publish sealed chunks through existing paged ingestion; keep only content for the current segment and the current chunk page.
7. Build the final manifest from reusable prefix metadata plus newly sealed segment metadata.
8. Commit the root metadata, observation, manifest, final facts, and checkpoint in the final page.

If the seed cannot be prepared, the collector resets to offset zero and performs a full segmented rebuild. It does not silently omit raw evidence and does not commit the append cursor.

Peak retained append content is bounded by one old tail, one current line/segment, and one existing chunk page; it is independent of the total appended range.

## 10. Crash and cancellation guarantees

- Staged discovery pages are invisible until atomic activation.
- A crash during stage append leaves the old generation active.
- A crash during activation leaves either all old pointers/winners or all new pointers/winners due to one SQLite transaction.
- Prepublished CAS chunks without a final manifest remain unreachable and are reclaimed by existing startup reconciliation.
- A parser, publisher, Store, or context error prevents the final checkpoint.
- Retry reuses content-addressed chunks and deterministic stream/observation identities.
- No error string, source path, record key, raw line, token, or header is added to Health or frontend events.

## 11. Verification gates

### Discovery

- Generate a 65 MiB Claude file with at least 400,000 unique assistant UUID records.
- Assert winner parity with the legacy order, pages never exceed 4,096/8,192, and post-GC retained heap growth stays below 64 MiB.
- Close/reopen Store and use a fresh collector; unchanged metadata must load without full inspection.
- Inject failure after multiple stage pages and before activation; old winners and compact metadata must remain authoritative.
- Cover cancellation before begin, during append, before activation, and during winner pagination.

### Append

- Append 128 MiB of complete Claude and Codex JSONL records.
- Assert byte-exact `OpenArtifact`, owner-aligned segment ranges, stable observation identity, and no whole-range `Delta` field/API.
- Assert the planner reads at most one tail segment and no emitted chunk page exceeds the existing chunk-page bound.
- Inject parse, CAS publish, manifest ingest, and final checkpoint failures; retry must reconstruct the same root without duplicate facts.

### Delivery

Run the existing frozen parity, full Go tests, changed-package race tests, vet, Windows cross-build/test compile, Wails bindings, 152 frontend tests, frontend build, and `git diff --check`. The 8.87 GB frozen performance fixture, Windows native smoke, Wails manual smoke, and independent final review remain separate external acceptance evidence.
