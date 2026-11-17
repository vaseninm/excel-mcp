// Package cli implements the process command boundary for the single
// excel-live-mcp executable.
package cli

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	addinassets "excel-mcp/addin"
	"excel-mcp/internal/auth"
	"excel-mcp/internal/host"
	"excel-mcp/internal/mcpserver"
	"excel-mcp/internal/perfharness"
	"excel-mcp/internal/relay"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const pairingSecretEnvironment = "EXCEL_LIVE_MCP_PAIRING_SECRET"

type stringList []string

func (values *stringList) String() string { return strings.Join(*values, ",") }
func (values *stringList) Set(value string) error {
	*values = append(*values, value)
	return nil
}

type dependencies struct {
	getenv            func(string) string
	userConfigDir     func() (string, error)
	loadKeyPair       func(string, string) (tls.Certificate, error)
	initializeKeyring func(auth.KeyringConfig) (keyringBootstrap, error)
	newServe          func(host.ServeConfig) (serveProcess, error)
	loadCredential    func(auth.PairingConfig) (pairingCredential, error)
	newMCPServer      func(mcpserver.ServerConfig) (mcpProcess, error)
	runPerformance    func(context.Context, perfharness.Config) (perfharness.Report, error)
	executable        func() (string, error)
	random            io.Reader
}

type keyringBootstrap interface {
	Close()
}

type serveProcess interface {
	Start() error
	Wait(context.Context) error
	Addr() net.Addr
	PairingSource() auth.PairingSource
}

type pairingCredential interface {
	mcpserver.RequestAuthorizer
	Close()
	Source() auth.PairingSource
	Reveal() string
}

type mcpProcess interface {
	RunStdio(context.Context) error
}

func defaultDependencies() dependencies {
	return dependencies{
		getenv:        os.Getenv,
		userConfigDir: os.UserConfigDir,
		loadKeyPair:   tls.LoadX509KeyPair,
		initializeKeyring: func(config auth.KeyringConfig) (keyringBootstrap, error) {
			return auth.InitializeKeyring(config)
		},
		newServe: func(config host.ServeConfig) (serveProcess, error) {
			return host.NewServeRuntime(config)
		},
		loadCredential: func(config auth.PairingConfig) (pairingCredential, error) {
			return auth.LoadPairingCredential(config)
		},
		newMCPServer: func(config mcpserver.ServerConfig) (mcpProcess, error) {
			return mcpserver.NewServer(config)
		},
		runPerformance: perfharness.RunSubprocess,
		executable:     os.Executable,
		random:         rand.Reader,
	}
}

// Run executes one CLI command and returns a process exit code. Diagnostics
// are written only to stderr; stdout carries MCP framing or command reports.
func Run(ctx context.Context, arguments []string, stdout, stderr io.Writer) int {
	if ctx == nil {
		fmt.Fprintln(stderr, "excel-live-mcp: context is required")
		return 1
	}
	return run(ctx, arguments, stdout, stderr, defaultDependencies())
}

func run(ctx context.Context, arguments []string, stdout, stderr io.Writer, deps dependencies) int {
	if len(arguments) == 0 {
		writeUsage(stderr)
		return 2
	}
	switch arguments[0] {
	case "init":
		return runInit(arguments[1:], stderr, deps)
	case "serve":
		return runServe(ctx, arguments[1:], stderr, deps)
	case "pairing":
		return runPairing(arguments[1:], stdout, stderr, deps)
	case "mcp":
		return runMCP(ctx, arguments[1:], stderr, deps)
	case "doctor":
		return runDoctor(ctx, arguments[1:], stdout, stderr, deps)
	case "perf":
		return runPerformance(ctx, arguments[1:], stdout, stderr, deps)
	case "help", "-h", "--help":
		writeUsage(stderr)
		return 0
	default:
		fmt.Fprintf(stderr, "excel-live-mcp: unknown command %q\n", arguments[0])
		writeUsage(stderr)
		return 2
	}
}

