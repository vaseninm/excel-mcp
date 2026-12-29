package mcpserver

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"excel-mcp/internal/protocol"
	"excel-mcp/internal/relay"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	defaultRelayResponseLimit = int64(8 << 20)
	defaultRelayHTTPTimeout   = 35 * time.Second
	relayIdentifierBytes      = 16
)

var ErrInvalidRelayClientConfig = errors.New("invalid MCP relay client configuration")

type RelayClientConfig struct {
	Endpoint            string
	BearerSecret        string
	Authorizer          RequestAuthorizer
	ClientConnectionID  string
	ClientLabel         string
	HTTPClient          *http.Client
	Random              io.Reader
	MaxResponseBytes    int64
	ClientLeaseInterval time.Duration
}

// RequestAuthorizer applies a credential without exposing it to RelayClient.
type RequestAuthorizer interface {
	Authorize(*http.Request)
}

type staticBearerAuthorizer struct{ secret []byte }

func (authorizer *staticBearerAuthorizer) Authorize(request *http.Request) {
	request.Header.Set("Authorization", "Bearer "+string(authorizer.secret))
}

// RelayClient sends commands already resolved to an explicit workbook session.
// It intentionally owns no selected-workbook state; ClientConnection owns that
// state for one stdio connection.
type RelayClient struct {
	endpoint            string
	authorizer          RequestAuthorizer
	clientConnectionID  string
	clientLabel         string
	httpClient          *http.Client
	randomMu            sync.Mutex
	random              io.Reader
	maxResponseBytes    int64
	clientLeaseInterval time.Duration
}

func NewRelayClient(config RelayClientConfig) (*RelayClient, error) {
	base, err := prepareRelayClient(config)
	if err != nil {
		return nil, err
	}
	if !mcpWireIdentifier(config.ClientConnectionID) {
		return nil, fmt.Errorf("%w: invalid client connection id", ErrInvalidRelayClientConfig)
	}
	return base.client(config.ClientConnectionID), nil
}

type relayClientBase struct {
	endpoint            string
	authorizer          RequestAuthorizer
	httpClient          *http.Client
	random              io.Reader
	maxResponseBytes    int64
	clientLabel         string
	clientLeaseInterval time.Duration
}

func prepareRelayClient(config RelayClientConfig) (*relayClientBase, error) {
	if !relay.ValidClientLabel(config.ClientLabel) {
		return nil, fmt.Errorf("%w: invalid informational client label", ErrInvalidRelayClientConfig)
	}
	endpoint, err := ValidateRelayEndpoint(config.Endpoint)
	if err != nil {
		return nil, err
	}
	if config.Authorizer != nil && config.BearerSecret != "" {
		return nil, fmt.Errorf("%w: configure exactly one request authorizer", ErrInvalidRelayClientConfig)
	}
	if config.Authorizer == nil {
		if config.BearerSecret == "" || strings.ContainsAny(config.BearerSecret, " \t\r\n") {
			return nil, fmt.Errorf("%w: bearer secret is required", ErrInvalidRelayClientConfig)
		}
		config.Authorizer = &staticBearerAuthorizer{secret: []byte(config.BearerSecret)}
	}
	if config.MaxResponseBytes < 0 {
		return nil, fmt.Errorf("%w: response limit cannot be negative", ErrInvalidRelayClientConfig)
	}
	if config.MaxResponseBytes == 0 {
		config.MaxResponseBytes = defaultRelayResponseLimit
	}
	if config.ClientLeaseInterval < 0 {
		return nil, fmt.Errorf("%w: client lease interval cannot be negative", ErrInvalidRelayClientConfig)
	}
	if config.ClientLeaseInterval == 0 {
		config.ClientLeaseInterval = relay.ClientLeaseTTL / 3
	}
	if config.Random == nil {
		config.Random = rand.Reader
	}
	httpClient := cloneHTTPClient(config.HTTPClient)
	return &relayClientBase{
		endpoint: endpoint, authorizer: config.Authorizer, httpClient: httpClient,
		random: config.Random, maxResponseBytes: config.MaxResponseBytes,
		clientLabel: config.ClientLabel, clientLeaseInterval: config.ClientLeaseInterval,
	}, nil
}

