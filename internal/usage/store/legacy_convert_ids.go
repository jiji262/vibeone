package store

import (
	"database/sql/driver"
	"errors"
	"sync"

	"modernc.org/sqlite"

	"cursor/internal/usage"
)

// 转换语句用下面几个函数把旧编号换成账本的编号。驱动把 TEXT 参数读到第一个 NUL 为止,而遥测的编号
// 可以是任意文本,所以一律先转成 BLOB 再传。

// foldedID 折叠一个编号列。
func foldedID(column string) string { return "ledger_id(CAST(" + column + " AS BLOB))" }

// foldedAttemptUID 折叠 attempt 的编号;由请求推导出来的没有自己的编号,得到 NULL。
func foldedAttemptUID(alias string) string {
	return "ledger_attempt_uid(CAST(" + alias + ".id AS BLOB),CAST(" + alias + ".request_id AS BLOB))"
}

// keptNativeID 是请求要留下的原生编号;编号能由它算出来的不另存,得到 NULL。
func keptNativeID(alias string) string {
	return "CASE WHEN ledger_id_derived(CAST(" + alias + ".id AS BLOB)) THEN NULL ELSE NULLIF(" + alias + ".native_id,'') END"
}

// legacyInferredAttemptID 是旧库给请求推导出来的 attempt 编的号。
func legacyInferredAttemptID(requestID string) string {
	return usage.ComputeArtifactID([]byte("request_inferred_attempt\x00" + requestID))
}

// registerConversionFunctions 注册上面用到的函数;注册是进程级的,只做一次。
var registerConversionFunctions = sync.OnceValue(func() error {
	return errors.Join(
		registerIDFunction("ledger_id", 1, func(ids []string) driver.Value { return idArg(usage.CompactID(ids[0])) }),
		registerIDFunction("ledger_id_derived", 1, func(ids []string) driver.Value { return usage.IsDerivedID(ids[0]) }),
		registerIDFunction("ledger_attempt_uid", 2, func(ids []string) driver.Value {
			if ids[0] == legacyInferredAttemptID(ids[1]) {
				return nil
			}
			return idArg(usage.CompactID(ids[0]))
		}))
})

// registerIDFunction 注册一个只收 BLOB 编号的函数;有一个参数是 NULL,结果就是 NULL。
func registerIDFunction(name string, count int32, apply func(ids []string) driver.Value) error {
	return sqlite.RegisterDeterministicScalarFunction(name, count,
		func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			ids := make([]string, len(args))
			for index, arg := range args {
				content, present := arg.([]byte)
				if !present {
					return nil, nil
				}
				ids[index] = string(content)
			}
			return apply(ids), nil
		})
}
