package agent

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"cursor/internal/usage"
	usageService "cursor/internal/usage/service"
)

const (
	rpcPrefix           = "/v1/rpc/"
	eventsPath          = "/v1/events"
	authorizationHeader = "Authorization"
	maxRequestBody      = int64(1 << 20)
	serverReadTimeout   = 5 * time.Second
	serverWriteTimeout  = 30 * time.Second
	maxHeaderBytes      = 16 << 10
	eventConnectionTTL  = MaxEventWait + 10*time.Second
)

const (
	methodGetDashboard     = "GetUsageDashboard"
	methodListSessions     = "ListUsageSessions"
	methodListDailyRecords = "ListUsageDailyRecords"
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

type Service interface {
	GetDashboard(context.Context, usage.DashboardFilter) (usage.Dashboard, error)
	ListSessions(context.Context, usage.ListSessionsQuery) (usage.ListSessionsResult, error)
	ListDailyRecords(context.Context, usage.ListDailyRecordsQuery) (usage.ListDailyRecordsResult, error)
	StopScan(context.Context) (bool, error)
	GetSession(context.Context, string) (usage.SessionDetail, error)
	ListRequests(context.Context, usage.ListRequestsQuery) (usage.ListRequestsResult, error)
	GetRequest(context.Context, string) (usage.RequestDetail, error)
	GetArtifact(context.Context, usage.ArtifactQuery) (usage.ArtifactContent, error)
	Search(context.Context, usage.SearchQuery) (usage.SearchResults, error)
	GetSettings(context.Context) (usage.Settings, error)
	UpdateSettings(context.Context, usage.SettingsUpdate) (usage.Settings, error)
	RunScan(context.Context, usage.ScanRequest) (usageService.ScanSubmission, error)
	GetScanStatus(context.Context, string) (usageService.ScanSubmission, error)
	Export(context.Context, usage.ExportRequest) (usage.ExportResult, error)
	Delete(context.Context, usage.DeleteScope) (usage.DeleteResult, error)
	RemoveLegacyDatabase(context.Context) (usage.LegacyDatabaseRemoval, error)
	GetHealth(context.Context) (usage.Health, error)
	SetAgentEnabled(context.Context, bool) (usage.AgentControlResult, error)
	SetOTelEnabled(context.Context, bool) (usage.AgentControlResult, error)
	CheckPriceCatalogUpdate(context.Context) (usage.CatalogUpdateResult, error)
	UpdateCommunityPrices(context.Context) (usage.CommunityPriceUpdateResult, error)
}

type ServerConfig struct {
	Service Service
	Events  EventRepository
	Token   string
	Now     func() time.Time
	Context context.Context
}

type Server struct {
	tokenDigest        [32]byte
	http               *http.Server
	handler            http.Handler
	watcher            *EventWatcher
	now                func() time.Time
	cancel             context.CancelFunc
	lastEventHeartbeat atomic.Int64
}

type rpcHandler func(context.Context, []byte) (any, error)

type requestError struct{ cause error }

func (err *requestError) Error() string { return err.cause.Error() }
func (err *requestError) Unwrap() error { return err.cause }

func NewServer(config ServerConfig) (*Server, error) {
	if config.Service == nil {
		return nil, fmt.Errorf("usage agent service is required")
	}
	token, err := validateIPCToken(config.Token)
	if err != nil {
		return nil, err
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	if config.Context == nil {
		config.Context = context.Background()
	}
	baseContext, cancel := context.WithCancel(config.Context)
	server := &Server{tokenDigest: sha256.Sum256([]byte(token)), now: config.Now, cancel: cancel}
	if config.Events != nil {
		server.watcher, err = NewEventWatcher(EventWatcherConfig{Repository: config.Events})
		if err != nil {
			return nil, err
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc(rpcPrefix, server.rpcHandler(config.Service))
	mux.HandleFunc(eventsPath, server.eventsHandler)
	server.handler = mux
	server.http = &http.Server{
		Handler: mux, ReadHeaderTimeout: serverReadTimeout, ReadTimeout: serverReadTimeout,
		WriteTimeout: serverWriteTimeout, IdleTimeout: serverWriteTimeout, MaxHeaderBytes: maxHeaderBytes,
		BaseContext: func(net.Listener) context.Context { return baseContext },
	}
	return server, nil
}

func (server *Server) Handler() http.Handler { return server.handler }

func (server *Server) Serve(listener net.Listener) error {
	if listener == nil {
		return fmt.Errorf("usage agent listener is required")
	}
	err := server.http.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (server *Server) Shutdown(ctx context.Context) error {
	server.cancel()
	return server.http.Shutdown(ctx)
}

func (server *Server) rpcHandler(service Service) http.HandlerFunc {
	methods := rpcMethods(service, server.eventsConnected, server.now)
	return func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost {
			writeRPCError(writer, http.StatusMethodNotAllowed, "method_not_allowed")
			return
		}
		if !server.authorized(request) {
			writeRPCError(writer, http.StatusUnauthorized, "unauthorized")
			return
		}
		handler := methods[strings.TrimPrefix(request.URL.Path, rpcPrefix)]
		if handler == nil {
			writeRPCError(writer, http.StatusNotFound, "unknown_method")
			return
		}
		body, err := readRequestBody(writer, request)
		if err != nil {
			writeRequestError(writer, err)
			return
		}
		result, err := handler(request.Context(), body)
		if err != nil {
			var invalid *requestError
			if errors.As(err, &invalid) {
				writeRPCError(writer, http.StatusBadRequest, "invalid_request")
				return
			}
			writeRPCError(writer, http.StatusUnprocessableEntity, "operation_failed")
			return
		}
		writeJSON(writer, http.StatusOK, map[string]any{"result": result})
	}
}

func rpcMethods(service Service, eventConnected func() bool, now func() time.Time) map[string]rpcHandler {
	return map[string]rpcHandler{
		methodGetDashboard: invoke(service.GetDashboard), methodListSessions: invoke(service.ListSessions),
		methodListDailyRecords: invoke(service.ListDailyRecords),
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

func invoke[Request, Result any](operation func(context.Context, Request) (Result, error)) rpcHandler {
	return func(ctx context.Context, body []byte) (any, error) {
		var request Request
		if err := decodeStrict(body, &request); err != nil {
			return nil, &requestError{cause: err}
		}
		return operation(ctx, request)
	}
}

func invokeEmpty[Result any](operation func(context.Context) (Result, error)) rpcHandler {
	return func(ctx context.Context, body []byte) (any, error) {
		if err := decodeStrict(body, &struct{}{}); err != nil {
			return nil, &requestError{cause: err}
		}
		return operation(ctx)
	}
}

func invokeID[Result any](operation func(context.Context, string) (Result, error)) rpcHandler {
	return invoke(func(ctx context.Context, request idRequest) (Result, error) { return operation(ctx, request.ID) })
}

func invokeScope(operation func(context.Context, usage.DeleteScope) (usage.DeleteResult, error)) rpcHandler {
	return invoke(func(ctx context.Context, request scopeRequest) (usage.DeleteResult, error) {
		return operation(ctx, request.Scope)
	})
}

func invokeEnabled(operation func(context.Context, bool) (usage.AgentControlResult, error)) rpcHandler {
	return invoke(func(ctx context.Context, request enabledRequest) (usage.AgentControlResult, error) {
		if request.Enabled == nil {
			return usage.AgentControlResult{}, &requestError{cause: fmt.Errorf("enabled is required")}
		}
		return operation(ctx, *request.Enabled)
	})
}

func invokeHealth(operation func(context.Context) (usage.Health, error), events func() bool, now func() time.Time) rpcHandler {
	return invokeEmpty(func(ctx context.Context) (usage.Health, error) {
		health, err := operation(ctx)
		health.Agent.Running, health.Agent.IPCConnected, health.Agent.EventConnected = true, true, events()
		if health.GeneratedAt.IsZero() {
			health.GeneratedAt = now().UTC()
		}
		return health, err
	})
}

type idRequest struct {
	ID string `json:"id"`
}
type scopeRequest struct {
	Scope usage.DeleteScope `json:"scope"`
}
type enabledRequest struct {
	Enabled *bool `json:"enabled"`
}

func (server *Server) authorized(request *http.Request) bool {
	values := request.Header.Values(authorizationHeader)
	provided, validShape := "", len(values) == 1
	if validShape && strings.HasPrefix(values[0], "Bearer ") {
		provided = strings.TrimPrefix(values[0], "Bearer ")
		validShape = len(values[0]) == len("Bearer ")+43
	} else {
		validShape = false
	}
	digest := sha256.Sum256([]byte(provided))
	matched := subtle.ConstantTimeCompare(digest[:], server.tokenDigest[:]) == 1
	return validShape && matched
}

func (server *Server) eventsConnected() bool {
	last := server.lastEventHeartbeat.Load()
	if last == 0 {
		return false
	}
	age := server.now().UTC().Sub(time.Unix(0, last).UTC())
	return age >= 0 && age <= eventConnectionTTL
}

func readRequestBody(writer http.ResponseWriter, request *http.Request) ([]byte, error) {
	request.Body = http.MaxBytesReader(writer, request.Body, maxRequestBody)
	body, err := io.ReadAll(request.Body)
	if err != nil {
		return nil, err
	}
	if len(body) == 0 {
		return nil, fmt.Errorf("empty request body")
	}
	return body, nil
}
