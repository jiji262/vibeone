package store

import (
	"context"
	"database/sql"
	"fmt"

	"cursor/internal/usage"
)

// deleteFacts 删掉选中的会话、请求及其 attempt。视图当不了外键目标,挂在它们上面的事件、观测和
// 搜索文档由 deleteEvidence 先带走;这里最后清掉不再被引用的维度文本。
func deleteFacts(ctx context.Context, tx *sql.Tx, targets deleteTargets) (usage.DeleteResult, error) {
	requests, sessions := idArgs(targets.requests), idArgs(targets.sessions)
	calls := "DELETE FROM calls WHERE uid IN (" + placeholders(len(requests)) + ") AND ordinal"
	var result usage.DeleteResult
	if _, err := deleteRows(ctx, tx, calls+">0", requests); err != nil {
		return result, err
	}
	var err error
	if result.RequestsDeleted, err = deleteRows(ctx, tx, calls+"=0", requests); err != nil {
		return result, err
	}
	result.SessionsDeleted, err = deleteRows(ctx, tx,
		"DELETE FROM session_rows WHERE uid IN ("+placeholders(len(sessions))+")", sessions)
	if err != nil {
		return result, err
	}
	return result, pruneFactDims(ctx, tx)
}

// pruneFactDims 清掉没有任何一行引用的维度值:用户删掉的项目名、路径和报错文本不能留在库里。
func pruneFactDims(ctx context.Context, tx *sql.Tx) error {
	for table, references := range map[string]string{
		projectDims.name: "SELECT project FROM session_rows",
		sessionDims.name: "SELECT dim FROM session_rows",
		requestDims.name: "SELECT dim FROM calls WHERE dim IS NOT NULL",
		attemptDims.name: "SELECT attempt_dim FROM calls WHERE attempt_dim IS NOT NULL",
	} {
		if _, err := deleteRows(ctx, tx, "DELETE FROM "+table+" WHERE id NOT IN ("+references+")", nil); err != nil {
			return err
		}
	}
	return nil
}

func deleteRows(ctx context.Context, tx *sql.Tx, statement string, args []any) (int64, error) {
	result, err := tx.ExecContext(ctx, statement, args...)
	if err != nil {
		return 0, fmt.Errorf("delete usage rows: %w", err)
	}
	return result.RowsAffected()
}
