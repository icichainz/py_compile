// Package embed provides an embedded Python server (FrankenPHP-style)
package embed

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/climate/py_compile/pkg/vfs"
)

// Server represents an embedded Python web server (like FrankenPHP)
type Server struct {
	interpreter *Interpreter
	config      ServerConfig
	httpServer  *http.Server
	workerPool  *WorkerPool
}

// ServerConfig holds server configuration
type ServerConfig struct {
	Host         string
	Port         int
	AppModule    string // e.g., "app:application"
	AppType      string // "wsgi" or "asgi"
	WorkerCount  int
	StaticDir    string
	StaticPrefix string
	Debug        bool
}

// WorkerPool manages Python execution with GIL awareness
type WorkerPool struct {
	interpreter *Interpreter
	requests    chan *workerRequest
	mu          sync.Mutex
}

type workerRequest struct {
	method   string
	path     string
	headers  map[string]string
	body     string
	response chan *workerResponse
}

type workerResponse struct {
	status  int
	headers map[string]string
	body    string
	err     error
}

// NewServer creates a new embedded Python server
func NewServer(cfg ServerConfig, v *vfs.VFS) (*Server, error) {
	if cfg.WorkerCount <= 0 {
		cfg.WorkerCount = 1 // Python GIL means we serialize anyway
	}
	if cfg.Port <= 0 {
		cfg.Port = 8000
	}
	if cfg.Host == "" {
		cfg.Host = "127.0.0.1"
	}
	if cfg.AppType == "" {
		cfg.AppType = "wsgi"
	}

	// Initialize the Python interpreter
	interp, err := Get()
	if err != nil {
		return nil, fmt.Errorf("failed to initialize Python: %w", err)
	}

	// Register VFS contents
	if v != nil {
		if err := interp.RegisterVFS(v); err != nil {
			return nil, fmt.Errorf("failed to register VFS: %w", err)
		}
	}

	return &Server{
		interpreter: interp,
		config:      cfg,
	}, nil
}

// Start starts the server
func (s *Server) Start(ctx context.Context) error {
	// Create worker pool
	s.workerPool = &WorkerPool{
		interpreter: s.interpreter,
		requests:    make(chan *workerRequest, 100),
	}

	// Start worker goroutine (single due to GIL)
	go s.workerPool.run(ctx)

	// Create HTTP server
	mux := http.NewServeMux()

	// Static file handler (if configured)
	if s.config.StaticDir != "" {
		prefix := s.config.StaticPrefix
		if prefix == "" {
			prefix = "/static/"
		}
		mux.Handle(prefix, http.StripPrefix(prefix, http.FileServer(http.Dir(s.config.StaticDir))))
	}

	// Main handler
	mux.HandleFunc("/", s.handleRequest)

	addr := fmt.Sprintf("%s:%d", s.config.Host, s.config.Port)
	s.httpServer = &http.Server{
		Addr:    addr,
		Handler: mux,
	}

	fmt.Printf("🐍 PyCompile Embedded Server running at http://%s\n", addr)
	fmt.Printf("   App: %s (%s)\n", s.config.AppModule, s.config.AppType)
	fmt.Printf("   Mode: Embedded Python (like FrankenPHP)\n")

	// Handle shutdown
	go func() {
		<-ctx.Done()
		s.Shutdown(context.Background())
	}()

	return s.httpServer.ListenAndServe()
}

// handleRequest handles incoming HTTP requests
func (s *Server) handleRequest(w http.ResponseWriter, r *http.Request) {
	// Read body
	body, _ := io.ReadAll(r.Body)

	// Extract headers
	headers := make(map[string]string)
	for k, v := range r.Header {
		if len(v) > 0 {
			headers[k] = v[0]
		}
	}

	// Create request
	req := &workerRequest{
		method:   r.Method,
		path:     r.URL.Path,
		headers:  headers,
		body:     string(body),
		response: make(chan *workerResponse, 1),
	}

	// Send to worker
	s.workerPool.requests <- req

	// Wait for response
	resp := <-req.response

	if resp.err != nil {
		http.Error(w, resp.err.Error(), http.StatusInternalServerError)
		return
	}

	// Write headers
	for k, v := range resp.headers {
		w.Header().Set(k, v)
	}

	// Write status
	w.WriteHeader(resp.status)

	// Write body
	w.Write([]byte(resp.body))
}

// run runs the worker pool
func (wp *WorkerPool) run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case req := <-wp.requests:
			resp := wp.handleRequest(req)
			req.response <- resp
		}
	}
}

// handleRequest processes a single request in the Python interpreter
func (wp *WorkerPool) handleRequest(req *workerRequest) *workerResponse {
	wp.mu.Lock()
	defer wp.mu.Unlock()

	wsgiResp, err := wp.interpreter.CallWSGI(
		"app:application", // TODO: make configurable
		req.method,
		req.path,
		req.headers,
		req.body,
	)

	if err != nil {
		return &workerResponse{
			status: 500,
			err:    err,
		}
	}

	// Parse status code from "200 OK" format
	statusCode := 200
	if wsgiResp.Status != "" {
		parts := strings.SplitN(wsgiResp.Status, " ", 2)
		if len(parts) > 0 {
			if code, err := strconv.Atoi(parts[0]); err == nil {
				statusCode = code
			}
		}
	}

	return &workerResponse{
		status:  statusCode,
		headers: wsgiResp.Headers,
		body:    wsgiResp.Body,
	}
}

// Shutdown gracefully shuts down the server
func (s *Server) Shutdown(ctx context.Context) error {
	if s.httpServer != nil {
		return s.httpServer.Shutdown(ctx)
	}
	return nil
}

// RunEmbeddedServer is a convenience function to run an embedded server
func RunEmbeddedServer(cfg ServerConfig, v *vfs.VFS) error {
	srv, err := NewServer(cfg, v)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Handle signals
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigChan
		fmt.Println("\n⏹️  Shutting down...")
		cancel()
	}()

	return srv.Start(ctx)
}

// EmbeddedExec executes Python code directly in the embedded interpreter
func EmbeddedExec(code string) (*ExecResult, error) {
	interp, err := Get()
	if err != nil {
		return nil, err
	}
	return interp.Exec(code)
}

// EmbeddedExecFile executes a Python file from the VFS
func EmbeddedExecFile(v *vfs.VFS, path string) (*ExecResult, error) {
	interp, err := Get()
	if err != nil {
		return nil, err
	}

	// Register all VFS files
	if err := interp.RegisterVFS(v); err != nil {
		return nil, err
	}

	// Execute the file
	content, err := v.ReadFile(path)
	if err != nil {
		return nil, err
	}

	return interp.Exec(string(content))
}

// QuickRun is a simple helper to run Python code
func QuickRun(code string) (string, error) {
	result, err := EmbeddedExec(code)
	if err != nil {
		return "", err
	}
	if result.Error != "" {
		return "", fmt.Errorf("%s", result.Error)
	}
	return result.Output, nil
}

// ImportModule imports a Python module and returns it as JSON
func ImportModule(moduleName string) (map[string]interface{}, error) {
	code := fmt.Sprintf(`
import json
import %s as mod
result = {}
for name in dir(mod):
    if not name.startswith('_'):
        obj = getattr(mod, name)
        try:
            result[name] = str(type(obj).__name__)
        except:
            pass
print(json.dumps(result))
`, moduleName)

	output, err := QuickRun(code)
	if err != nil {
		return nil, err
	}

	var result map[string]interface{}
	if err := json.Unmarshal([]byte(output), &result); err != nil {
		return nil, err
	}
	return result, nil
}
