package relay

import (
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

const (
	corsAllowedMethods = "GET, HEAD, POST"
	corsAllowedHeaders = "Authorization, Content-Type"
)

type originPolicy struct {
	allowed map[string]struct{}
}

func newOriginPolicy(production string, development []string) (*originPolicy, error) {
	if production == "" {
		production = DefaultProductionOrigin
	}
	allowed := make(map[string]struct{}, 1+len(development))
	if err := validateOrigin(production, false); err != nil {
		return nil, err
	}
	allowed[production] = struct{}{}
	for _, candidate := range development {
		if err := validateOrigin(candidate, true); err != nil {
			return nil, err
		}
		allowed[candidate] = struct{}{}
	}
	return &originPolicy{allowed: allowed}, nil
}

func validateOrigin(origin string, allowHTTP bool) error {
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.User != nil || parsed.Opaque != "" || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return fmt.Errorf("%w: %q must be an absolute origin without path, credentials, query, or fragment", ErrInvalidOrigin, origin)
	}
	if parsed.Scheme != "https" && (!allowHTTP || parsed.Scheme != "http") {
		return fmt.Errorf("%w: %q must use HTTPS%s", ErrInvalidOrigin, origin, map[bool]string{true: " or HTTP in development"}[allowHTTP])
	}
	if parsed.String() != origin || strings.Contains(origin, "*") {
		return fmt.Errorf("%w: %q is not an exact canonical origin", ErrInvalidOrigin, origin)
	}
	return nil
}

func (policy *originPolicy) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		origin, present := requestOrigin(request)
		if !present {
			next.ServeHTTP(response, request)
			return
		}
		appendVary(response.Header(), "Origin")
		if _, ok := policy.allowed[origin]; !ok {
			rejectOrigin(response)
			return
		}
		response.Header().Set("Access-Control-Allow-Origin", origin)
		if request.Method == http.MethodOptions && request.Header.Get("Access-Control-Request-Method") != "" {
			policy.servePreflight(response, request)
			return
		}
		next.ServeHTTP(response, request)
	})
}

func (policy *originPolicy) servePreflight(response http.ResponseWriter, request *http.Request) {
	method := request.Header.Get("Access-Control-Request-Method")
	if method != http.MethodGet && method != http.MethodHead && method != http.MethodPost {
		rejectOrigin(response)
		return
	}
	requestedHeaders, ok := parseRequestedHeaders(request.Header.Values("Access-Control-Request-Headers"))
	if !ok {
		rejectOrigin(response)
		return
	}
	appendVary(response.Header(), "Access-Control-Request-Method")
	appendVary(response.Header(), "Access-Control-Request-Headers")
	response.Header().Set("Access-Control-Allow-Methods", corsAllowedMethods)
	if len(requestedHeaders) > 0 {
		response.Header().Set("Access-Control-Allow-Headers", corsAllowedHeaders)
	}
	response.Header().Set("Access-Control-Max-Age", "300")
	response.WriteHeader(http.StatusNoContent)
}

func requestOrigin(request *http.Request) (string, bool) {
	values := request.Header.Values("Origin")
	if len(values) == 0 {
		return "", false
	}
	if len(values) != 1 || values[0] == "" {
		return "", true
	}
	return values[0], true
}

func parseRequestedHeaders(values []string) ([]string, bool) {
	if len(values) == 0 {
		return nil, true
	}
	requested := make(map[string]struct{})
	for _, value := range values {
		for _, field := range strings.Split(value, ",") {
			field = strings.ToLower(strings.TrimSpace(field))
			if field == "" {
				return nil, false
			}
			if field != "authorization" && field != "content-type" {
				return nil, false
			}
			requested[field] = struct{}{}
		}
	}
	headers := make([]string, 0, len(requested))
	for header := range requested {
		headers = append(headers, header)
	}
	sort.Strings(headers)
	return headers, true
}

func appendVary(header http.Header, value string) {
	for _, existing := range header.Values("Vary") {
		for _, field := range strings.Split(existing, ",") {
			if strings.EqualFold(strings.TrimSpace(field), value) {
				return
			}
		}
	}
	header.Add("Vary", value)
}

func rejectOrigin(response http.ResponseWriter) {
	response.Header().Set("Cache-Control", "no-store")
	response.Header().Set("X-Content-Type-Options", "nosniff")
	http.Error(response, "browser origin forbidden", http.StatusForbidden)
}