func runPairing(arguments []string, stdout, stderr io.Writer, deps dependencies) int {
	if len(arguments) == 0 || arguments[0] != "show" {
		fmt.Fprintln(stderr, "Usage: excel-live-mcp pairing show [--state-dir <path>]")
		return 2
	}
	options, help, err := parsePairingShowOptions(arguments[1:], stderr, deps)
	if help {
		return 0
	}
	if err != nil {
		fmt.Fprintf(stderr, "excel-live-mcp pairing show: %v\n", err)
		return 2
	}
	credential, err := deps.loadCredential(auth.PairingConfig{
		Directory:        filepath.Join(options.stateDirectory, "auth"),
		ConfiguredSecret: deps.getenv(pairingSecretEnvironment),
	})
	if err != nil {
		fmt.Fprintf(stderr, "excel-live-mcp pairing show: %v\n", err)
		return 1
	}
	defer credential.Close()
	secret := credential.Reveal()
	if secret == "" {
		fmt.Fprintln(stderr, "excel-live-mcp pairing show: pairing credential is empty")
		return 1
	}
	if _, err := fmt.Fprintln(stdout, secret); err != nil {
		fmt.Fprintf(stderr, "excel-live-mcp pairing show: write secret: %v\n", err)
		return 1
	}
	return 0
}

type initOptions struct {
	stateDirectory string
}

func parsePairingShowOptions(arguments []string, stderr io.Writer, deps dependencies) (initOptions, bool, error) {
	configDirectory, err := deps.userConfigDir()
	if err != nil {
		return initOptions{}, false, fmt.Errorf("resolve user config directory: %w", err)
	}
	options := initOptions{stateDirectory: filepath.Join(configDirectory, "excel-live-mcp")}
	flags := flag.NewFlagSet("excel-live-mcp pairing show", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&options.stateDirectory, "state-dir", options.stateDirectory, "serve state directory containing pairing configuration")
	if err := flags.Parse(arguments); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return initOptions{}, true, nil
		}
		return initOptions{}, false, err
	}
	if flags.NArg() != 0 {
		return initOptions{}, false, fmt.Errorf("unexpected arguments: %s", strings.Join(flags.Args(), " "))
	}
	options.stateDirectory, err = filepath.Abs(options.stateDirectory)
	return options, false, err
}

func runInit(arguments []string, stderr io.Writer, deps dependencies) int {
	options, help, err := parseInitOptions(arguments, stderr, deps)
	if help {
		return 0
	}
	if err != nil {
		fmt.Fprintf(stderr, "excel-live-mcp init: %v\n", err)
		return 2
	}
	if deps.initializeKeyring == nil {
		fmt.Fprintln(stderr, "excel-live-mcp init: signing keyring initializer is unavailable")
		return 1
	}
	keyring, err := deps.initializeKeyring(auth.KeyringConfig{
		Directory: filepath.Join(options.stateDirectory, "recovery"),
	})
	if err != nil {
		fmt.Fprintf(stderr, "excel-live-mcp init: initialize restore signing keyring: %v\n", err)
		return 1
	}
	keyring.Close()
	fmt.Fprintf(stderr, "excel-live-mcp init: restore signing keyring is ready in %s\n", options.stateDirectory)
	return 0
}

