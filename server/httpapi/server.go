//go:build linux

// Package httpapi owns the FastDB HTTP listener and registry lifecycle.
package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/registry"
)

const (
	defaultListenAddress = "127.0.0.1:8080"
	defaultConcurrency   = 32
	maxConcurrency       = 256
	defaultRequestBytes  = 2 << 20
	maxRequestBytes      = 32 << 20
)

// Config configures authenticated access or explicit loopback development.
// TLS is required for non-loopback listeners. DataRoot names a private registry directory.
type Config struct {
	DataRoot                string
	StudioDir               string
	ListenAddress           string
	LocalDevelopment        bool
	BootstrapAdminKeySHA256 string
	TLSCertFile             string
	TLSKeyFile              string
	MaxConcurrentRequests   int
	MaxRequestBytes         int64
	RequestsPerSecond       int
	RequestBurst            int
	Logger                  *slog.Logger
}

type serverState uint8

const (
	serverPending serverState = iota
	serverServing
	serverDraining
	serverStopped
)

// Server owns its listener and registry. It must not be copied.
type Server struct {
	logger            *slog.Logger
	studio            *studioBundle
	requestTelemetry  requestTelemetry
	mu                sync.Mutex
	state             serverState
	listener          net.Listener
	registry          *registry.Registry
	http              *http.Server
	slots             chan struct{}
	routes            *http.ServeMux
	maxRequestBytes   int64
	cursorSecret      [32]byte
	localDevelopment  bool
	adminKeyHash      [32]byte
	requestRate       *requestLimiter
	cleanupCancel     context.CancelFunc
	cleanupDone       chan struct{}
	jobs              *maintenanceQueue
	maintenanceAction func(*fastdb.DB, string) error
}

// ResolveConfig applies defaults and validates the effective server settings.
func ResolveConfig(config Config) (Config, error) {
	if config.ListenAddress == "" {
		config.ListenAddress = defaultListenAddress
	}
	if config.MaxConcurrentRequests == 0 {
		config.MaxConcurrentRequests = defaultConcurrency
	}
	if config.MaxRequestBytes == 0 {
		config.MaxRequestBytes = defaultRequestBytes
	}
	if config.RequestsPerSecond < 0 || config.RequestsPerSecond > maxRequestRate ||
		config.RequestBurst < 0 || config.RequestBurst > maxRequestBurst ||
		(config.RequestsPerSecond == 0 && config.RequestBurst != 0) {
		return Config{}, fastdb.InvalidArgument
	}
	if config.RequestBurst == 0 {
		config.RequestBurst = config.RequestsPerSecond
	}
	bootstrap := config.BootstrapAdminKeySHA256 != ""
	tlsEnabled := config.TLSCertFile != "" && config.TLSKeyFile != ""
	if config.DataRoot == "" || config.LocalDevelopment == bootstrap ||
		(config.TLSCertFile == "") != (config.TLSKeyFile == "") ||
		(tlsEnabled && config.LocalDevelopment) || !validListenAddress(config.ListenAddress, tlsEnabled) ||
		config.MaxConcurrentRequests < 1 || config.MaxConcurrentRequests > maxConcurrency ||
		config.MaxRequestBytes < 1 || config.MaxRequestBytes > maxRequestBytes {
		return Config{}, fastdb.InvalidArgument
	}
	if bootstrap {
		if _, err := bootstrapAdminHash(config.BootstrapAdminKeySHA256); err != nil {
			return Config{}, err
		}
	}
	return config, nil
}

