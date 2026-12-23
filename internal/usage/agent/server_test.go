package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
	usageService "cursor/internal/usage/service"
)

type serviceStub struct {
	health        usage.Health
	delete        usage.DeleteResult
	artifactQuery usage.ArtifactQuery
	scanToken     string
	community     usage.CommunityPriceUpdateResult
	removal       usage.LegacyDatabaseRemoval
}

func (stub *serviceStub) GetDashboard(context.Context, usage.DashboardFilter) (usage.Dashboard, error) {
	return usage.Dashboard{}, nil
}
func (stub *serviceStub) ListSessions(context.Context, usage.ListSessionsQuery) (usage.ListSessionsResult, error) {
	return usage.ListSessionsResult{}, nil
}

func (stub *serviceStub) ListDailyRecords(context.Context, usage.ListDailyRecordsQuery) (usage.ListDailyRecordsResult, error) {
	return usage.ListDailyRecordsResult{}, nil
}

func (stub *serviceStub) GetAnnualSummary(_ context.Context, query usage.AnnualSummaryQuery) (usage.AnnualSummary, error) {
	return usage.AnnualSummary{Year: query.Year, Timezone: query.Timezone,
		Days: []usage.AnnualDay{{Date: "2026-05-01", Calls: 2, Tokens: usage.AnnualTokens{Input: 1, CacheRead: 2, CacheWrite: 3, Output: 4}}}}, nil
}

func (stub *serviceStub) StopScan(context.Context) (bool, error) { return false, nil }
func (stub *serviceStub) GetSession(context.Context, string) (usage.SessionDetail, error) {
	return usage.SessionDetail{}, nil
}
func (stub *serviceStub) ListRequests(context.Context, usage.ListRequestsQuery) (usage.ListRequestsResult, error) {
	return usage.ListRequestsResult{}, nil
}
func (stub *serviceStub) GetRequest(context.Context, string) (usage.RequestDetail, error) {
	return usage.RequestDetail{}, nil
}
func (stub *serviceStub) GetArtifact(_ context.Context, query usage.ArtifactQuery) (usage.ArtifactContent, error) {
	stub.artifactQuery = query
	return usage.ArtifactContent{Offset: query.Offset, TotalBytes: query.Offset + 1, Truncated: true}, nil
}

func TestServerDecodesTypedArtifactQuery(t *testing.T) {
	token := strings.Repeat("i", 43)
	stub := &serviceStub{}
	server, err := NewServer(ServerConfig{Service: stub, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, rpcPrefix+methodGetArtifact,
		bytes.NewBufferString(`{"id":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","offset":7,"limit":11}`))
	request.Header.Set(authorizationHeader, "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || stub.artifactQuery.Offset != 7 || stub.artifactQuery.Limit != 11 {
		t.Fatalf("artifact response/query = %d/%#v", response.Code, stub.artifactQuery)
	}
}
func TestServerDecodesScanStatusToken(t *testing.T) {
	token := strings.Repeat("s", 43)
	stub := &serviceStub{}
	server, err := NewServer(ServerConfig{Service: stub, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, rpcPrefix+methodGetScanStatus,
		bytes.NewBufferString(`{"id":"queue-1"}`))
	request.Header.Set(authorizationHeader, "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || stub.scanToken != "queue-1" || !strings.Contains(response.Body.String(), `"failed":true`) {
		t.Fatalf("scan status response/token = %d/%q body=%s", response.Code, stub.scanToken, response.Body.String())
	}
}

func (stub *serviceStub) Search(context.Context, usage.SearchQuery) (usage.SearchResults, error) {
	return usage.SearchResults{}, nil
}
func (stub *serviceStub) GetSettings(context.Context) (usage.Settings, error) {
	return usage.DefaultSettings(), nil
}
func (stub *serviceStub) UpdateSettings(context.Context, usage.SettingsUpdate) (usage.Settings, error) {
	return usage.DefaultSettings(), nil
}
func (stub *serviceStub) RunScan(context.Context, usage.ScanRequest) (usageService.ScanSubmission, error) {
	return usageService.ScanSubmission{}, nil
}
func (stub *serviceStub) GetScanStatus(_ context.Context, queueToken string) (usageService.ScanSubmission, error) {
	stub.scanToken = queueToken
	return usageService.ScanSubmission{State: "completed", QueueToken: queueToken, Failed: true}, nil
}
func (stub *serviceStub) Export(context.Context, usage.ExportRequest) (usage.ExportResult, error) {
	return usage.ExportResult{}, nil
}

func (stub *serviceStub) Delete(context.Context, usage.DeleteScope) (usage.DeleteResult, error) {
	return stub.delete, nil
}
func (stub *serviceStub) RemoveLegacyDatabase(context.Context) (usage.LegacyDatabaseRemoval, error) {
	return stub.removal, nil
}
func (stub *serviceStub) GetHealth(context.Context) (usage.Health, error) { return stub.health, nil }
func (stub *serviceStub) SetAgentEnabled(context.Context, bool) (usage.AgentControlResult, error) {
	return usage.AgentControlResult{}, nil
}
func (stub *serviceStub) SetOTelEnabled(context.Context, bool) (usage.AgentControlResult, error) {
	return usage.AgentControlResult{}, nil
}
func (stub *serviceStub) CheckPriceCatalogUpdate(context.Context) (usage.CatalogUpdateResult, error) {
	return usage.CatalogUpdateResult{}, nil
}
func (stub *serviceStub) UpdateCommunityPrices(context.Context) (usage.CommunityPriceUpdateResult, error) {
	return stub.community, nil
}

func TestServerAuthenticatesAndStrictlyDecodes(t *testing.T) {
	server, err := NewServer(ServerConfig{Service: &serviceStub{}, Token: strings.Repeat("a", 43)})
	if err != nil {
		t.Fatal(err)
	}
	testServer := httptest.NewServer(server.Handler())
	defer testServer.Close()

	request, _ := http.NewRequest(http.MethodPost, testServer.URL+rpcPrefix+methodGetHealth, bytes.NewBufferString(`{"extra":true}`))
	request.Header.Set(authorizationHeader, "Bearer "+strings.Repeat("a", 43))
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("strict status = %d body=%s", response.StatusCode, body)
	}

	request, _ = http.NewRequest(http.MethodPost, testServer.URL+rpcPrefix+methodGetHealth, bytes.NewBufferString(`{}`))
	request.Header.Set(authorizationHeader, "Bearer wrong")
	response, err = http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthorized status = %d", response.StatusCode)
	}
}