func runDoctor(ctx context.Context, arguments []string, stdout, stderr io.Writer, deps dependencies) int {
	options, help, err := parseDoctorOptions(arguments, stderr, deps)
	if help {
		return 0
	}
	if err != nil {
		fmt.Fprintf(stderr, "excel-live-mcp doctor: %v\n", err)
		return 2
	}
	normalizedRelay, err := mcpserver.ValidateRelayEndpoint(options.relayEndpoint)
	if err != nil {
		fmt.Fprintf(stderr, "excel-live-mcp doctor: %v\n", err)
		return 2
	}
	report := doctorReport{writer: stdout}
	if err := validateManifestOrigin(options.manifestPath, normalizedRelay); err != nil {
		report.fail("manifest origin", err)
	} else {
		report.pass("manifest origin", normalizedRelay)
	}

	var credential pairingCredential
	credential, err = deps.loadCredential(auth.PairingConfig{
		Directory:        filepath.Join(options.stateDirectory, "auth"),
		ConfiguredSecret: deps.getenv(pairingSecretEnvironment),
	})
	if err != nil {
		report.fail("pairing configuration", err)
	} else {
		defer credential.Close()
		report.pass("pairing configuration", string(credential.Source()))
	}

	roots, rootsErr := loadRootCAs(options.certificateAuthorityPath)
	if rootsErr != nil {
		report.fail("HTTPS certificate", rootsErr)
	} else if err := verifyRelayTLS(ctx, normalizedRelay, roots); err != nil {
		report.fail("HTTPS certificate", err)
		rootsErr = err
	} else {
		report.pass("HTTPS certificate", "verified")
	}

	var httpClient *http.Client
	if rootsErr == nil {
		transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}
		defer transport.CloseIdleConnections()
		httpClient = &http.Client{Transport: transport, Timeout: 5 * time.Second}
		if err := verifyRelayHealth(ctx, httpClient, normalizedRelay); err != nil {
			report.fail("relay health", err)
		} else {
			report.pass("relay health", "ok")
		}
	} else {
		report.fail("relay health", errors.New("not checked because TLS verification failed"))
	}

	if credential == nil || httpClient == nil {
		report.fail("workbook sessions", errors.New("not checked because pairing or TLS verification failed"))
	} else {
		client, err := mcpserver.NewRelayClient(mcpserver.RelayClientConfig{
			Endpoint: normalizedRelay, Authorizer: credential, ClientConnectionID: "doctor", HTTPClient: httpClient,
		})
		if err != nil {
			report.fail("workbook sessions", err)
		} else if result, err := client.ListWorkbooks(ctx); err != nil {
			report.fail("workbook sessions", err)
		} else if result.IsError {
			report.fail("workbook sessions", fmt.Errorf("relay returned %s", structuredErrorCode(result.StructuredContent)))
		} else if count, ok := structuredSessionCount(result.StructuredContent); !ok {
			report.fail("workbook sessions", errors.New("relay returned an invalid session listing"))
		} else if count == 0 {
			report.fail("workbook sessions", errors.New("no Excel workbook is connected"))
		} else {
			report.pass("workbook sessions", fmt.Sprintf("%d connected", count))
		}
	}
	if report.failed != 0 {
		fmt.Fprintf(stdout, "doctor: %d check(s) failed\n", report.failed)
		return 1
	}
	fmt.Fprintln(stdout, "doctor: all checks passed")
	return 0
}

func runMCP(ctx context.Context, arguments []string, stderr io.Writer, deps dependencies) int {
	options, help, err := parseMCPOptions(arguments, stderr, deps)
	if help {
		return 0
	}
	if err != nil {
		fmt.Fprintf(stderr, "excel-live-mcp mcp: %v\n", err)
		return 2
	}
	rootCAs, err := loadRootCAs(options.certificateAuthorityPath)
	if err != nil {
		fmt.Fprintf(stderr, "excel-live-mcp mcp: %v\n", err)
		return 1
	}
	credential, err := deps.loadCredential(auth.PairingConfig{
		Directory:        filepath.Join(options.stateDirectory, "auth"),
		ConfiguredSecret: deps.getenv(pairingSecretEnvironment),
	})
	if err != nil {
		fmt.Fprintf(stderr, "excel-live-mcp mcp: load pairing credential: %v\n", err)
		return 1
	}
	defer credential.Close()
	httpClient := &http.Client{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: rootCAs, MinVersion: tls.VersionTLS12},
	}}
	connection, err := mcpserver.NewClientConnection(mcpserver.RelayClientConfig{
		Endpoint: options.relayEndpoint, Authorizer: credential,
		HTTPClient: httpClient, Random: deps.random,
	})
	if err != nil {
		fmt.Fprintf(stderr, "excel-live-mcp mcp: %v\n", err)
		return 1
	}
	handlers := map[string]mcp.ToolHandler{
		"list_workbooks":       connection.ListWorkbooksHandler(),
		"switch_workbook":      connection.SwitchWorkbookHandler(),
		"get_operation_status": connection.OperationStatusHandler(),
	}
	for _, tool := range []string{
		"get_workbook_context", "get_selection", "get_range", "find", "inspect_formula",
		"set_range", "delete_rows", "set_data_validation", "restore_operation",
	} {
		handler, handlerErr := connection.Handler(tool)
		if handlerErr != nil {
			fmt.Fprintf(stderr, "excel-live-mcp mcp: %v\n", handlerErr)
			return 1
		}
		handlers[tool] = handler
	}
	server, err := deps.newMCPServer(mcpserver.ServerConfig{Handlers: handlers})
	if err != nil {
		fmt.Fprintf(stderr, "excel-live-mcp mcp: %v\n", err)
		return 1
	}
	if err := server.RunStdio(ctx); err != nil {
		if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
			return 0
		}
		fmt.Fprintf(stderr, "excel-live-mcp mcp: %v\n", err)
		return 1
	}
	return 0
}

