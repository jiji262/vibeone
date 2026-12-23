package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"cursor/internal/usage"
	usageService "cursor/internal/usage/service"
)

const (
	clientTimeout       = 35 * time.Second
	maxRPCResponseBytes = int64(8 << 20)
)

type ClientConfig struct {
	Paths      IPCPaths
	Token      string
	HTTPClient *http.Client
	Now        func() time.Time
}

type Client struct {
	paths IPCPaths
	token string
	http  *http.Client
	now   func() time.Time
}

var _ Service = (*Client)(nil)

type RemoteError struct {
	Status int
	Code   string
}

func (err *RemoteError) Error() string {
	return fmt.Sprintf("usage agent request failed with status %d (%s)", err.Status, err.Code)
}

func NewClient(config ClientConfig) (*Client, error) {
	if err := config.Paths.validateEndpoint(); err != nil {
		return nil, err
	}
	if config.Token == "" {
		if err := config.Paths.validateToken(); err != nil {
			return nil, err
		}
	} else if _, err := validateIPCToken(config.Token); err != nil {
		return nil, err
	}
	if config.HTTPClient == nil {
		transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return DialIPC(ctx, config.Paths)
		}, DisableCompression: true}
		config.HTTPClient = &http.Client{Transport: transport, Timeout: clientTimeout}
	} else {
		copy := *config.HTTPClient
		if copy.Timeout <= 0 || copy.Timeout > clientTimeout {
			copy.Timeout = clientTimeout
		}
		config.HTTPClient = &copy
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	return &Client{paths: config.Paths, token: config.Token, http: config.HTTPClient, now: config.Now}, nil
}

func (client *Client) GetDashboard(ctx context.Context, filter usage.DashboardFilter) (usage.Dashboard, error) {
	return callRPC[usage.Dashboard](client, ctx, methodGetDashboard, filter)
}

func (client *Client) ListSessions(ctx context.Context, query usage.ListSessionsQuery) (usage.ListSessionsResult, error) {
	return callRPC[usage.ListSessionsResult](client, ctx, methodListSessions, query)
}

func (client *Client) ListDailyRecords(ctx context.Context, query usage.ListDailyRecordsQuery) (usage.ListDailyRecordsResult, error) {
	return callRPC[usage.ListDailyRecordsResult](client, ctx, methodListDailyRecords, query)
}

func (client *Client) GetAnnualSummary(ctx context.Context, query usage.AnnualSummaryQuery) (usage.AnnualSummary, error) {
	return callRPC[usage.AnnualSummary](client, ctx, methodGetAnnualSummary, query)
}

func (client *Client) StopScan(ctx context.Context) (bool, error) {
	return callRPC[bool](client, ctx, methodStopScan, struct{}{})
}

func (client *Client) GetSession(ctx context.Context, id string) (usage.SessionDetail, error) {
	return callRPC[usage.SessionDetail](client, ctx, methodGetSession, idRequest{ID: id})
}

func (client *Client) ListRequests(ctx context.Context, query usage.ListRequestsQuery) (usage.ListRequestsResult, error) {
	return callRPC[usage.ListRequestsResult](client, ctx, methodListRequests, query)
}

func (client *Client) GetRequest(ctx context.Context, id string) (usage.RequestDetail, error) {
	return callRPC[usage.RequestDetail](client, ctx, methodGetRequest, idRequest{ID: id})
}

func (client *Client) GetArtifact(ctx context.Context, query usage.ArtifactQuery) (usage.ArtifactContent, error) {
	return callRPC[usage.ArtifactContent](client, ctx, methodGetArtifact, query)
}

func (client *Client) Search(ctx context.Context, query usage.SearchQuery) (usage.SearchResults, error) {
	return callRPC[usage.SearchResults](client, ctx, methodSearch, query)
}

func (client *Client) GetSettings(ctx context.Context) (usage.Settings, error) {
	return callRPC[usage.Settings](client, ctx, methodGetSettings, struct{}{})
}

func (client *Client) UpdateSettings(ctx context.Context, update usage.SettingsUpdate) (usage.Settings, error) {
	return callRPC[usage.Settings](client, ctx, methodUpdateSettings, update)
}

func (client *Client) RunScan(ctx context.Context, request usage.ScanRequest) (usageService.ScanSubmission, error) {
	return callRPC[usageService.ScanSubmission](client, ctx, methodRunScan, request)
}

func (client *Client) GetScanStatus(ctx context.Context, queueToken string) (usageService.ScanSubmission, error) {
	return callRPC[usageService.ScanSubmission](client, ctx, methodGetScanStatus, idRequest{ID: queueToken})
}

func (client *Client) Export(ctx context.Context, request usage.ExportRequest) (usage.ExportResult, error) {
	return callRPC[usage.ExportResult](client, ctx, methodExport, request)
}

func (client *Client) Delete(ctx context.Context, scope usage.DeleteScope) (usage.DeleteResult, error) {
	return callRPC[usage.DeleteResult](client, ctx, methodDelete, newDeleteRPCRequest(scope))
}

func (client *Client) RemoveLegacyDatabase(ctx context.Context) (usage.LegacyDatabaseRemoval, error) {
	return callRPC[usage.LegacyDatabaseRemoval](client, ctx, methodRemoveLegacy, struct{}{})
}