func (base *relayClientBase) client(clientConnectionID string) *RelayClient {
	return &RelayClient{
		endpoint: base.endpoint, authorizer: base.authorizer, clientConnectionID: clientConnectionID,
		clientLabel: base.clientLabel, httpClient: base.httpClient, random: base.random,
		maxResponseBytes: base.maxResponseBytes, clientLeaseInterval: base.clientLeaseInterval,
	}
}

func (client *RelayClient) applyClientMetadata(request *http.Request) {
	request.Header.Set(relay.ClientIDHeader, client.clientConnectionID)
	request.Header.Set(relay.ClientLabelHeader, client.clientLabel)
}

func (client *RelayClient) RenewLease(ctx context.Context) error {
	if client == nil {
		return ErrInvalidRelayClientConfig
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, client.endpoint+relay.ClientHeartbeatPath, nil)
	if err != nil {
		return err
	}
	client.authorizer.Authorize(request)
	client.applyClientMetadata(request)
	response, err := client.httpClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		return fmt.Errorf("relay client lease returned HTTP %d", response.StatusCode)
	}
	return nil
}

func (base *relayClientBase) register(ctx context.Context) (string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, base.endpoint+relay.ClientsPath, nil)
	if err != nil {
		return "", fmt.Errorf("create relay client registration: %w", err)
	}
	base.authorizer.Authorize(request)
	request.Header.Set("Accept", "application/json")
	if base.clientLabel != "" {
		request.Header.Set(relay.ClientLabelHeader, base.clientLabel)
	}
	response, err := base.httpClient.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New("the local Excel relay is unavailable")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("relay client registration returned HTTP %d", response.StatusCode)
	}
	body, err := readBoundedResponse(response.Body, base.maxResponseBytes)
	if err != nil || protocol.ValidateClientRegistration(body) != nil {
		return "", errors.New("the local Excel relay returned an invalid client registration")
	}
	var registration struct {
		Version            string `json:"version"`
		ClientConnectionID string `json:"client_connection_id"`
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&registration); err != nil || !mcpWireIdentifier(registration.ClientConnectionID) {
		return "", errors.New("the local Excel relay returned an invalid client registration")
	}
	return registration.ClientConnectionID, nil
}

func cloneHTTPClient(source *http.Client) *http.Client {
	if source == nil {
		source = &http.Client{Timeout: defaultRelayHTTPTimeout}
	}
	clone := *source
	clone.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if clone.Timeout == 0 {
		clone.Timeout = defaultRelayHTTPTimeout
	}
	return &clone
}

// ValidateRelayEndpoint returns a normalized loopback HTTPS origin.
func ValidateRelayEndpoint(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || (parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Port() == "" {
		return "", fmt.Errorf("%w: relay endpoint must be an HTTPS origin with an explicit port", ErrInvalidRelayClientConfig)
	}
	hostname := parsed.Hostname()
	ip := net.ParseIP(hostname)
	if hostname != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return "", fmt.Errorf("%w: relay endpoint must be loopback", ErrInvalidRelayClientConfig)
	}
	return strings.TrimSuffix(parsed.String(), "/"), nil
}

// Handler returns a low-level MCP handler for one Add-in-dispatched tool.
// RegisterTools remains responsible for schema-first publication/validation.
func (client *RelayClient) Handler(tool string) (mcp.ToolHandler, error) {
	if client == nil {
		return nil, fmt.Errorf("%w: nil relay client", ErrInvalidRelayClientConfig)
	}
	if !addinTool(tool) {
		return nil, fmt.Errorf("%w: %q is not an Add-in tool", ErrInvalidRelayClientConfig, tool)
	}
	return func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if request == nil || request.Params == nil {
			return nil, errors.New("proxy tool: missing MCP request parameters")
		}
		arguments := append(json.RawMessage(nil), request.Params.Arguments...)
		session, ok := explicitSession(arguments)
		if !ok {
			return workbookNotSelectedError(), nil
		}
		return client.Submit(ctx, tool, relay.SessionID(session), arguments)
	}, nil
}