func runServe(ctx context.Context, arguments []string, stderr io.Writer, deps dependencies) int {
	options, help, err := parseServeOptions(arguments, stderr, deps)
	if help {
		return 0
	}
	if err != nil {
		fmt.Fprintf(stderr, "excel-live-mcp serve: %v\n", err)
		return 2
	}
	certificate, err := deps.loadKeyPair(options.certificatePath, options.privateKeyPath)
	if err != nil {
		fmt.Fprintf(stderr, "excel-live-mcp serve: load TLS certificate: %v\n", err)
		return 1
	}
	var assets fs.FS
	if options.assetsDirectory == "" {
		assets, err = addinassets.Files()
		if err != nil {
			fmt.Fprintf(stderr, "excel-live-mcp serve: %v; use a production build or --assets-dir\n", err)
			return 1
		}
	} else {
		assets = os.DirFS(options.assetsDirectory)
	}
	runtime, err := deps.newServe(host.ServeConfig{
		Address:                 options.address,
		StateDirectory:          options.stateDirectory,
		TLSConfig:               &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12},
		Assets:                  assets,
		PairingSecret:           deps.getenv(pairingSecretEnvironment),
		ProductionOrigin:        options.productionOrigin,
		DevelopmentOrigins:      append([]string(nil), options.developmentOrigins...),
		AllowUnsafeExternalBind: options.allowUnsafeExternalBind,
		CursorTTL:               options.cursorTTL,
		RangeMaxCells:           options.rangeMaxCells,
		RangeMaxBytes:           options.rangeMaxBytes,
	})
	if err != nil {
		fmt.Fprintf(stderr, "excel-live-mcp serve: %v\n", err)
		return 1
	}
	if err := runtime.Start(); err != nil {
		fmt.Fprintf(stderr, "excel-live-mcp serve: %v\n", err)
		return 1
	}
	fmt.Fprintf(stderr, "excel-live-mcp serve: listening on https://%s (pairing source: %s)\n", runtime.Addr(), runtime.PairingSource())
	if err := runtime.Wait(ctx); err != nil {
		fmt.Fprintf(stderr, "excel-live-mcp serve: %v\n", err)
		return 1
	}
	return 0
}

type serveOptions struct {
	address                 string
	stateDirectory          string
	assetsDirectory         string
	certificatePath         string
	privateKeyPath          string
	productionOrigin        string
	developmentOrigins      stringList
	allowUnsafeExternalBind bool
	cursorTTL               time.Duration
	rangeMaxCells           int
	rangeMaxBytes           int
}

type mcpOptions struct {
	relayEndpoint            string
	stateDirectory           string
	certificateAuthorityPath string
}

