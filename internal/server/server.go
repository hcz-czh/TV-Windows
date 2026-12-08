// Package server is the local HTTP endpoint sources and the player talk to.
//
// Every source receives a proxy URL from proxyUrl(), and the player asks the
// same endpoint for media. That makes the server part of the protocol rather
// than an optional extra: a source that builds a proxy URL and never gets an
// answer appears broken in the UI.
//
// Java: app/src/main/java/com/fongmi/android/tv/server/{Server,Nano}.java
package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Ports is the range the Android app probes, from 9978 up to but excluding
// 9999. The desktop app keeps the same range so a subscription that hard-codes
// the port still works.
const (
	FirstPort = 9978
	LastPort  = 9999
)

// ErrNoPort reports that every candidate port was taken.
var ErrNoPort = errors.New("server: no free port in 9978-9998")

// Config configures a server.
type Config struct {
	// Sources resolves site keys for /proxy?siteKey=… Requests naming an
	// unknown key are refused, which is what a stale URL deserves.
	Sources *SourceTable
	// Assets serves the built-in pages under /assets/. Optional.
	Assets http.Handler
	// Root is the directory /file/ serves from. Empty disables /file/.
	Root string
	// LocalOnly binds 127.0.0.1 rather than every interface. Default true.
	LocalOnly bool
	// Logf receives one line per request. Optional.
	Logf func(format string, args ...any)
	// HTTP serves the plain /proxy?url= route and /file/. Optional; a
	// default client is created when it is nil.
	HTTP *http.Client
	// Cache backs the /cache endpoint a source uses for small values.
	// Optional; without it the endpoint answers 204.
	Cache CacheStore
}

// Server is a running local HTTP endpoint.
type Server struct {
	port     int
	listener net.Listener
	http     *http.Server
	config   Config
	once     sync.Once
}

// Start listens on the first free port of the Android range.
func Start(config Config) (*Server, error) {
	var lastErr error
	for port := FirstPort; port < LastPort; port++ {
		server, err := startOn(port, config)
		if err == nil {
			return server, nil
		}
		lastErr = err
	}
	return nil, fmt.Errorf("%w: %v", ErrNoPort, lastErr)
}

// StartOn listens on one specific port, which tests use to stay deterministic.
func StartOn(port int, config Config) (*Server, error) {
	if port < 0 || port > 65535 {
		return nil, fmt.Errorf("server: invalid port %d", port)
	}
	return startOn(port, config)
}

func startOn(port int, config Config) (*Server, error) {
	host := "0.0.0.0"
	if config.LocalOnly {
		host = "127.0.0.1"
	}
	listener, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	// Port 0 asks the system for a free port, which tests use; the bound
	// port has to be read back from the listener.
	bound := port
	if address, ok := listener.Addr().(*net.TCPAddr); ok {
		bound = address.Port
	}
	server := &Server{port: bound, listener: listener, config: config}
	server.http = &http.Server{
		Handler:           server.routes(),
		ReadHeaderTimeout: 15 * time.Second,
		// No write deadline: a proxied stream stays open as long as the
		// player keeps reading.
	}
	go func() { _ = server.http.Serve(listener) }()
	return server, nil
}

// Port returns the bound port.
func (s *Server) Port() int { return s.port }

// Address returns the loopback base URL without a trailing slash.
func (s *Server) Address() string { return "http://127.0.0.1:" + strconv.Itoa(s.port) }

// URL joins a path onto the loopback base URL.
func (s *Server) URL(path string) string {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return s.Address() + path
}

// ProxyURL is the prefix a source builds proxy addresses from.
//
// It matches Java: catvod's Proxy.getUrl plus the "do=jar&siteKey=" query that
// spider.proxyUrl() appends.
func (s *Server) ProxyURL() string { return s.URL("/proxy") }

// Close stops the server.
func (s *Server) Close() error {
	var err error
	s.once.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		err = s.http.Shutdown(ctx)
	})
	return err
}

// logf writes a request line when a logger is configured.
func (s *Server) logf(format string, args ...any) {
	if s.config.Logf != nil {
		s.config.Logf(format, args...)
	}
}

// Sources returns the table the server resolves site keys in, so that the
// caller registering a source and the server looking one up share it.
func (s *Server) Sources() *SourceTable { return s.config.Sources }
