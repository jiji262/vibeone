package store

import (
	"slices"
	"strconv"

	"cursor/internal/usage"
)

// compactBatch 把一批事实的编号折成账本用的形式;编号能由原生编号算出的请求不再另存原生编号。
// 只改副本,调用方的切片不动。
func compactBatch(batch usage.IngestBatch) usage.IngestBatch {
	batch.Sessions = slices.Clone(batch.Sessions)
	for index := range batch.Sessions {
		item := &batch.Sessions[index]
		item.ID, item.ParentID = usage.CompactID(item.ID), usage.CompactID(item.ParentID)
	}
	batch.Requests = slices.Clone(batch.Requests)
	for index := range batch.Requests {
		item := &batch.Requests[index]
		if usage.IsDerivedID(item.ID) {
			item.NativeID = ""
		}
		item.ID, item.SessionID = usage.CompactID(item.ID), usage.CompactID(item.SessionID)
	}
	batch.Attempts = slices.Clone(batch.Attempts)
	for index := range batch.Attempts {
		item := &batch.Attempts[index]
		item.ID, item.RequestID = compactAttemptID(item.ID), usage.CompactID(item.RequestID)
	}
	return compactEvidence(batch)
}

// compactEvidence 让证据跟着事实换编号。只保留事实时(usage.RetainRawEvidence)事件与观测不落库:
// 没有界面读它们,却占了旧库的大头。
func compactEvidence(batch usage.IngestBatch) usage.IngestBatch {
	if !usage.RetainRawEvidence {
		batch.Events, batch.Observations = nil, nil
		return batch
	}
	batch.Events = slices.Clone(batch.Events)
	for index := range batch.Events {
		item := &batch.Events[index]
		item.AttemptID = compactAttemptID(item.AttemptID)
		item.SessionID, item.RequestID = usage.CompactID(item.SessionID), usage.CompactID(item.RequestID)
	}
	batch.Observations = slices.Clone(batch.Observations)
	for index := range batch.Observations {
		item := &batch.Observations[index]
		item.SubjectID = compactSubjectID(item.SubjectType, item.SubjectID)
	}
	batch.ArtifactManifests = slices.Clone(batch.ArtifactManifests)
	for index := range batch.ArtifactManifests {
		segments := slices.Clone(batch.ArtifactManifests[index].Segments)
		for ordinal := range segments {
			segments[ordinal].OwnerID = compactSubjectID(segments[ordinal].OwnerType, segments[ordinal].OwnerID)
		}
		batch.ArtifactManifests[index].Segments = segments
	}
	return batch
}

// compactSubjectID 折叠一个"类型 + 编号"的引用。
func compactSubjectID(kind, id string) string {
	switch kind {
	case "session", "request":
		return usage.CompactID(id)
	case "attempt":
		return compactAttemptID(id)
	default:
		return id
	}
}

// compactAttemptID 折叠 attempt 编号:由请求推导出来的跟着请求的编号走。
func compactAttemptID(id string) string {
	if request, inferred := usage.InferredAttemptRequest(id); inferred {
		return usage.RequestInferredAttemptID(usage.CompactID(request))
	}
	return usage.CompactID(id)
}

// attemptByID 给出按编号定位一条 attempt(别名 a)的条件与绑定参数。network_attempts.id 是表达式,
// 直接跟它比较只能扫全表。
func attemptByID(id string) (string, any) {
	if request, inferred := usage.InferredAttemptRequest(id); inferred {
		return "a.request_id=? AND a.attempt_uid IS NULL", idArg(request)
	}
	return "a.attempt_uid=?", idArg(id)
}

// idArg 把编号转成绑定参数。编号列是整数列,文本参数只有跟裸列比较时才会被自动转换;
// 跟 network_attempts.id 这类表达式比较必须直接给整数。
func idArg(id string) any {
	value, err := strconv.ParseInt(id, 10, 64)
	if err != nil || strconv.FormatInt(value, 10) != id {
		return id
	}
	return value
}

func idArgs(ids []string) []any {
	args := make([]any, len(ids))
	for index, id := range ids {
		args[index] = idArg(id)
	}
	return args
}
