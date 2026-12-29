package relay

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"
)

const (
	DefaultHTTPSAddress     = "127.0.0.1:0"
	DefaultProductionOrigin = "https://localhost:3000"
	defaultHeaderTimeout    = 5 * time.Second
	defaultIdleTimeout      = 60 * time.Second
	defaultMaxHeaderSize    = 1 << 20
)

var ipv4Loopback = netip.MustParseAddr("127.0.0.1")

var (
	ErrNonLoopbackAddress = errors.New("relay address must use an exact loopback IP unless unsafe external bind is enabled")
	ErrTLSRequired        = errors.New("relay HTTPS requires a server certificate")
	ErrInvalidHTTPConfig  = errors.New("invalid relay HTTP server configuration")
	ErrInvalidOrigin      = errors.New("invalid relay browser origin")
	ErrHTTPServerStarted  = errors.New("relay HTTP server already started")
	ErrHTTPServerStopped  = errors.New("relay HTTP server is not running")
)

type HTTPServerConfig struct {
	Address                 string
	TLSConfig               *tls.Config
	Handler                 http.Handler
	BootstrapHandler        http.Handler
	ReadHeaderTimeout       time.Duration
	IdleTimeout             time.Duration
	MaxHeaderBytes          int
	ErrorLog                *log.Logger
	ProductionOrigin        string
	DevelopmentOrigins      []string
	AllowUnsafeExternalBind bool
}

// HTTPServer owns one TLS listener that is loopback-only unless the caller
// explicitly enables unsafe external binding. Authentication and relay
// endpoints are supplied through Handler; /health is reserved.
type HTTPServer struct {
	mu                      sync.RWMutex
	address                 string
	tlsConfig               *tls.Config
	server                  *http.Server
	listener                net.Listener
	done                    chan struct{}
	serveErr                error
	started                 bool
	allowUnsafeExternalBind bool
	unused                  unusedConnections
}

// unusedConnections are accepted but have carried no request. HTTP clients dial
// spare ones; http.Server.Shutdown would wait up to five seconds for each.
type unusedConnections struct {
	mu      sync.Mutex
	open    map[net.Conn]struct{}
	closing bool
}

func (unused *unusedConnections) observe(connection net.Conn, state http.ConnState) {
	unused.mu.Lock()
	defer unused.mu.Unlock()
	if state != http.StateNew {
		delete(unused.open, connection)
		return
	}
	if unused.closing {
		_ = connection.Close()
		return
	}
	if unused.open == nil {
		unused.open = make(map[net.Conn]struct{})
	}
	unused.open[connection] = struct{}{}
}

func (unused *unusedConnections) close() {
	unused.mu.Lock()
	open := unused.open
	unused.open, unused.closing = nil, true
	unused.mu.Unlock()
	for connection := range open {
		_ = connection.Close()
	}
}

func NewHTTPServer(config HTTPServerConfig) (*HTTPServer, error) {
	if config.Address == "" {
		config.Address = DefaultHTTPSAddress
	}
	if err := validateListenAddress(config.Address, config.AllowUnsafeExternalBind); err != nil {
		return nil, err
	}
	originPolicy, err := newOriginPolicy(config.ProductionOrigin, config.DevelopmentOrigins)
	if err != nil {
		return nil, err
	}
	if config.TLSConfig == nil || (len(config.TLSConfig.Certificates) == 0 && config.TLSConfig.GetCertificate == nil && config.TLSConfig.GetConfigForClient == nil) {
		return nil, ErrTLSRequired
	}
	tlsConfig := config.TLSConfig.Clone()
	if tlsConfig.MinVersion == 0 {
		tlsConfig.MinVersion = tls.VersionTLS12
	} else if tlsConfig.MinVersion < tls.VersionTLS12 {
		return nil, fmt.Errorf("%w: minimum TLS version must be 1.2 or newer", ErrInvalidHTTPConfig)
	}
	if tlsConfig.MaxVersion != 0 && tlsConfig.MaxVersion < tls.VersionTLS12 {
		return nil, fmt.Errorf("%w: maximum TLS version must be 1.2 or newer", ErrInvalidHTTPConfig)
	}
	if config.ReadHeaderTimeout < 0 || config.IdleTimeout < 0 || config.MaxHeaderBytes < 0 {
		return nil, fmt.Errorf("%w: timeouts and header limit cannot be negative", ErrInvalidHTTPConfig)
	}
	if config.ReadHeaderTimeout == 0 {
		config.ReadHeaderTimeout = defaultHeaderTimeout
	}
	if config.IdleTimeout == 0 {
		config.IdleTimeout = defaultIdleTimeout
	}
	if config.MaxHeaderBytes == 0 {
		config.MaxHeaderBytes = defaultMaxHeaderSize
	}
	if config.ErrorLog == nil {
		config.ErrorLog = log.New(io.Discard, "", 0)
	}
	application := originPolicy.wrap(withHealth(config.Handler))
	if config.BootstrapHandler != nil {
		ordinary := application
		application = http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
			if bootstrapRequest(request.URL.Path) {
				config.BootstrapHandler.ServeHTTP(response, request)
				return
			}
			ordinary.ServeHTTP(response, request)
		})
	}
	server := &http.Server{
		Handler:           application,
		ReadHeaderTimeout: config.ReadHeaderTimeout,
		IdleTimeout:       config.IdleTimeout,
		MaxHeaderBytes:    config.MaxHeaderBytes,
		ErrorLog:          config.ErrorLog,
	}
	result := &HTTPServer{
		address:                 config.Address,
		tlsConfig:               tlsConfig,
		server:                  server,
		done:                    make(chan struct{}),
		allowUnsafeExternalBind: config.AllowUnsafeExternalBind,
	}
	server.ConnState = result.unused.observe
	return result, nil
}