// ListWorkbooksHandler exposes the safe relay-local session listing without
// contacting Excel or introducing selected-workbook state.
func (client *RelayClient) ListWorkbooksHandler() mcp.ToolHandler {
	return func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if request == nil || request.Params == nil {
			return nil, errors.New("list workbooks: missing MCP request parameters")
		}
		return client.ListWorkbooks(ctx)
	}
}

func (client *RelayClient) ListWorkbooks(ctx context.Context) (*mcp.CallToolResult, error) {
	if client == nil {
		return nil, fmt.Errorf("%w: nil relay client", ErrInvalidRelayClientConfig)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, client.endpoint+relay.SessionsPath, nil)
	if err != nil {
		return nil, fmt.Errorf("create relay session request: %w", err)
	}
	client.authorizer.Authorize(request)
	client.applyClientMetadata(request)
	request.Header.Set("Accept", "application/json")
	response, err := client.httpClient.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return relayUnavailableError(), nil
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return relayHTTPError(response.StatusCode), nil
	}
	body, err := readBoundedResponse(response.Body, client.maxResponseBytes)
	if err != nil {
		return mcpToolError("OFFICEJS_ERROR", "the local Excel relay returned an invalid session listing"), nil
	}
	var listing struct {
		Version  string                 `json:"version"`
		Sessions []relay.ControlSession `json:"sessions"`
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&listing); err != nil || listing.Version != protocol.CurrentVersion || listing.Sessions == nil {
		return mcpToolError("OFFICEJS_ERROR", "the local Excel relay returned an invalid session listing"), nil
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return mcpToolError("OFFICEJS_ERROR", "the local Excel relay returned an invalid session listing"), nil
	}
	seen := make(map[relay.SessionID]struct{}, len(listing.Sessions))
	for _, session := range listing.Sessions {
		if !mcpWireIdentifier(string(session.Session)) || strings.TrimSpace(session.Name) == "" || strings.TrimSpace(session.ActiveSheet) == "" {
			return mcpToolError("OFFICEJS_ERROR", "the local Excel relay returned an invalid session listing"), nil
		}
		if _, duplicate := seen[session.Session]; duplicate {
			return mcpToolError("OFFICEJS_ERROR", "the local Excel relay returned an invalid session listing"), nil
		}
		seen[session.Session] = struct{}{}
	}
	canonical, structured, err := decodeStructuredObject(body)
	if err != nil {
		return mcpToolError("OFFICEJS_ERROR", "the local Excel relay returned an invalid session listing"), nil
	}
	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: string(canonical)}},
		StructuredContent: structured,
	}, nil
}

// ValidateSession verifies that a workbook session is currently connected.
func (client *RelayClient) ValidateSession(ctx context.Context, session relay.SessionID) (*mcp.CallToolResult, error) {
	if client == nil || !mcpWireIdentifier(string(session)) {
		return workbookUnknownError(), nil
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, client.endpoint+relay.SessionsPath+"/"+url.PathEscape(string(session)), nil)
	if err != nil {
		return nil, fmt.Errorf("create relay session validation request: %w", err)
	}
	client.authorizer.Authorize(request)
	client.applyClientMetadata(request)
	request.Header.Set("Accept", "application/json")
	response, err := client.httpClient.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return relayUnavailableError(), nil
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return relayHTTPError(response.StatusCode), nil
	}
	body, err := readBoundedResponse(response.Body, client.maxResponseBytes)
	if err != nil {
		return mcpToolError("OFFICEJS_ERROR", "the local Excel relay returned an invalid workbook session"), nil
	}
	var validation struct {
		Version  string               `json:"version"`
		Workbook relay.ControlSession `json:"workbook"`
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&validation); err != nil || validation.Version != protocol.CurrentVersion || validateRelayControlSession(validation.Workbook) != nil || validation.Workbook.Session != session {
		return mcpToolError("OFFICEJS_ERROR", "the local Excel relay returned an invalid workbook session"), nil
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return mcpToolError("OFFICEJS_ERROR", "the local Excel relay returned an invalid workbook session"), nil
	}
	canonical, structured, err := decodeStructuredObject(body)
	if err != nil {
		return mcpToolError("OFFICEJS_ERROR", "the local Excel relay returned an invalid workbook session"), nil
	}
	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: string(canonical)}},
		StructuredContent: structured,
	}, nil
}