// Open validates local configuration, opens the native registry and binds
// the listener. Requests begin when Serve runs.
func Open(config Config) (*Server, error) {
	config, err := ResolveConfig(config)
	if err != nil {
		return nil, err
	}
	var adminKeyHash [32]byte
	if !config.LocalDevelopment {
		adminKeyHash, err = bootstrapAdminHash(config.BootstrapAdminKeySHA256)
		if err != nil {
			return nil, err
		}
	}
	var cursorSecret [32]byte
	if _, err := rand.Read(cursorSecret[:]); err != nil {
		return nil, err
	}
	var tlsConfig *tls.Config
	if config.TLSCertFile != "" {
		pair, err := tls.LoadX509KeyPair(config.TLSCertFile, config.TLSKeyFile)
		if err != nil {
			return nil, err
		}
		tlsConfig = &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}
	}
	studio, err := loadStudio(config.StudioDir)
	if err != nil {
		return nil, err
	}
	reg, err := registry.Open(config.DataRoot)
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp", config.ListenAddress)
	if err != nil {
		return nil, errors.Join(err, reg.Close())
	}
	s := &Server{
		logger:            config.Logger,
		studio:            studio,
		registry:          reg,
		listener:          listener,
		slots:             make(chan struct{}, config.MaxConcurrentRequests),
		routes:            http.NewServeMux(),
		maxRequestBytes:   config.MaxRequestBytes,
		cursorSecret:      cursorSecret,
		localDevelopment:  config.LocalDevelopment,
		adminKeyHash:      adminKeyHash,
		jobs:              newMaintenanceQueue(maintenanceQueueCapacity, maintenanceHistoryLimit),
		maintenanceAction: runMaintenance,
	}
	if s.logger == nil {
		s.logger = slog.Default()
	}
	if config.RequestsPerSecond != 0 {
		s.requestRate = newRequestLimiter(config.RequestsPerSecond, config.RequestBurst, time.Now)
	}
	s.registerRoutes(s.registerRoute)
	s.registerRoute("/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, http.StatusNotFound, "not_found", "route does not exist")
	})
	s.http = &http.Server{
		Handler:           http.HandlerFunc(s.observeHTTP),
		ErrorLog:          log.New(transportLog{s.logger}, "", 0),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
		TLSConfig:         tlsConfig,
	}
	return s, nil
}

func (s *Server) registerRoutes(register func(string, http.HandlerFunc)) {
	register("/health", s.probe)
	register("/ready", s.probe)
	register("/metrics", s.metrics)
	register("/docs", documentationAsset("docs/index.html", "text/html; charset=utf-8"))
	register("/docs/explorer.js", documentationAsset("docs/explorer.js", "text/javascript; charset=utf-8"))
	register("/docs/explorer.css", documentationAsset("docs/explorer.css", "text/css; charset=utf-8"))
	register("/studio", s.studioPage)
	register("/studio/", s.studioPage)
	register("/studio/assets/{asset}", s.studioAsset)
	register("/api/v1/auth/keys", s.apiKeys)
	register("/api/v1/auth/keys/{keyID}", s.revokeAPIKey)
	register("/api/v1/jobs/{job}", s.maintenanceJob)
	register("/api/v1/openapi.json", s.openapi)
	register("/api/v1/system/info", s.systemInfo)
	register("/api/v1/backups/{backup}/restore", s.restoreDatabase)
	register("/api/v1/databases", s.databases)
	register("/api/v1/databases/{db}/permissions", s.databasePermissions)
	const database = "/api/v1/databases/{db}"
	const collection = database + "/collections/{collection}"
	const read, write, admin = registry.ReadOnly, registry.ReadWrite, registry.Admin
	add := func(pattern string, get, change registry.Permission, next http.HandlerFunc) {
		register(pattern, s.databaseAccess(get, change, next))
	}
	add(database, read, admin, s.database)
	add(database+"/stats", read, read, s.databaseStats)
	add(database+"/open", admin, admin, databaseLifecycle(s.registry.OpenDatabaseIfID))
	add(database+"/close", admin, admin, databaseLifecycle(s.registry.CloseDatabaseIfID))
	add(database+"/flush", admin, admin, s.databaseFlush)
	add(database+"/compact", admin, admin, s.databaseCompact)
	add(database+"/storage", read, read, s.databaseStorage)
	add(database+"/storage/{file}", read, read, s.databaseStorageFile)
	add(database+"/backups", admin, admin, s.databaseBackups)
	add(database+"/checkpoints", admin, admin, s.databaseCheckpoints)
	add(database+"/export", admin, admin, s.exportRaw)
	add(database+"/import", admin, admin, s.importRaw)
	add(database+"/kv/{key}", read, write, s.kvKey)
	add("POST "+database+"/kv/batch", write, write, s.kvBatch)
	add("POST "+database+"/kv/scan", read, read, s.kvScan)
	add("POST "+database+"/kv/compare-and-swap", write, write, s.kvCAS)
	add(database+"/collections", read, admin, s.collections)
	add(collection, read, admin, s.collection)
	add(collection+"/documents", write, write, s.insertDocument)
	add(documentRecordPattern, read, write, s.document)
	add(collection+"/batch", write, write, s.documentBatch)
	add(collection+"/schema", read, admin, s.schema)
	add(collection+"/schema/validate", read, read, s.validateSchema)
	add(collection+"/schema/compatibility", read, read, s.schemaCompatibility)
	add(collection+"/query", read, read, s.queryDocuments)
	add(collection+"/query/explain", read, read, s.explainQuery)
	add(collection+"/indexes", read, admin, s.indexes)
	add(collection+"/indexes/{index}", admin, admin, s.dropIndex)
	add(collection+"/indexes/{index}/rebuild", admin, admin, s.rebuildIndex)
}

