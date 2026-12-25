package agent

// Active 报告有没有任务在跑或排队。
func (queue *ScanQueue) Active() bool {
	queue.mu.Lock()
	defer queue.mu.Unlock()
	return queue.running != nil || len(queue.pending) > 0
}

// Scanning 报告有没有扫描任务在跑或排队,列文件、预检这些还没有进度可报的阶段也算。
func (scheduler *Scheduler) Scanning() bool {
	scheduler.mu.Lock()
	queue := scheduler.queue
	scheduler.mu.Unlock()
	return queue != nil && queue.Active()
}

// Scanning 报告有没有扫描任务在跑或排队。
func (process *InProcess) Scanning() bool {
	scheduler, ok := process.config.Scheduler.(interface{ Scanning() bool })
	return ok && scheduler.Scanning()
}