// OperationStatus reads a durable mutation status without contacting Excel.
func (client *RelayClient) OperationStatus(ctx context.Context, operationID relay.OperationID) (*mcp.CallToolResult, error) {
	if client == nil || !mcpWireIdentifier(string(operationID)) {
		return mcpToolError("OPERATION_NOT_FOUND", "a valid operation_id is required"), nil
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, client.endpoint+relay.OperationsPath+"/"+url.PathEscape(string(operationID)), nil)
	if err != nil {
		return nil, fmt.Errorf("create relay operation status request: %w", err)
	}
	client.authorizer.Authorize(request)
	client.applyClientMetadata(request)
	request.Header.Set("Accept", "application/json")
	response, err := client.httpClient.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return relayUnavailableError(), nil
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return mcpToolError("OPERATION_NOT_FOUND", "the operation is not present in the durable journal; this is not proof that it never executed"), nil
	}
	if response.StatusCode != http.StatusOK {
		return relayHTTPError(response.StatusCode), nil
	}
	body, err := readBoundedResponse(response.Body, client.maxResponseBytes)
	if err != nil || protocol.ValidateOperationStatus(body) != nil {
		return mcpToolError("OFFICEJS_ERROR", "the local Excel relay returned an invalid operation status"), nil
	}
	canonical, structured, err := decodeStructuredObject(body)
	if err != nil {
		return mcpToolError("OFFICEJS_ERROR", "the local Excel relay returned an invalid operation status"), nil
	}
	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: string(canonical)}},
		StructuredContent: structured,
	}, nil
}

func validateRelayControlSession(session relay.ControlSession) error {
	if !mcpWireIdentifier(string(session.Session)) || strings.TrimSpace(session.Name) == "" || strings.TrimSpace(session.ActiveSheet) == "" {
		return errors.New("invalid workbook session")
	}
	return nil
}