func runPerformance(
	ctx context.Context,
	arguments []string,
	stdout io.Writer,
	stderr io.Writer,
	deps dependencies,
) int {
	options, help, err := parsePerformanceOptions(arguments, stderr, deps)
	if help {
		return 0
	}
	if err != nil {
		fmt.Fprintf(stderr, "excel-live-mcp perf: %v\n", err)
		return 2
	}
	report, runErr := deps.runPerformance(ctx, options)
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(report); err != nil {
		fmt.Fprintf(stderr, "excel-live-mcp perf: write report: %v\n", err)
		return 1
	}
	if runErr != nil {
		fmt.Fprintf(stderr, "excel-live-mcp perf: %v\n", runErr)
		return 1
	}
	if options.EnforceTargets && !report.TargetsPass {
		fmt.Fprintln(stderr, "excel-live-mcp perf: one or more latency targets were not met")
		return 1
	}
	return 0
}

type doctorOptions struct {
	relayEndpoint            string
	stateDirectory           string
	certificateAuthorityPath string
	manifestPath             string
}

func parseInitOptions(arguments []string, stderr io.Writer, deps dependencies) (initOptions, bool, error) {
	configDirectory, err := deps.userConfigDir()
	if err != nil {
		return initOptions{}, false, fmt.Errorf("resolve user config directory: %w", err)
	}
	options := initOptions{stateDirectory: filepath.Join(configDirectory, "excel-live-mcp")}
	flags := flag.NewFlagSet("excel-live-mcp init", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&options.stateDirectory, "state-dir", options.stateDirectory, "owner-only durable state directory")
	if err := flags.Parse(arguments); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return initOptions{}, true, nil
		}
		return initOptions{}, false, err
	}
	if flags.NArg() != 0 {
		return initOptions{}, false, fmt.Errorf("unexpected arguments: %s", strings.Join(flags.Args(), " "))
	}
	absolute, err := filepath.Abs(options.stateDirectory)
	if err != nil {
		return initOptions{}, false, err
	}
	options.stateDirectory = absolute
	return options, false, nil
}

type doctorReport struct {
	writer io.Writer
	failed int
}

func (report *doctorReport) pass(name, detail string) {
	fmt.Fprintf(report.writer, "PASS %s: %s\n", name, detail)
}

func (report *doctorReport) fail(name string, err error) {
	report.failed++
	fmt.Fprintf(report.writer, "FAIL %s: %v\n", name, err)
}

func parseMCPOptions(arguments []string, stderr io.Writer, deps dependencies) (mcpOptions, bool, error) {
	configDirectory, err := deps.userConfigDir()
	if err != nil {
		return mcpOptions{}, false, fmt.Errorf("resolve user config directory: %w", err)
	}
	options := mcpOptions{
		relayEndpoint:  relay.DefaultProductionOrigin,
		stateDirectory: filepath.Join(configDirectory, "excel-live-mcp"),
	}
	flags := flag.NewFlagSet("excel-live-mcp mcp", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&options.relayEndpoint, "relay", options.relayEndpoint, "loopback HTTPS relay origin")
	flags.StringVar(&options.stateDirectory, "state-dir", options.stateDirectory, "serve state directory containing pairing configuration")
	flags.StringVar(&options.certificateAuthorityPath, "tls-ca", "", "optional PEM CA certificate for the relay")
	if err := flags.Parse(arguments); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return mcpOptions{}, true, nil
		}
		return mcpOptions{}, false, err
	}
	if flags.NArg() != 0 {
		return mcpOptions{}, false, fmt.Errorf("unexpected arguments: %s", strings.Join(flags.Args(), " "))
	}
	for _, value := range []*string{&options.stateDirectory, &options.certificateAuthorityPath} {
		if *value == "" {
			continue
		}
		absolute, err := filepath.Abs(*value)
		if err != nil {
			return mcpOptions{}, false, err
		}
		*value = absolute
	}
	return options, false, nil
}

