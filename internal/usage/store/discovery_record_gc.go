package store

import (
	"fmt"
	"time"
)

// staleDiscoveryStageAge 之后仍未提交、也没有再写入的一代,是被中断的扫描留下的。
const staleDiscoveryStageAge = 24 * time.Hour

func dropStaleDiscoveryStages(mutation discoveryRecordMutation) error {
	_, err := mutation.tx.ExecContext(mutation.ctx,
		`DELETE FROM discovery_generations WHERE active=0 AND activity_at<?`,
		timestamp(time.Now().Add(-staleDiscoveryStageAge)))
	if err != nil {
		return fmt.Errorf("drop stale discovery stages: %w", err)
	}
	return nil
}