func (client *RelayClient) Submit(ctx context.Context, tool string, session relay.SessionID, arguments json.RawMessage) (*mcp.CallToolResult, error) {
	if client == nil {
		return nil, fmt.Errorf("%w: nil relay client", ErrInvalidRelayClientConfig)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !addinTool(tool) || !mcpWireIdentifier(string(session)) {
		return workbookUnknownError(), nil
	}
	if len(bytes.TrimSpace(arguments)) == 0 {
		arguments = json.RawMessage(`{}`)
	}
	if err := protocol.ValidateTool(tool, arguments); err != nil {
		return nil, fmt.Errorf("validate %s arguments: %w", tool, err)
	}
	requestID, err := client.randomIdentifier("request")
	if err != nil {
		return nil, err
	}
	nonce, err := client.randomIdentifier("nonce")
	if err != nil {
		return nil, err
	}
	deliveryID, err := client.randomIdentifier("delivery")
	if err != nil {
		return nil, err
	}

	command := map[string]any{
		"version":              protocol.CurrentVersion,
		"id":                   requestID,
		"session":              session,
		"tool":                 tool,
		"arguments":            json.RawMessage(arguments),
		"nonce":                nonce,
		"delivery_id":          deliveryID,
		"client_connection_id": client.clientConnectionID,
	}
	if operationID := argumentOperationID(arguments); operationID != "" {
		command["operation_id"] = operationID
	}
	payload, err := json.Marshal(command)
	if err != nil {
		return nil, fmt.Errorf("encode relay command: %w", err)
	}
	if err := protocol.ValidateRelayCommand(payload); err != nil {
		return nil, fmt.Errorf("validate relay command: %w", err)
	}
	expected := relay.Correlation{
		RequestID:   relay.RequestID(requestID),
		SessionID:   session,
		Nonce:       relay.Nonce(nonce),
		DeliveryID:  relay.DeliveryID(deliveryID),
		OperationID: relay.OperationID(argumentOperationID(arguments)),
	}
	return client.postCommand(ctx, payload, expected)
}

func (client *RelayClient) postCommand(ctx context.Context, payload []byte, expected relay.Correlation) (*mcp.CallToolResult, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, client.endpoint+relay.CommandsPath, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("create relay request: %w", err)
	}
	client.authorizer.Authorize(request)
	client.applyClientMetadata(request)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	response, err := client.httpClient.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return commandConnectionLostError(), nil
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		if response.StatusCode >= http.StatusInternalServerError && response.StatusCode != http.StatusGatewayTimeout {
			return commandConnectionLostError(), nil
		}
		return relayHTTPError(response.StatusCode), nil
	}
	body, err := readBoundedResponse(response.Body, client.maxResponseBytes)
	if err != nil {
		return mcpToolError("OFFICEJS_ERROR", "the local Excel relay returned an invalid response"), nil
	}
	if err := protocol.ValidateResult(body); err != nil {
		return mcpToolError("OFFICEJS_ERROR", "the local Excel relay returned an invalid result envelope"), nil
	}
	var responseCorrelation struct {
		ID          relay.RequestID   `json:"id"`
		Session     relay.SessionID   `json:"session"`
		Nonce       relay.Nonce       `json:"nonce"`
		DeliveryID  relay.DeliveryID  `json:"delivery_id"`
		OperationID relay.OperationID `json:"operation_id,omitempty"`
	}
	if json.Unmarshal(body, &responseCorrelation) != nil || (relay.Correlation{
		RequestID:   responseCorrelation.ID,
		SessionID:   responseCorrelation.Session,
		Nonce:       responseCorrelation.Nonce,
		DeliveryID:  responseCorrelation.DeliveryID,
		OperationID: responseCorrelation.OperationID,
	}) != expected {
		return mcpToolError("OFFICEJS_ERROR", "the local Excel relay returned a mismatched result correlation"), nil
	}
	canonical, structured, err := decodeStructuredObject(body)
	if err != nil {
		return mcpToolError("OFFICEJS_ERROR", "the local Excel relay returned a non-object result"), nil
	}
	ok, _ := structured["ok"].(bool)
	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: string(canonical)}},
		StructuredContent: structured,
		IsError:           !ok,
	}, nil
}

func relayHTTPError(status int) *mcp.CallToolResult {
	switch status {
	case http.StatusNotFound:
		return workbookUnknownError()
	case http.StatusGone:
		return mcpToolErrorReason("SESSION_DISCONNECTED", "workbook_disconnected", "this workbook is no longer connected to Excel MCP. Call list_workbooks; if the workbook is not listed, ask the user to open it in Excel and choose Home → Add-ins → Excel MCP. Do not switch to another workbook without asking")
	case http.StatusConflict:
		return mcpToolError("OPERATION_ID_CONFLICT", "the relay rejected conflicting command correlation")
	case http.StatusGatewayTimeout, http.StatusRequestTimeout:
		return mcpToolError("TIMEOUT", "the Excel command timed out before a result was available. Before repeating a change, check its operation_id with get_operation_status")
	default:
		return relayUnavailableError()
	}
}

// WORKBOOK_NOT_CONNECTED covers situations that need different next steps, so
// each one carries a stable details.reason and says what to do about it.
func relayUnavailableError() *mcp.CallToolResult {
	return mcpToolErrorReason("WORKBOOK_NOT_CONNECTED", "relay_unavailable", "Excel MCP on this computer is not responding. This is not a problem with the workbook. After an update it can take about 30 seconds; if it persists, ask the user to open the Excel MCP app and press «Починить подключение»")
}

func commandConnectionLostError() *mcp.CallToolResult {
	return mcpToolErrorReason("WORKBOOK_NOT_CONNECTED", "relay_unavailable", "Excel MCP on this computer did not answer this command. Before repeating a change, check its operation_id with get_operation_status, because it may have been applied. If the problem persists, ask the user to open the Excel MCP app and press «Починить подключение»")
}