func parsePerformanceOptions(
	arguments []string,
	stderr io.Writer,
	deps dependencies,
) (perfharness.Config, bool, error) {
	configDirectory, err := deps.userConfigDir()
	if err != nil {
		return perfharness.Config{}, false, fmt.Errorf("resolve user config directory: %w", err)
	}
	binary, err := deps.executable()
	if err != nil {
		return perfharness.Config{}, false, fmt.Errorf("resolve current executable: %w", err)
	}
	options := perfharness.Config{
		Binary: binary, RelayEndpoint: relay.DefaultProductionOrigin,
		StateDirectory: filepath.Join(configDirectory, "excel-live-mcp"),
		Warmup:         3, Samples: 15, CallTimeout: 35 * time.Second,
	}
	flags := flag.NewFlagSet("excel-live-mcp perf", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&options.Binary, "mcp-binary", options.Binary, "excel-live-mcp binary used for the stdio child")
	flags.StringVar(&options.RelayEndpoint, "relay", options.RelayEndpoint, "loopback HTTPS relay origin")
	flags.StringVar(&options.StateDirectory, "state-dir", options.StateDirectory, "serve state directory containing pairing configuration")
	flags.StringVar(&options.CertificateAuthorityPath, "tls-ca", "", "optional PEM CA certificate for the relay")
	flags.StringVar(&options.Session, "session", "", "connected workbook session to select (required)")
	flags.StringVar(&options.Sheet, "sheet", "", "worksheet containing the small range (required)")
	flags.StringVar(&options.Range, "range", "", "small unqualified A1 range (required)")
	flags.IntVar(&options.Warmup, "warmup", options.Warmup, "unrecorded warmup calls per case")
	flags.IntVar(&options.Samples, "samples", options.Samples, "recorded calls per case")
	flags.DurationVar(&options.CallTimeout, "call-timeout", options.CallTimeout, "timeout for each MCP call")
	flags.BoolVar(&options.EnforceTargets, "enforce-targets", false, "exit non-zero when p95 misses a target")
	if err := flags.Parse(arguments); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return perfharness.Config{}, true, nil
		}
		return perfharness.Config{}, false, err
	}
	if flags.NArg() != 0 {
		return perfharness.Config{}, false, fmt.Errorf("unexpected arguments: %s", strings.Join(flags.Args(), " "))
	}
	for name, value := range map[string]string{
		"session": options.Session, "sheet": options.Sheet, "range": options.Range,
	} {
		if strings.TrimSpace(value) == "" {
			return perfharness.Config{}, false, fmt.Errorf("--%s is required", name)
		}
	}
	if options.Warmup < 0 || options.Samples < 1 || options.CallTimeout <= 0 {
		return perfharness.Config{}, false, errors.New("warmup must be non-negative, samples positive, and call-timeout positive")
	}
	for _, path := range []*string{
		&options.Binary, &options.StateDirectory, &options.CertificateAuthorityPath,
	} {
		if *path == "" {
			continue
		}
		absolute, err := filepath.Abs(*path)
		if err != nil {
			return perfharness.Config{}, false, err
		}
		*path = absolute
	}
	return options, false, nil
}

func parseDoctorOptions(arguments []string, stderr io.Writer, deps dependencies) (doctorOptions, bool, error) {
	configDirectory, err := deps.userConfigDir()
	if err != nil {
		return doctorOptions{}, false, fmt.Errorf("resolve user config directory: %w", err)
	}
	options := doctorOptions{
		relayEndpoint:  relay.DefaultProductionOrigin,
		stateDirectory: filepath.Join(configDirectory, "excel-live-mcp"),
		manifestPath:   filepath.Join("addin", "manifest.xml"),
	}
	flags := flag.NewFlagSet("excel-live-mcp doctor", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&options.relayEndpoint, "relay", options.relayEndpoint, "loopback HTTPS relay origin")
	flags.StringVar(&options.stateDirectory, "state-dir", options.stateDirectory, "serve state directory containing pairing configuration")
	flags.StringVar(&options.certificateAuthorityPath, "tls-ca", "", "optional PEM CA certificate for the relay")
	flags.StringVar(&options.manifestPath, "manifest", options.manifestPath, "Office Add-in manifest path")
	if err := flags.Parse(arguments); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return doctorOptions{}, true, nil
		}
		return doctorOptions{}, false, err
	}
	if flags.NArg() != 0 {
		return doctorOptions{}, false, fmt.Errorf("unexpected arguments: %s", strings.Join(flags.Args(), " "))
	}
	for _, value := range []*string{&options.stateDirectory, &options.certificateAuthorityPath, &options.manifestPath} {
		if *value == "" {
			continue
		}
		absolute, err := filepath.Abs(*value)
		if err != nil {
			return doctorOptions{}, false, err
		}
		*value = absolute
	}
	return options, false, nil
}