func TestServerHealthMarksAgentConnected(t *testing.T) {
	server, err := NewServer(ServerConfig{Service: &serviceStub{health: usage.Health{ID: "local"}}, Token: strings.Repeat("b", 43)})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, rpcPrefix+methodGetHealth, bytes.NewBufferString(`{}`))
	request.Header.Set(authorizationHeader, "Bearer "+strings.Repeat("b", 43))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	var envelope struct {
		Result usage.Health `json:"result"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusOK || !envelope.Result.Agent.IPCConnected || !envelope.Result.Agent.Running {
		t.Fatalf("health response = %d %#v", response.Code, envelope.Result)
	}
}

func TestServerSerializesCommittedDeleteWithPendingMaintenance(t *testing.T) {
	token := strings.Repeat("c", 43)
	server, err := NewServer(ServerConfig{Service: &serviceStub{delete: usage.DeleteResult{
		RequestsDeleted: 1, MaintenancePending: true, MaintenanceAction: "retry local usage maintenance",
	}}, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, rpcPrefix+methodDelete, bytes.NewBufferString(`{"scope":{"identities":["request:request-1"]}}`))
	request.Header.Set(authorizationHeader, "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	var envelope struct {
		Result usage.DeleteResult `json:"result"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusOK || !envelope.Result.MaintenancePending || envelope.Result.MaintenanceAction == "" {
		t.Fatalf("delete response = %d %#v", response.Code, envelope.Result)
	}
}

func TestServerRegistersExactlyTwentyTwoOperationsAndLimitsBodies(t *testing.T) {
	stub := &serviceStub{}
	if got := len(rpcMethods(stub, func() bool { return false }, func() time.Time { return time.Unix(1, 0) })); got != 22 {
		t.Fatalf("RPC method count = %d, want 22", got)
	}
	server, err := NewServer(ServerConfig{Service: stub, Token: strings.Repeat("d", 43)})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, rpcPrefix+methodGetHealth, strings.NewReader(strings.Repeat("x", int(maxRequestBody)+1)))
	request.Header.Set(authorizationHeader, "Bearer "+strings.Repeat("d", 43))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized request status = %d", response.Code)
	}
}

func TestServerRejectsDuplicateAuthorizationAndMissingBoolean(t *testing.T) {
	token := strings.Repeat("g", 43)
	server, err := NewServer(ServerConfig{Service: &serviceStub{}, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, rpcPrefix+methodGetHealth, bytes.NewBufferString(`{}`))
	request.Header.Add(authorizationHeader, "Bearer "+token)
	request.Header.Add(authorizationHeader, "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("duplicate authorization status = %d", response.Code)
	}
	request = httptest.NewRequest(http.MethodPost, rpcPrefix+methodGetHealth, bytes.NewBufferString(`{}`))
	request.Header.Set(authorizationHeader, token)
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("bare token authorization status = %d", response.Code)
	}
	request = httptest.NewRequest(http.MethodPost, rpcPrefix+methodSetAgent, bytes.NewBufferString(`{}`))
	request.Header.Set(authorizationHeader, "Bearer "+token)
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("missing enabled status = %d", response.Code)
	}
}

func TestServerEventHealthUsesSuccessfulHeartbeatTTL(t *testing.T) {
	now := time.Unix(100, 0).UTC()
	token := strings.Repeat("h", 43)
	server, err := NewServer(ServerConfig{Service: &serviceStub{}, Events: &eventRepositoryStub{}, Token: token, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	eventRequest := httptest.NewRequest(http.MethodGet, eventsPath+"?afterCursor=0&waitMillis=0", nil)
	eventRequest.Header.Set(authorizationHeader, "Bearer "+token)
	server.Handler().ServeHTTP(httptest.NewRecorder(), eventRequest)
	if health := requestServerHealth(t, server, token); !health.Agent.EventConnected {
		t.Fatal("fresh successful event heartbeat was not connected")
	}
	now = now.Add(eventConnectionTTL + time.Second)
	if health := requestServerHealth(t, server, token); health.Agent.EventConnected {
		t.Fatal("stale event heartbeat remained connected")
	}
}

func requestServerHealth(t *testing.T, server *Server, token string) usage.Health {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, rpcPrefix+methodGetHealth, bytes.NewBufferString(`{}`))
	request.Header.Set(authorizationHeader, "Bearer "+token)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	var envelope struct {
		Result usage.Health `json:"result"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	return envelope.Result
}