func workbookNotSelectedError() *mcp.CallToolResult {
	return mcpToolErrorReason("WORKBOOK_NOT_CONNECTED", "workbook_not_selected", "no workbook is selected. Call list_workbooks, then switch_workbook with the session of the workbook the user means, or pass session explicitly")
}

func workbookUnknownError() *mcp.CallToolResult {
	return mcpToolErrorReason("WORKBOOK_NOT_CONNECTED", "workbook_unknown", "there is no connected workbook with this session. Call list_workbooks for current sessions; if the workbook is not listed, ask the user to open it in Excel and choose Home → Add-ins → Excel MCP")
}

func mcpToolError(code, message string) *mcp.CallToolResult {
	return mcpToolErrorReason(code, "", message)
}

func mcpToolErrorReason(code, reason, message string) *mcp.CallToolResult {
	failure := map[string]any{"code": code, "message": message}
	if reason != "" {
		failure["details"] = map[string]any{"reason": reason}
	}
	structured := map[string]any{"ok": false, "error": failure}
	encoded, _ := json.Marshal(structured)
	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: string(encoded)}},
		StructuredContent: structured,
		IsError:           true,
	}
}

func decodeStructuredObject(payload []byte) ([]byte, map[string]any, error) {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	var structured map[string]any
	if err := decoder.Decode(&structured); err != nil || structured == nil {
		return nil, nil, errors.New("result is not a JSON object")
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, nil, errors.New("result contains multiple JSON values")
	}
	canonical, err := json.Marshal(structured)
	if err != nil {
		return nil, nil, err
	}
	return canonical, structured, nil
}

func readBoundedResponse(reader io.Reader, limit int64) ([]byte, error) {
	limited := io.LimitReader(reader, limit+1)
	payload, err := io.ReadAll(limited)
	if err != nil {
		return nil, err
	}
	if int64(len(payload)) > limit {
		return nil, errors.New("relay response exceeds configured limit")
	}
	return payload, nil
}

func explicitSession(arguments json.RawMessage) (string, bool) {
	var object map[string]json.RawMessage
	if json.Unmarshal(arguments, &object) != nil {
		return "", false
	}
	var session string
	if json.Unmarshal(object["session"], &session) != nil || !mcpWireIdentifier(session) {
		return "", false
	}
	return session, true
}

func argumentOperationID(arguments json.RawMessage) string {
	var object map[string]json.RawMessage
	if json.Unmarshal(arguments, &object) != nil {
		return ""
	}
	var operationID string
	if json.Unmarshal(object["operation_id"], &operationID) != nil {
		return ""
	}
	return operationID
}

func (client *RelayClient) randomIdentifier(prefix string) (string, error) {
	client.randomMu.Lock()
	defer client.randomMu.Unlock()
	var value [relayIdentifierBytes]byte
	if _, err := io.ReadFull(client.random, value[:]); err != nil {
		return "", fmt.Errorf("generate %s id: %w", prefix, err)
	}
	return prefix + "-" + base64.RawURLEncoding.EncodeToString(value[:]), nil
}

func addinTool(name string) bool {
	switch name {
	case "", "list_workbooks", "switch_workbook", "get_operation_status":
		return false
	}
	definitions, err := protocol.ToolDefinitions()
	if err != nil {
		return false
	}
	for _, definition := range definitions {
		if definition.Name == name {
			return true
		}
	}
	return false
}

func mcpWireIdentifier(value string) bool {
	if len(value) == 0 || len(value) > 256 {
		return false
	}
	for index, character := range []byte(value) {
		if (character >= 'A' && character <= 'Z') || (character >= 'a' && character <= 'z') || (character >= '0' && character <= '9') || (index > 0 && (character == '.' || character == '_' || character == ':' || character == '-')) {
			continue
		}
		return false
	}
	return true
}

func (client *RelayClient) String() string {
	return "MCP relay client [REDACTED]"
}

func (client *RelayClient) GoString() string {
	return client.String()
}
