package agent

import "time"

const (
	methodGetDashboard     = "GetUsageDashboard"
	methodListSessions     = "ListUsageSessions"
	methodListDailyRecords = "ListUsageDailyRecords"
	methodGetAnnualSummary = "GetUsageAnnualSummary"
	methodStopScan         = "StopUsageScan"
	methodGetSession       = "GetUsageSession"
	methodListRequests     = "ListUsageRequests"
	methodGetRequest       = "GetUsageRequest"
	methodGetArtifact      = "GetUsageArtifact"
	methodSearch           = "SearchUsage"
	methodGetSettings      = "GetUsageSettings"
	methodUpdateSettings   = "UpdateUsageSettings"
	methodRunScan          = "RunUsageScan"
	methodGetScanStatus    = "GetUsageScanStatus"
	methodExport           = "ExportUsage"
	methodDelete           = "DeleteUsage"
	methodRemoveLegacy     = "RemoveUsageLegacyDatabase"
	methodGetHealth        = "GetUsageHealth"
	methodSetAgent         = "SetUsageAgentEnabled"
	methodSetOTel          = "SetUsageOTelEnabled"
	methodCheckPrice       = "CheckUsagePriceCatalogUpdate"
	methodUpdateCommunity  = "UpdateUsageCommunityPrices"
)

func rpcMethods(service Service, eventConnected func() bool, now func() time.Time) map[string]rpcHandler {
	return map[string]rpcHandler{
		methodGetDashboard: invoke(service.GetDashboard), methodListSessions: invoke(service.ListSessions),
		methodListDailyRecords: invoke(service.ListDailyRecords),
		methodGetAnnualSummary: invoke(service.GetAnnualSummary),
		methodStopScan:         invokeEmpty(service.StopScan),
		methodGetSession:       invokeID(service.GetSession), methodListRequests: invoke(service.ListRequests),
		methodGetRequest: invokeID(service.GetRequest), methodGetArtifact: invoke(service.GetArtifact),
		methodSearch: invoke(service.Search), methodGetSettings: invokeEmpty(service.GetSettings),
		methodUpdateSettings: invoke(service.UpdateSettings), methodRunScan: invoke(service.RunScan),
		methodGetScanStatus: invokeID(service.GetScanStatus),
		methodExport:        invoke(service.Export), methodDelete: invokeScope(service.Delete),
		methodRemoveLegacy: invokeEmpty(service.RemoveLegacyDatabase), methodSetAgent: invokeEnabled(service.SetAgentEnabled),
		methodSetOTel: invokeEnabled(service.SetOTelEnabled), methodCheckPrice: invokeEmpty(service.CheckPriceCatalogUpdate),
		methodUpdateCommunity: invokeEmpty(service.UpdateCommunityPrices), methodGetHealth: invokeHealth(service.GetHealth, eventConnected, now),
	}
}