func validateManifestOrigin(path, expectedOrigin string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("inspect manifest: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return errors.New("manifest must be a regular XML file no larger than 1 MiB")
	}
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open manifest: %w", err)
	}
	defer file.Close()
	decoder := xml.NewDecoder(io.LimitReader(file, (1<<20)+1))
	found := 0
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("parse manifest: %w", err)
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "SourceLocation" {
			continue
		}
		for _, attribute := range start.Attr {
			if attribute.Name.Local != "DefaultValue" {
				continue
			}
			found++
			location, err := url.Parse(attribute.Value)
			if err != nil || location.Scheme == "" || location.Host == "" || location.User != nil {
				return errors.New("manifest SourceLocation is not an absolute HTTP URL")
			}
			origin := location.Scheme + "://" + location.Host
			if origin != expectedOrigin {
				return fmt.Errorf("manifest origin %s does not match relay %s", origin, expectedOrigin)
			}
		}
	}
	if found == 0 {
		return errors.New("manifest has no SourceLocation DefaultValue")
	}
	return nil
}

func verifyRelayTLS(ctx context.Context, endpoint string, roots *x509.CertPool) error {
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return err
	}
	checkContext, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	dialer := tls.Dialer{Config: &tls.Config{
		RootCAs: roots, ServerName: parsed.Hostname(), MinVersion: tls.VersionTLS12,
	}}
	connection, err := dialer.DialContext(checkContext, "tcp", parsed.Host)
	if err != nil {
		return err
	}
	return connection.Close()
}

func verifyRelayHealth(ctx context.Context, client *http.Client, endpoint string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"/health", nil)
	if err != nil {
		return err
	}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP status %d", response.StatusCode)
	}
	var health struct {
		Status string `json:"status"`
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, 4097))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&health); err != nil || health.Status != "ok" {
		return errors.New("invalid health response")
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return errors.New("invalid health response")
	}
	return nil
}

func structuredErrorCode(value any) string {
	structured, _ := value.(map[string]any)
	errorValue, _ := structured["error"].(map[string]any)
	code, _ := errorValue["code"].(string)
	if code == "" {
		return "UNKNOWN_ERROR"
	}
	return code
}

func structuredSessionCount(value any) (int, bool) {
	structured, ok := value.(map[string]any)
	if !ok {
		return 0, false
	}
	sessions, ok := structured["sessions"].([]any)
	return len(sessions), ok
}

func loadRootCAs(path string) (*x509.CertPool, error) {
	roots, err := x509.SystemCertPool()
	if err != nil || roots == nil {
		roots = x509.NewCertPool()
	}
	if path == "" {
		return roots, nil
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("inspect TLS CA: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil, errors.New("TLS CA must be a regular PEM file no larger than 1 MiB")
	}
	pem, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read TLS CA: %w", err)
	}
	if !roots.AppendCertsFromPEM(pem) {
		return nil, errors.New("TLS CA contains no certificates")
	}
	return roots, nil
}