func validListenAddress(address string, tlsEnabled bool) bool {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || ip.Zone() != "" || (!tlsEnabled && !ip.Unmap().IsLoopback()) {
		return false
	}
	_, err = strconv.ParseUint(port, 10, 16)
	return err == nil
}

// Addr returns the bound listener address, including an assigned port.
func (s *Server) Addr() net.Addr { return s.listener.Addr() }

// Serve accepts HTTP requests until the listener or server shuts down.
// Call Shutdown to release registry ownership even after a Serve error.
func (s *Server) Serve() error {
	s.mu.Lock()
	switch s.state {
	case serverPending:
		s.jobs.start(s.executeJob)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		s.cleanupCancel, s.cleanupDone = cancel, done
		go func() {
			defer close(done)
			s.cleanupRetired(ctx)
		}()
		s.state = serverServing
	case serverServing:
		s.mu.Unlock()
		return fastdb.Busy
	default:
		s.mu.Unlock()
		return fastdb.Closed
	}
	s.mu.Unlock()
	var err error
	if s.http.TLSConfig != nil {
		err = s.http.ServeTLS(s.listener, "", "")
	} else {
		err = s.http.Serve(s.listener)
	}
	s.mu.Lock()
	if s.state == serverServing {
		s.state = serverDraining
	}
	s.cleanupCancel()
	s.jobs.stop()
	s.mu.Unlock()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Shutdown stops admission and drains HTTP work before closing the registry.
// A timed out drain or a registry close error can be retried.
func (s *Server) Shutdown(ctx context.Context) error {
	if ctx == nil {
		return fastdb.InvalidArgument
	}
	s.mu.Lock()
	if s.state == serverStopped {
		s.mu.Unlock()
		return nil
	}
	s.state = serverDraining
	s.jobs.stop()
	if s.cleanupCancel != nil {
		s.cleanupCancel()
	}
	cleanupDone := s.cleanupDone
	s.mu.Unlock()
	if err := s.http.Shutdown(ctx); err != nil {
		return err
	}
	for _, done := range []<-chan struct{}{cleanupDone, s.jobs.done} {
		if done == nil {
			continue
		}
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	listenerErr := s.listener.Close()
	if errors.Is(listenerErr, net.ErrClosed) {
		listenerErr = nil
	}
	if err := s.registry.Close(); err != nil {
		return errors.Join(listenerErr, err)
	}
	s.mu.Lock()
	s.state = serverStopped
	s.mu.Unlock()
	return listenerErr
}

func (s *Server) ready() bool {
	s.mu.Lock()
	serving := s.state == serverServing
	s.mu.Unlock()
	if !serving {
		return false
	}
	_, err := s.registry.List()
	return err == nil
}
