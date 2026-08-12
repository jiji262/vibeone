package store

import (
	"fmt"
	"time"
)

type cachedLatencyGroups struct {
	daily map[string][]int64
	hour  map[string][]int64
}

func groupCachedLatencies(rows []cachedRow, location *time.Location) cachedLatencyGroups {
	groups := cachedLatencyGroups{daily: make(map[string][]int64), hour: make(map[string][]int64)}
	for _, row := range rows {
		local := row.metrics.Bucket.StartAt.In(location)
		dailyKey := local.Format("2006-01-02")
		_, offset := local.Zone()
		hourKey := local.Format("2006-01-02T15") + fmt.Sprint("/", offset)
		groups.daily[dailyKey] = append(groups.daily[dailyKey], row.metrics.LatencyMillis...)
		groups.hour[hourKey] = append(groups.hour[hourKey], row.metrics.LatencyMillis...)
	}
	return groups
}
