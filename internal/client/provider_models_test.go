package client

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDiscoverProviderModelsEndToEnd(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/v1/models" {
			t.Errorf("unexpected path %q", request.URL.Path)
		}
		if got := request.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("authorization = %q", got)
		}
		if got := request.Header.Get("x-api-key"); got != "" {
			t.Errorf("unexpected x-api-key = %q", got)
		}
		fmt.Fprint(writer, `{"data":[{"id":"model-b"},{"id":"model-a"}]}`)
	}))
	defer server.Close()

	result, err := (&ProxyService{}).DiscoverProviderModels(ProviderModelDiscoveryRequest{
		Type:    "openai",
		BaseURL: server.URL,
		APIKey:  "test-key",
	})
	if err != nil {
		t.Fatalf("discover provider models: %v", err)
	}
	if result.Endpoint != server.URL+"/v1/models" {
		t.Fatalf("endpoint = %q", result.Endpoint)
	}
	if len(result.Models) != 2 || result.Models[0].ID != "model-a" || result.Models[1].ID != "model-b" {
		t.Fatalf("unexpected models: %#v", result.Models)
	}
}

func TestDiscoverProviderModelsFallsBackForClaudeRelayOpenAIRoute(t *testing.T) {
	requests := make([]string, 0, 2)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requests = append(requests, request.URL.Path)
		switch request.URL.Path {
		case "/openai/v1/models":
			http.NotFound(writer, request)
		case "/api/v1/models":
			writer.Header().Set("Content-Type", "application/json")
			fmt.Fprint(writer, `{"data":[{"id":"claude-fable-5"}]}`)
		default:
			t.Errorf("unexpected path %q", request.URL.Path)
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()

	result, err := (&ProxyService{}).DiscoverProviderModels(ProviderModelDiscoveryRequest{
		Type:    "openai",
		BaseURL: server.URL + "/openai",
		APIKey:  "test-key",
	})
	if err != nil {
		t.Fatalf("discover provider models: %v", err)
	}
	if result.Endpoint != server.URL+"/api/v1/models" {
		t.Fatalf("endpoint = %q", result.Endpoint)
	}
	if len(result.Models) != 1 || result.Models[0].ID != "claude-fable-5" {
		t.Fatalf("unexpected models: %#v", result.Models)
	}
	if got := strings.Join(requests, ","); got != "/openai/v1/models,/api/v1/models" {
		t.Fatalf("requests = %q", got)
	}
}

func TestDiscoverProviderModelsDoesNotFallbackFromExplicitModelsURL(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requests++
		http.NotFound(writer, request)
	}))
	defer server.Close()

	_, err := (&ProxyService{}).DiscoverProviderModels(ProviderModelDiscoveryRequest{
		Type:      "openai",
		BaseURL:   server.URL + "/openai",
		ModelsURL: server.URL + "/catalog/models",
		APIKey:    "test-key",
	})
	if err == nil {
		t.Fatal("expected discovery error")
	}
	if requests != 1 {
		t.Fatalf("expected one explicit request, got %d", requests)
	}
}

func TestProviderModelsEndpoint(t *testing.T) {
	tests := []struct {
		name      string
		provider  string
		baseURL   string
		modelsURL string
		want      string
		wantErr   bool
	}{
		{name: "root adds v1", provider: "openai", baseURL: "https://api.example.com", want: "https://api.example.com/v1/models"},
		{name: "keeps path prefix", provider: "openai", baseURL: "https://api.example.com/proxy/openai", want: "https://api.example.com/proxy/openai/v1/models"},
		{name: "keeps version", provider: "openai", baseURL: "https://api.example.com/v4/", want: "https://api.example.com/v4/models"},
		{name: "keeps complete models endpoint", provider: "openai", baseURL: "https://api.example.com/proxy/v1/models?tenant=a", want: "https://api.example.com/proxy/v1/models?tenant=a"},
		{name: "strips responses endpoint", provider: "openai", baseURL: "https://api.example.com/v1/responses", want: "https://api.example.com/v1/models"},
		{name: "strips chat endpoint", provider: "openai", baseURL: "https://api.example.com/v4/chat/completions?ignored=yes", want: "https://api.example.com/v4/models"},
		{name: "strips prefixed chat endpoint", provider: "openai", baseURL: "https://api.example.com/proxy/v1/chat/completions", want: "https://api.example.com/proxy/v1/models"},
		{name: "strips anthropic endpoint", provider: "anthropic", baseURL: "https://api.example.com/api/v1/messages", want: "https://api.example.com/api/v1/models"},
		{name: "uses override", provider: "openai", baseURL: "https://api.example.com", modelsURL: "https://models.example.com/catalog?tenant=a", want: "https://models.example.com/catalog?tenant=a"},
		{name: "rejects non-http", provider: "openai", baseURL: "file:///tmp/models", wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := providerModelsEndpoint(test.provider, test.baseURL, test.modelsURL)
			if test.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("providerModelsEndpoint: %v", err)
			}
			if got != test.want {
				t.Fatalf("got %q, want %q", got, test.want)
			}
		})
	}
}

