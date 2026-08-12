package appdata

func usageLayoutDirectories() []string {
	return []string{
		UsageBlobsRootPath(), UsageTempRootPath(), UsageCaptureSpoolRootPath(),
		UsageFanoutSpoolRootPath(), UsageClaudeRawBodyRootPath(),
		UsageProducerStateRootPath(), UsageExportsRootPath(),
	}
}
