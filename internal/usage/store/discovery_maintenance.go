package store

import (
	"context"
	"database/sql"
	"time"

	"cursor/internal/logger"
)

// 每次提交后让出写锁，优先处理采集。定期检查中断后才过期的暂存代际。
const discoveryMaintenancePause = 50 * time.Millisecond
const discoveryMaintenanceInterval = time.Hour

func (store *Store) startDiscoveryMaintenance() {
	store.discoveryWake = make(chan struct{}, 1)
	store.discoveryDone = make(chan struct{})
	go func() {
		defer close(store.discoveryDone)
		ticker := time.NewTicker(discoveryMaintenanceInterval)
		defer ticker.Stop()
		for {
			select {
			case <-store.lifetime.Done():
				return
			case <-store.discoveryWake:
			case <-ticker.C:
			}
			if err := store.drainDiscoveryBacklog(store.lifetime); err != nil && store.lifetime.Err() == nil {
				logger.Errorf("用量扫描索引后台回收失败: %v", err)
			}
		}
	}()
	store.wakeDiscoveryMaintenance()
}

func (store *Store) wakeDiscoveryMaintenance() {
	select {
	case store.discoveryWake <- struct{}{}:
	default:
	}
}

func (store *Store) drainDiscoveryBacklog(ctx context.Context) error {
	repository := NewDiscoveryIndexRepository(store)
	const backlog = "SELECT EXISTS(SELECT 1 FROM discovery_record_generations generations WHERE " + reclaimableDiscoveryGenerations + ")"
	for {
		var pending bool
		before := time.Now().Add(-staleDiscoveryStageAge).UnixMicro()
		if err := store.db.QueryRowContext(ctx, backlog, before).Scan(&pending); err != nil {
			return err
		}
		if !pending {
			return nil
		}
		err := repository.mutate(ctx, func(tx *sql.Tx) error { return collectDiscoveryRecordGenerations(ctx, tx) })
		if err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(discoveryMaintenancePause):
		}
	}
}