func TestFetchOpenAIProviderModelsHeadersDedupesAndSorts(t *testing.T) {
	const apiKey = "openai-secret"
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet || request.URL.Path != "/v1/models" {
			t.Errorf("unexpected request %s %s", request.Method, request.URL.String())
		}
		if got := request.Header.Get("Authorization"); got != "Bearer "+apiKey {
			t.Errorf("authorization = %q", got)
		}
		if got := request.Header.Get("X-Tenant"); got != "tenant-a" {
			t.Errorf("X-Tenant = %q", got)
		}
		writer.Header().Set("Content-Type", "application/json")
		fmt.Fprint(writer, `{"data":[{"id":"z-model","owned_by":"z-owner"},{"id":"a-model","display_name":"Alpha"},{"id":"z-model","display_name":"Duplicate"},{"id":""}]}`)
	}))
	defer server.Close()

	models, err := fetchProviderModelPages(context.Background(), server.Client(), "openai", server.URL+"/v1/models", apiKey, map[string]string{"X-Tenant": "tenant-a"})
	if err != nil {
		t.Fatalf("fetch models: %v", err)
	}
	if len(models) != 2 {
		t.Fatalf("expected two unique models, got %#v", models)
	}
	if models[0].ID != "a-model" || models[0].DisplayName != "Alpha" {
		t.Fatalf("unexpected first model: %#v", models[0])
	}
	if models[1].ID != "z-model" || models[1].DisplayName != "z-model" || models[1].OwnedBy != "z-owner" {
		t.Fatalf("unexpected second model: %#v", models[1])
	}
}

func TestFetchAnthropicProviderModelsPaginatesAndAllowsHeaderOverrides(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requests++
		if got := request.Header.Get("x-api-key"); got != "custom-key" {
			t.Errorf("x-api-key = %q", got)
		}
		if got := request.Header.Get("Authorization"); got != "Bearer original-key" {
			t.Errorf("authorization = %q", got)
		}
		if got := request.Header.Get("anthropic-version"); got != "custom-version" {
			t.Errorf("anthropic-version = %q", got)
		}
		writer.Header().Set("Content-Type", "application/json")
		switch requests {
		case 1:
			if got := request.URL.Query().Get("after_id"); got != "" {
				t.Errorf("first after_id = %q", got)
			}
			fmt.Fprint(writer, `{"data":[{"id":"claude-z","display_name":"Zulu"}],"has_more":true,"last_id":"cursor-1"}`)
		case 2:
			if got := request.URL.Query().Get("after_id"); got != "cursor-1" {
				t.Errorf("second after_id = %q", got)
			}
			fmt.Fprint(writer, `{"data":[{"id":"claude-a","display_name":"Alpha"}],"has_more":false}`)
		default:
			t.Errorf("unexpected request %d", requests)
			fmt.Fprint(writer, `{"data":[]}`)
		}
	}))
	defer server.Close()

	models, err := fetchProviderModelPages(context.Background(), server.Client(), "anthropic", server.URL+"/v1/models?limit=100", "original-key", map[string]string{
		"x-api-key":         "custom-key",
		"anthropic-version": "custom-version",
	})
	if err != nil {
		t.Fatalf("fetch models: %v", err)
	}
	if requests != 2 {
		t.Fatalf("expected two pages, got %d", requests)
	}
	if len(models) != 2 || models[0].ID != "claude-a" || models[1].ID != "claude-z" {
		t.Fatalf("unexpected sorted models: %#v", models)
	}
}

func TestFetchProviderModelPageReportsSafeErrors(t *testing.T) {
	t.Run("redacts credentials from status error", func(t *testing.T) {
		const apiKey = "top-secret-key"
		const headerSecret = "tenant-secret"
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			writer.WriteHeader(http.StatusUnauthorized)
			fmt.Fprintf(writer, `{"error":{"message":"credential %s and %s rejected"}}`, apiKey, headerSecret)
		}))
		defer server.Close()

		_, err := fetchProviderModelPage(context.Background(), server.Client(), "openai", server.URL, apiKey, map[string]string{"X-Tenant-Token": headerSecret})
		if err == nil {
			t.Fatal("expected status error")
		}
		if strings.Contains(err.Error(), apiKey) || strings.Contains(err.Error(), headerSecret) || !strings.Contains(err.Error(), "[REDACTED]") {
			t.Fatalf("unsafe error: %v", err)
		}
	})

	t.Run("rejects invalid JSON", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			fmt.Fprint(writer, "not-json")
		}))
		defer server.Close()

		_, err := fetchProviderModelPage(context.Background(), server.Client(), "openai", server.URL, "key", nil)
		if err == nil || !strings.Contains(err.Error(), "JSON") {
			t.Fatalf("expected JSON error, got %v", err)
		}
	})

	t.Run("rejects oversized response", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			_, _ = writer.Write(make([]byte, providerModelDiscoveryMaxBodyBytes+1))
		}))
		defer server.Close()

		_, err := fetchProviderModelPage(context.Background(), server.Client(), "openai", server.URL, "key", nil)
		if err == nil || !strings.Contains(err.Error(), "过大") {
			t.Fatalf("expected response size error, got %v", err)
		}
	})
}

func TestFetchAnthropicProviderModelsRejectsInvalidPagination(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		fmt.Fprint(writer, `{"data":[],"has_more":true,"last_id":""}`)
	}))
	defer server.Close()

	_, err := fetchProviderModelPages(context.Background(), server.Client(), "anthropic", server.URL, "key", nil)
	if err == nil || !strings.Contains(err.Error(), "分页响应无效") {
		t.Fatalf("expected pagination error, got %v", err)
	}
}

func TestProviderDiscoveryHeaders(t *testing.T) {
	headers, err := providerDiscoveryHeaders(true, `{"X-Test":"ok"}`)
	if err != nil {
		t.Fatalf("parse headers: %v", err)
	}
	if headers["X-Test"] != "ok" {
		t.Fatalf("unexpected headers: %#v", headers)
	}
	if _, err := providerDiscoveryHeaders(true, `{"X-Test":1}`); err == nil {
		t.Fatal("expected non-string header value error")
	}
	if _, err := providerDiscoveryHeaders(true, `{"":"value"}`); err == nil {
		t.Fatal("expected empty header name error")
	}
}
