package store

import "strings"

const (
	// legacyPricingSnapshotColumn 是旧库里唯一可空的维度列,账本用空串表示没有。
	legacyPricingSnapshotColumn = "pricing_snapshot_id"
	tokenColumnList             = "input_non_cached,input_cache_read,input_cache_write,input_cache_write_5m," +
		"input_cache_write_1h,input_cache_write_unknown,output_non_reasoning,output_reasoning"
)

// conversionStep 是一条在同一事务里执行的转换语句;旧库以 legacy 为名挂载。
type conversionStep struct{ name, statement string }

// legacyFactSteps 把旧库的事实行折进底表:先落维度,再落会话,最后落调用。
// 调用表的触发器照常生效,会话的请求数与时间区间由它们算出。
func legacyFactSteps() []conversionStep {
	return []conversionStep{
		{"pricing snapshots", `INSERT INTO pricing_snapshots(id,version,effective_at,catalog_json,source_url,created_at)
			SELECT id,version,effective_at,catalog_json,source_url,created_at FROM legacy.pricing_snapshots`},
		{"projects", legacyDimStatement(projectDims, "legacy.sessions")},
		{"session dimensions", legacyDimStatement(sessionDims, "legacy.sessions")},
		{"request dimensions", legacyDimStatement(requestDims, "legacy.logical_requests")},
		{"attempt dimensions", legacyDimStatement(attemptDims, "legacy_attempts")},
		{"sessions", legacySessionStatement()},
		{"requests", legacyRequestStatement()},
		{"separate attempts", legacyAttemptStatement()},
	}
}

func legacyDimValue(alias, column string) string {
	if column == legacyPricingSnapshotColumn {
		return "COALESCE(" + alias + "." + column + ",'')"
	}
	return alias + "." + column
}

func legacyDimStatement(table dimTable, source string) string {
	values := make([]string, len(table.columns))
	for index, column := range table.columns {
		values[index] = legacyDimValue("o", column)
	}
	return "INSERT INTO " + table.name + "(" + strings.Join(table.columns, ",") + ") SELECT DISTINCT " +
		strings.Join(values, ",") + " FROM " + source + " o"
}

// legacyDimMatch 按全部列把旧行对到它的维度行。
func legacyDimMatch(table dimTable, dim, source string) string {
	terms := make([]string, len(table.columns))
	for index, column := range table.columns {
		terms[index] = dim + "." + column + "=" + legacyDimValue(source, column)
	}
	return strings.Join(terms, " AND ")
}

func legacySessionStatement() string {
	return `INSERT INTO session_rows(uid,native_id,parent_uid,project,dim,message_count,user_message_count,
		active_seconds,started_at,ended_at,` + tokenColumnList + `)
		SELECT ` + foldedID("s.id") + `,s.native_id,` + foldedID("NULLIF(s.parent_id,'')") + `,p.id,d.id,
		s.message_count,s.user_message_count,
		s.active_seconds,s.started_at,s.ended_at,` + tokenColumns("s") + `
		FROM legacy.sessions s JOIN projects p ON ` + legacyDimMatch(projectDims, "p", "s") + `
		JOIN session_dims d ON ` + legacyDimMatch(sessionDims, "d", "s") + ` ORDER BY s.started_at,s.id`
}

// 时刻与用量都和请求一致的那条 attempt 并进请求行;同一请求有多条时取序号最小的。
func legacyRequestStatement() string {
	return `INSERT INTO calls(started_at,uid,ordinal,session,dim,attempt_dim,attempt_uid,duration,` +
		tokenColumnList + `,cost_micro_usd,native_id)
		SELECT r.started_at,` + foldedID("r.id") + `,0,s.n,d.id,ad.id,` + foldedAttemptUID("a") + `,r.ended_at-r.started_at,` +
		tokenColumns("r") + `,a.cost_micro_usd,` + keptNativeID("r") + `
		FROM legacy.logical_requests r
		JOIN request_dims d ON ` + legacyDimMatch(requestDims, "d", "r") + `
		LEFT JOIN session_rows s ON s.uid=` + foldedID("r.session_id") + `
		LEFT JOIN legacy_attempts a ON a.id=(SELECT x.id FROM legacy_attempts x
			WHERE x.request_id=r.id AND x.started_at=r.started_at AND x.ended_at=r.ended_at AND ` +
		sameTokens("x", "r") + ` ORDER BY x.attempt_number,x.id LIMIT 1)
		LEFT JOIN attempt_dims ad ON ` + legacyDimMatch(attemptDims, "ad", "a")
}

// legacyAttemptStatement 落剩下的 attempt:每条自占一行,会话跟着所属请求走。
func legacyAttemptStatement() string {
	return `INSERT INTO calls(started_at,uid,ordinal,session,attempt_dim,attempt_uid,duration,` +
		tokenColumnList + `,cost_micro_usd)
		SELECT a.started_at,c.uid,ROW_NUMBER() OVER (PARTITION BY a.request_id ORDER BY a.attempt_number,a.id),
		c.session,ad.id,` + foldedAttemptUID("a") + `,a.ended_at-a.started_at,` +
		tokenColumns("a") + `,a.cost_micro_usd
		FROM legacy_attempts a JOIN calls c ON c.uid=` + foldedID("a.request_id") + ` AND c.ordinal=0
		JOIN attempt_dims ad ON ` + legacyDimMatch(attemptDims, "ad", "a") + `
		WHERE c.attempt_dim IS NULL OR c.attempt_uid IS NOT ` + foldedAttemptUID("a")
}

func sameTokens(left, right string) string {
	terms := strings.Split(tokenColumnList, ",")
	for index, column := range terms {
		terms[index] = left + "." + column + " IS " + right + "." + column
	}
	return strings.Join(terms, " AND ")
}