func parseServeOptions(arguments []string, stderr io.Writer, deps dependencies) (serveOptions, bool, error) {
	configDirectory, err := deps.userConfigDir()
	if err != nil {
		return serveOptions{}, false, fmt.Errorf("resolve user config directory: %w", err)
	}
	options := serveOptions{
		address:          host.DefaultServeAddress,
		stateDirectory:   filepath.Join(configDirectory, "excel-live-mcp"),
		productionOrigin: relay.DefaultProductionOrigin,
		cursorTTL:        5 * time.Minute,
		rangeMaxCells:    10_000,
		rangeMaxBytes:    1 << 20,
	}
	flags := flag.NewFlagSet("excel-live-mcp serve", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&options.address, "listen", options.address, "numeric HTTPS listen address")
	flags.StringVar(&options.stateDirectory, "state-dir", options.stateDirectory, "owner-only durable state directory")
	flags.StringVar(&options.assetsDirectory, "assets-dir", options.assetsDirectory, "development override for built Add-in assets")
	flags.StringVar(&options.certificatePath, "tls-cert", "", "PEM TLS certificate path (required)")
	flags.StringVar(&options.privateKeyPath, "tls-key", "", "PEM TLS private key path (required)")
	flags.StringVar(&options.productionOrigin, "origin", options.productionOrigin, "exact production Add-in origin")
	flags.Var(&options.developmentOrigins, "dev-origin", "exact development origin; repeatable")
	flags.BoolVar(&options.allowUnsafeExternalBind, "unsafe-external-bind", false, "allow an explicit non-loopback numeric bind")
	flags.DurationVar(&options.cursorTTL, "cursor-ttl", options.cursorTTL, "lifetime of an unused pagination cursor")
	flags.IntVar(&options.rangeMaxCells, "range-max-cells", options.rangeMaxCells, "maximum cells loaded for one range page")
	flags.IntVar(&options.rangeMaxBytes, "range-max-bytes", options.rangeMaxBytes, "maximum UTF-8 bytes in one range result envelope")
	if err := flags.Parse(arguments); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return serveOptions{}, true, nil
		}
		return serveOptions{}, false, err
	}
	if flags.NArg() != 0 {
		return serveOptions{}, false, fmt.Errorf("unexpected arguments: %s", strings.Join(flags.Args(), " "))
	}
	if strings.TrimSpace(options.certificatePath) == "" || strings.TrimSpace(options.privateKeyPath) == "" {
		return serveOptions{}, false, errors.New("--tls-cert and --tls-key are required")
	}
	if options.cursorTTL < time.Second || options.cursorTTL%time.Second != 0 {
		return serveOptions{}, false, errors.New("cursor TTL must be a positive whole number of seconds")
	}
	if options.rangeMaxCells < 1 || options.rangeMaxBytes < relay.MinimumRangeResponseBytes {
		return serveOptions{}, false, fmt.Errorf("range pagination limits require positive cells and at least %d bytes", relay.MinimumRangeResponseBytes)
	}
	for _, path := range []*string{&options.stateDirectory, &options.assetsDirectory, &options.certificatePath, &options.privateKeyPath} {
		if *path == "" {
			continue
		}
		absolute, err := filepath.Abs(*path)
		if err != nil {
			return serveOptions{}, false, err
		}
		*path = absolute
	}
	if options.assetsDirectory != "" {
		if err := validateAssetsDirectory(options.assetsDirectory); err != nil {
			return serveOptions{}, false, err
		}
	}
	return options, false, nil
}

func validateAssetsDirectory(directory string) error {
	info, err := os.Lstat(directory)
	if err != nil {
		return fmt.Errorf("inspect assets directory: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return errors.New("assets directory must be a regular directory")
	}
	if err := filepath.WalkDir(directory, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("assets directory contains symbolic link %s", path)
		}
		return nil
	}); err != nil {
		return err
	}
	taskpane, err := os.Lstat(filepath.Join(directory, "taskpane.html"))
	if err != nil || !taskpane.Mode().IsRegular() {
		return errors.New("assets directory does not contain a regular taskpane.html")
	}
	return nil
}

func writeUsage(writer io.Writer) {
	fmt.Fprintln(writer, "Usage: excel-live-mcp <init|serve|pairing|mcp|doctor|perf> [options]")
}