// Start binds the validated address and starts serving HTTPS.
func (s *HTTPServer) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return ErrHTTPServerStarted
	}
	listener, err := net.Listen("tcp", s.address)
	if err != nil {
		return fmt.Errorf("listen on relay loopback: %w", err)
	}
	return s.startListener(listener)
}

// StartWithListener takes an already-bound internal TCP capability. It never
// closes/rebinds that socket, and does not accept arbitrary inherited addresses
// or disable TLS. Ownership transfers only on success; caller closes on error.
func (s *HTTPServer) StartWithListener(listener net.Listener) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return ErrHTTPServerStarted
	}
	address, ok := listenerAddress(listener)
	if !ok || address.String() != s.address {
		return ErrInvalidHTTPConfig
	}
	if !s.allowUnsafeExternalBind && validateBoundLoopback(address) != nil {
		return ErrNonLoopbackAddress
	}
	s.listener = tls.NewListener(listener, s.tlsConfig)
	s.started = true
	go s.serve()
	return nil
}

func listenerAddress(listener net.Listener) (*net.TCPAddr, bool) {
	if listener == nil {
		return nil, false
	}
	address, ok := listener.Addr().(*net.TCPAddr)
	return address, ok && address != nil
}

func (s *HTTPServer) startListener(listener net.Listener) error {
	if !s.allowUnsafeExternalBind {
		if err := validateBoundLoopback(listener.Addr()); err != nil {
			_ = listener.Close()
			return err
		}
	}
	s.listener = tls.NewListener(listener, s.tlsConfig)
	s.started = true
	go s.serve()
	return nil
}

// Addr returns the bound address after Start. It returns nil before Start.
func (s *HTTPServer) Addr() net.Addr {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.listener == nil {
		return nil
	}
	return s.listener.Addr()
}

// Wait waits for the accept loop to stop and returns an unexpected serve
// error. Graceful Shutdown makes Wait return nil.
func (s *HTTPServer) Wait() error {
	s.mu.RLock()
	if !s.started {
		s.mu.RUnlock()
		return ErrHTTPServerStopped
	}
	done := s.done
	s.mu.RUnlock()
	<-done
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.serveErr
}

// Shutdown closes listeners and waits for active handlers within ctx. It is
// safe to call repeatedly after Start.
func (s *HTTPServer) Shutdown(ctx context.Context) error {
	s.mu.RLock()
	if !s.started {
		s.mu.RUnlock()
		return ErrHTTPServerStopped
	}
	server := s.server
	done := s.done
	s.mu.RUnlock()
	s.unused.close()
	if err := server.Shutdown(ctx); err != nil {
		return err
	}
	select {
	case <-done:
		return s.Wait()
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close immediately closes the listener and active connections. It is the
// bounded-shutdown fallback; callers should prefer Shutdown first.
func (s *HTTPServer) Close() error {
	s.mu.RLock()
	if !s.started {
		s.mu.RUnlock()
		return ErrHTTPServerStopped
	}
	server := s.server
	done := s.done
	s.mu.RUnlock()
	err := server.Close()
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	<-done
	return errors.Join(err, s.Wait())
}

func (s *HTTPServer) serve() {
	err := s.server.Serve(s.listener)
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	s.mu.Lock()
	s.serveErr = err
	close(s.done)
	s.mu.Unlock()
}

func validateListenAddress(address string, allowUnsafeExternal bool) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrNonLoopbackAddress, err)
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return fmt.Errorf("%w: %q", ErrNonLoopbackAddress, host)
	}
	if !allowUnsafeExternal && ip != ipv4Loopback && ip != netip.IPv6Loopback() {
		return fmt.Errorf("%w: %q", ErrNonLoopbackAddress, host)
	}
	return nil
}

func validateBoundLoopback(address net.Addr) error {
	tcpAddress, ok := address.(*net.TCPAddr)
	if !ok || tcpAddress.IP == nil {
		return fmt.Errorf("%w: bound address %v", ErrNonLoopbackAddress, address)
	}
	ip, validIP := netip.AddrFromSlice(tcpAddress.IP)
	if !validIP || (ip != ipv4Loopback && ip != netip.IPv6Loopback()) {
		return fmt.Errorf("%w: bound address %v", ErrNonLoopbackAddress, address)
	}
	return nil
}

func withHealth(application http.Handler) http.Handler {
	if application == nil {
		application = http.NotFoundHandler()
	}
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/health" {
			application.ServeHTTP(response, request)
			return
		}
		response.Header().Set("Cache-Control", "no-store")
		response.Header().Set("Content-Type", "application/json; charset=utf-8")
		response.Header().Set("X-Content-Type-Options", "nosniff")
		switch request.Method {
		case http.MethodGet:
			response.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(response).Encode(map[string]string{"status": "ok"})
		case http.MethodHead:
			response.WriteHeader(http.StatusOK)
		default:
			response.Header().Set("Allow", "GET, HEAD")
			response.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
}
