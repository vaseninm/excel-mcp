package relay

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOriginPolicyAllowsOnlyExactConfiguredBrowserOrigins(t *testing.T) {
	policy, err := newOriginPolicy("", []string{"http://127.0.0.1:5173"})
	if err != nil {
		t.Fatalf("newOriginPolicy: %v", err)
	}
	calls := 0
	handler := policy.wrap(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		calls++
		response.WriteHeader(http.StatusAccepted)
	}))

	for name, origin := range map[string]string{
		"production":  DefaultProductionOrigin,
		"development": "http://127.0.0.1:5173",
	} {
		t.Run(name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/v1/events", nil)
			request.Header.Set("Origin", origin)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusAccepted {
				t.Fatalf("status = %d, want 202", response.Code)
			}
			if response.Header().Get("Access-Control-Allow-Origin") != origin {
				t.Fatalf("allow origin = %q, want %q", response.Header().Get("Access-Control-Allow-Origin"), origin)
			}
			if response.Header().Get("Vary") != "Origin" {
				t.Fatalf("Vary = %q, want Origin", response.Header().Get("Vary"))
			}
		})
	}

	request := httptest.NewRequest(http.MethodGet, "/v1/events", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusAccepted || response.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("non-browser response = %d headers %v", response.Code, response.Header())
	}
	if calls != 3 {
		t.Fatalf("application calls = %d, want 3", calls)
	}
}

func TestOriginPolicyRejectsMissingMultiplicityAndNearMatches(t *testing.T) {
	policy, err := newOriginPolicy("", nil)
	if err != nil {
		t.Fatalf("newOriginPolicy: %v", err)
	}
	calls := 0
	handler := policy.wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls++ }))

	tests := map[string]func(*http.Request){
		"different port":   func(request *http.Request) { request.Header.Set("Origin", "https://localhost:3001") },
		"different scheme": func(request *http.Request) { request.Header.Set("Origin", "http://localhost:3000") },
		"trailing slash":   func(request *http.Request) { request.Header.Set("Origin", "https://localhost:3000/") },
		"null":             func(request *http.Request) { request.Header.Set("Origin", "null") },
		"empty":            func(request *http.Request) { request.Header["Origin"] = []string{""} },
		"multiple": func(request *http.Request) {
			request.Header["Origin"] = []string{DefaultProductionOrigin, "https://evil.test"}
		},
	}
	for name, prepare := range tests {
		t.Run(name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/health", nil)
			prepare(request)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403", response.Code)
			}
			if response.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Fatalf("forbidden response reflected origin: %v", response.Header())
			}
			if response.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("forbidden Cache-Control = %q", response.Header().Get("Cache-Control"))
			}
		})
	}
	if calls != 0 {
		t.Fatalf("forbidden requests reached application %d times", calls)
	}
}

func TestOriginPolicyHandlesConstrainedPreflightBeforeAuthentication(t *testing.T) {
	policy, err := newOriginPolicy("", []string{"http://127.0.0.1:5173"})
	if err != nil {
		t.Fatalf("newOriginPolicy: %v", err)
	}
	calls := 0
	handler := policy.wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls++ }))

	request := httptest.NewRequest(http.MethodOptions, "/v1/results", nil)
	request.Header.Set("Origin", "http://127.0.0.1:5173")
	request.Header.Set("Access-Control-Request-Method", http.MethodPost)
	request.Header.Set("Access-Control-Request-Headers", "content-type, authorization")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("preflight status = %d body %q", response.Code, response.Body.String())
	}
	if response.Header().Get("Access-Control-Allow-Origin") != "http://127.0.0.1:5173" ||
		response.Header().Get("Access-Control-Allow-Methods") != corsAllowedMethods ||
		response.Header().Get("Access-Control-Allow-Headers") != corsAllowedHeaders {
		t.Fatalf("preflight headers = %v", response.Header())
	}
	if calls != 0 {
		t.Fatalf("preflight reached application %d times", calls)
	}

	for name, testCase := range map[string]struct {
		method  string
		headers string
	}{
		"method": {method: http.MethodDelete},
		"header": {method: http.MethodPost, headers: "X-Relay-Secret"},
	} {
		t.Run(name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodOptions, "/v1/results", nil)
			request.Header.Set("Origin", DefaultProductionOrigin)
			request.Header.Set("Access-Control-Request-Method", testCase.method)
			if testCase.headers != "" {
				request.Header.Set("Access-Control-Request-Headers", testCase.headers)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403", response.Code)
			}
		})
	}
}

func TestAppendVaryPreservesExistingFieldsWithoutDuplicates(t *testing.T) {
	header := http.Header{"Vary": []string{"Accept-Encoding, Origin"}}
	appendVary(header, "origin")
	appendVary(header, "Access-Control-Request-Method")
	if got := header.Values("Vary"); len(got) != 2 || got[0] != "Accept-Encoding, Origin" || got[1] != "Access-Control-Request-Method" {
		t.Fatalf("Vary = %v", got)
	}
}