type deleteScopeWire struct {
	Identities []string               `json:"identities"`
	Filter     *usage.DashboardFilter `json:"filter,omitempty"`
}

type deleteRPCRequest struct {
	Scope deleteScopeWire `json:"scope"`
}

func newDeleteRPCRequest(scope usage.DeleteScope) deleteRPCRequest {
	wire := deleteScopeWire{Identities: scope.Identities}
	if !emptyDeleteFilter(scope.Filter) {
		wire.Filter = &scope.Filter
	}
	return deleteRPCRequest{Scope: wire}
}

func emptyDeleteFilter(filter usage.DashboardFilter) bool {
	return filter.FromUTC.IsZero() && filter.ToUTC.IsZero() &&
		filter.Timezone == "" && filter.PricingMode == "" &&
		len(filter.Tools) == 0 && len(filter.ProvenanceSources) == 0 &&
		len(filter.Models) == 0 && len(filter.Projects) == 0 &&
		len(filter.Devices) == 0 && len(filter.Terminals) == 0 &&
		len(filter.CaptureLevels) == 0
}

func (client *Client) GetHealth(ctx context.Context) (usage.Health, error) {
	health, err := callRPC[usage.Health](client, ctx, methodGetHealth, struct{}{})
	if errors.Is(err, ErrUnavailable) {
		return disconnectedHealth(client.now()), nil
	}
	return health, err
}

func (client *Client) SetAgentEnabled(ctx context.Context, enabled bool) (usage.AgentControlResult, error) {
	return callRPC[usage.AgentControlResult](client, ctx, methodSetAgent, enabledRequest{Enabled: &enabled})
}

func (client *Client) SetOTelEnabled(ctx context.Context, enabled bool) (usage.AgentControlResult, error) {
	return callRPC[usage.AgentControlResult](client, ctx, methodSetOTel, enabledRequest{Enabled: &enabled})
}

func (client *Client) CheckPriceCatalogUpdate(ctx context.Context) (usage.CatalogUpdateResult, error) {
	return callRPC[usage.CatalogUpdateResult](client, ctx, methodCheckPrice, struct{}{})
}

func (client *Client) UpdateCommunityPrices(ctx context.Context) (usage.CommunityPriceUpdateResult, error) {
	return callRPC[usage.CommunityPriceUpdateResult](client, ctx, methodUpdateCommunity, struct{}{})
}

func (client *Client) WatchUsageEvents(ctx context.Context, after string, wait time.Duration) (EventBatch, error) {
	if _, err := parseEventCursor(after); err != nil || wait < 0 || wait > MaxEventWait {
		return EventBatch{}, fmt.Errorf("invalid usage event watch request")
	}
	query := url.Values{"afterCursor": {after}, "waitMillis": {strconv.FormatInt(wait.Milliseconds(), 10)}}
	return getRPC[EventBatch](client, ctx, eventsPath+"?"+query.Encode())
}

func callRPC[Result any](client *Client, ctx context.Context, method string, request any) (Result, error) {
	var zero Result
	body, err := json.Marshal(request)
	if err != nil {
		return zero, fmt.Errorf("encode usage agent request: %w", err)
	}
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://usage-agent"+rpcPrefix+method, bytes.NewReader(body))
	if err != nil {
		return zero, err
	}
	return doRPC[Result](client, httpRequest)
}

func getRPC[Result any](client *Client, ctx context.Context, path string) (Result, error) {
	var zero Result
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://usage-agent"+path, nil)
	if err != nil {
		return zero, err
	}
	return doRPC[Result](client, request)
}

func doRPC[Result any](client *Client, request *http.Request) (Result, error) {
	var zero Result
	token, err := client.authToken()
	if err != nil {
		return zero, unavailable(err)
	}
	request.Header.Set(authorizationHeader, "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	response, err := client.http.Do(request)
	if err != nil {
		if request.Context().Err() != nil {
			return zero, request.Context().Err()
		}
		return zero, unavailable(err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxRPCResponseBytes+1))
	if err != nil {
		return zero, unavailable(err)
	}
	if int64(len(data)) > maxRPCResponseBytes {
		return zero, fmt.Errorf("usage agent response is too large")
	}
	return decodeRPCResponse[Result](response.StatusCode, data)
}

func decodeRPCResponse[Result any](status int, data []byte) (Result, error) {
	var envelope struct {
		Result Result `json:"result"`
		Error  *struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	var zero Result
	if err := decodeStrict(data, &envelope); err != nil {
		return zero, fmt.Errorf("decode usage agent response: %w", err)
	}
	if status != http.StatusOK {
		code := "remote_error"
		if envelope.Error != nil && envelope.Error.Code != "" {
			code = envelope.Error.Code
		}
		if status == http.StatusServiceUnavailable {
			return zero, unavailable(&RemoteError{Status: status, Code: code})
		}
		return zero, &RemoteError{Status: status, Code: code}
	}
	return envelope.Result, nil
}

func (client *Client) authToken() (string, error) {
	if client.token != "" {
		return client.token, nil
	}
	return ReadIPCToken(client.paths)
}

func unavailable(cause error) error { return &UnavailableError{Cause: cause} }
