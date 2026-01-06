// Package server provides a web server with embedded Python WSGI/ASGI support
package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/climate/py_compile/pkg/runtime"
	"github.com/climate/py_compile/pkg/vfs"
)

// Server represents a Python web server
type Server struct {
	mu         sync.RWMutex
	runtime    *runtime.Runtime
	vfs        *vfs.VFS
	httpServer *http.Server
	workers    []*Worker
	config     ServerConfig
}

// ServerConfig holds server configuration
type ServerConfig struct {
	Host         string
	Port         int
	WorkerCount  int
	AppModule    string // e.g., "app:application" for WSGI
	AppType      string // "wsgi" or "asgi"
	StaticDir    string
	StaticPrefix string
	Debug        bool
}

// Worker represents a Python worker process
type Worker struct {
	id        int
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	stdout    io.ReadCloser
	requests  chan *workerRequest
	responses chan *workerResponse
	ready     bool
	mu        sync.Mutex
}

type workerRequest struct {
	ID      string            `json:"id"`
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
}

type workerResponse struct {
	ID      string            `json:"id"`
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
	Error   string            `json:"error,omitempty"`
}

// New creates a new server
func New(cfg ServerConfig, vfsys *vfs.VFS) (*Server, error) {
	if cfg.WorkerCount <= 0 {
		cfg.WorkerCount = 4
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

	rt, err := runtime.New(runtime.Config{
		VFS: vfsys,
	})
	if err != nil {
		return nil, err
	}

	return &Server{
		runtime: rt,
		vfs:     vfsys,
		config:  cfg,
		workers: make([]*Worker, 0, cfg.WorkerCount),
	}, nil
}

// Start starts the server
func (s *Server) Start(ctx context.Context) error {
	// Initialize runtime
	if err := s.runtime.Initialize(ctx); err != nil {
		return fmt.Errorf("failed to initialize runtime: %w", err)
	}

	// Write the worker script
	if err := s.writeWorkerScript(); err != nil {
		return fmt.Errorf("failed to write worker script: %w", err)
	}

	// Start worker processes
	for i := 0; i < s.config.WorkerCount; i++ {
		worker, err := s.startWorker(ctx, i)
		if err != nil {
			s.Shutdown(ctx)
			return fmt.Errorf("failed to start worker %d: %w", i, err)
		}
		s.workers = append(s.workers, worker)
	}

	// Create HTTP server
	mux := http.NewServeMux()

	// Static file handler
	if s.config.StaticDir != "" {
		prefix := s.config.StaticPrefix
		if prefix == "" {
			prefix = "/static/"
		}
		staticPath := filepath.Join(s.runtime.GetExtractDir(), s.config.StaticDir)
		mux.Handle(prefix, http.StripPrefix(prefix, http.FileServer(http.Dir(staticPath))))
	}

	// Main handler
	mux.HandleFunc("/", s.handleRequest)

	addr := fmt.Sprintf("%s:%d", s.config.Host, s.config.Port)
	s.httpServer = &http.Server{
		Addr:    addr,
		Handler: mux,
	}

	// Start listening
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}

	fmt.Printf("🐍 PyCompile server running at http://%s\n", addr)
	fmt.Printf("   Workers: %d, App: %s (%s)\n", s.config.WorkerCount, s.config.AppModule, s.config.AppType)

	go func() {
		<-ctx.Done()
		s.Shutdown(context.Background())
	}()

	return s.httpServer.Serve(listener)
}

// writeWorkerScript writes the Python worker script to the extract directory
func (s *Server) writeWorkerScript() error {
	script := s.generateWorkerScript()
	workerPath := filepath.Join(s.runtime.GetExtractDir(), "_pycompile_worker.py")
	return os.WriteFile(workerPath, []byte(script), 0644)
}

// generateWorkerScript generates the Python worker script based on app type
func (s *Server) generateWorkerScript() string {
	if s.config.AppType == "asgi" {
		return s.generateASGIWorkerScript()
	}
	return s.generateWSGIWorkerScript()
}

func (s *Server) generateWSGIWorkerScript() string {
	return fmt.Sprintf(`#!/usr/bin/env python3
"""PyCompile WSGI Worker"""
import sys
import os
import json
import io
import importlib

# Add paths
sys.path.insert(0, os.getcwd())
site_packages = os.path.join(os.getcwd(), 'site-packages')
if os.path.exists(site_packages):
    sys.path.insert(0, site_packages)

def load_app():
    """Load the WSGI application."""
    module_path = %q
    if ':' in module_path:
        module_name, app_name = module_path.split(':', 1)
    else:
        module_name = module_path
        app_name = 'application'

    module = importlib.import_module(module_name)
    return getattr(module, app_name)

def handle_request(request_data):
    """Handle a single WSGI request."""
    app = load_app()

    # Build WSGI environ
    environ = {
        'REQUEST_METHOD': request_data['method'],
        'SCRIPT_NAME': '',
        'PATH_INFO': request_data['path'],
        'QUERY_STRING': request_data.get('query', ''),
        'SERVER_NAME': 'localhost',
        'SERVER_PORT': '8000',
        'SERVER_PROTOCOL': 'HTTP/1.1',
        'wsgi.version': (1, 0),
        'wsgi.url_scheme': 'http',
        'wsgi.input': io.BytesIO(request_data.get('body', '').encode()),
        'wsgi.errors': sys.stderr,
        'wsgi.multithread': False,
        'wsgi.multiprocess': True,
        'wsgi.run_once': False,
    }

    # Add headers
    for key, value in request_data.get('headers', {}).items():
        key = key.upper().replace('-', '_')
        if key == 'CONTENT_TYPE':
            environ['CONTENT_TYPE'] = value
        elif key == 'CONTENT_LENGTH':
            environ['CONTENT_LENGTH'] = value
        else:
            environ['HTTP_' + key] = value

    # Response storage
    response_started = False
    response_status = None
    response_headers = {}
    response_body = []

    def start_response(status, headers, exc_info=None):
        nonlocal response_started, response_status, response_headers
        response_started = True
        response_status = int(status.split()[0])
        response_headers = {k: v for k, v in headers}
        return response_body.append

    # Call the app
    try:
        result = app(environ, start_response)
        for chunk in result:
            if isinstance(chunk, bytes):
                response_body.append(chunk.decode('utf-8', errors='replace'))
            else:
                response_body.append(chunk)
        if hasattr(result, 'close'):
            result.close()
    except Exception as e:
        return {
            'id': request_data['id'],
            'status': 500,
            'headers': {'Content-Type': 'text/plain'},
            'body': f'Internal Server Error: {e}',
            'error': str(e)
        }

    return {
        'id': request_data['id'],
        'status': response_status or 200,
        'headers': response_headers,
        'body': ''.join(response_body)
    }

def main():
    """Main worker loop."""
    sys.stdout.write('READY\n')
    sys.stdout.flush()

    for line in sys.stdin:
        line = line.strip()
        if not line:
            continue

        try:
            request = json.loads(line)
            response = handle_request(request)
        except Exception as e:
            response = {
                'id': 'unknown',
                'status': 500,
                'headers': {},
                'body': str(e),
                'error': str(e)
            }

        sys.stdout.write(json.dumps(response) + '\n')
        sys.stdout.flush()

if __name__ == '__main__':
    main()
`, s.config.AppModule)
}

func (s *Server) generateASGIWorkerScript() string {
	return fmt.Sprintf(`#!/usr/bin/env python3
"""PyCompile ASGI Worker"""
import sys
import os
import json
import asyncio
import importlib

sys.path.insert(0, os.getcwd())
site_packages = os.path.join(os.getcwd(), 'site-packages')
if os.path.exists(site_packages):
    sys.path.insert(0, site_packages)

def load_app():
    """Load the ASGI application."""
    module_path = %q
    if ':' in module_path:
        module_name, app_name = module_path.split(':', 1)
    else:
        module_name = module_path
        app_name = 'app'

    module = importlib.import_module(module_name)
    return getattr(module, app_name)

async def handle_request(request_data):
    """Handle a single ASGI request."""
    app = load_app()

    # Build ASGI scope
    scope = {
        'type': 'http',
        'asgi': {'version': '3.0'},
        'http_version': '1.1',
        'method': request_data['method'],
        'scheme': 'http',
        'path': request_data['path'],
        'query_string': request_data.get('query', '').encode(),
        'root_path': '',
        'headers': [(k.lower().encode(), v.encode()) for k, v in request_data.get('headers', {}).items()],
        'server': ('localhost', 8000),
    }

    body = request_data.get('body', '').encode()
    body_sent = False

    response_started = False
    response_status = 200
    response_headers = {}
    response_body = []

    async def receive():
        nonlocal body_sent
        if not body_sent:
            body_sent = True
            return {'type': 'http.request', 'body': body, 'more_body': False}
        return {'type': 'http.disconnect'}

    async def send(message):
        nonlocal response_started, response_status, response_headers
        if message['type'] == 'http.response.start':
            response_started = True
            response_status = message['status']
            response_headers = {k.decode(): v.decode() for k, v in message.get('headers', [])}
        elif message['type'] == 'http.response.body':
            body = message.get('body', b'')
            if body:
                response_body.append(body.decode('utf-8', errors='replace'))

    try:
        await app(scope, receive, send)
    except Exception as e:
        return {
            'id': request_data['id'],
            'status': 500,
            'headers': {'Content-Type': 'text/plain'},
            'body': f'Internal Server Error: {e}',
            'error': str(e)
        }

    return {
        'id': request_data['id'],
        'status': response_status,
        'headers': response_headers,
        'body': ''.join(response_body)
    }

async def main():
    """Main worker loop."""
    sys.stdout.write('READY\n')
    sys.stdout.flush()

    loop = asyncio.get_event_loop()
    reader = asyncio.StreamReader()
    protocol = asyncio.StreamReaderProtocol(reader)
    await loop.connect_read_pipe(lambda: protocol, sys.stdin)

    while True:
        line = await reader.readline()
        if not line:
            break

        line = line.decode().strip()
        if not line:
            continue

        try:
            request = json.loads(line)
            response = await handle_request(request)
        except Exception as e:
            response = {
                'id': 'unknown',
                'status': 500,
                'headers': {},
                'body': str(e),
                'error': str(e)
            }

        sys.stdout.write(json.dumps(response) + '\n')
        sys.stdout.flush()

if __name__ == '__main__':
    asyncio.run(main())
`, s.config.AppModule)
}

// startWorker starts a Python worker process
func (s *Server) startWorker(ctx context.Context, id int) (*Worker, error) {
	workerScript := filepath.Join(s.runtime.GetExtractDir(), "_pycompile_worker.py")

	cmd := exec.CommandContext(ctx, s.runtime.GetPythonPath(), workerScript)
	cmd.Dir = s.runtime.GetExtractDir()

	// Set up environment
	env := os.Environ()
	pythonPath := s.runtime.GetExtractDir()
	sitePackages := filepath.Join(s.runtime.GetExtractDir(), "site-packages")
	if _, err := os.Stat(sitePackages); err == nil {
		pythonPath = pythonPath + string(os.PathListSeparator) + sitePackages
	}
	env = append(env, "PYTHONPATH="+pythonPath)
	cmd.Env = env

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}

	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		return nil, err
	}

	worker := &Worker{
		id:        id,
		cmd:       cmd,
		stdin:     stdin,
		stdout:    stdout,
		requests:  make(chan *workerRequest, 100),
		responses: make(chan *workerResponse, 100),
	}

	// Wait for READY signal
	reader := bufio.NewReader(stdout)
	line, err := reader.ReadString('\n')
	if err != nil {
		cmd.Process.Kill()
		return nil, fmt.Errorf("worker failed to start: %w", err)
	}
	if line != "READY\n" {
		cmd.Process.Kill()
		return nil, fmt.Errorf("unexpected worker response: %s", line)
	}

	worker.ready = true

	// Start response reader goroutine
	go func() {
		scanner := bufio.NewScanner(reader)
		for scanner.Scan() {
			var resp workerResponse
			if err := json.Unmarshal(scanner.Bytes(), &resp); err != nil {
				continue
			}
			worker.responses <- &resp
		}
	}()

	return worker, nil
}

// handleRequest handles incoming HTTP requests
func (s *Server) handleRequest(w http.ResponseWriter, r *http.Request) {
	// Get an available worker
	worker := s.getWorker()
	if worker == nil {
		http.Error(w, "No workers available", http.StatusServiceUnavailable)
		return
	}

	// Build request
	body, _ := io.ReadAll(r.Body)
	headers := make(map[string]string)
	for k, v := range r.Header {
		if len(v) > 0 {
			headers[k] = v[0]
		}
	}

	reqID := fmt.Sprintf("%d-%d", time.Now().UnixNano(), worker.id)
	req := &workerRequest{
		ID:      reqID,
		Method:  r.Method,
		Path:    r.URL.Path,
		Headers: headers,
		Body:    string(body),
	}

	// Send request to worker
	worker.mu.Lock()
	reqJSON, _ := json.Marshal(req)
	_, err := worker.stdin.Write(append(reqJSON, '\n'))
	worker.mu.Unlock()

	if err != nil {
		http.Error(w, "Worker communication error", http.StatusInternalServerError)
		return
	}

	// Wait for response
	select {
	case resp := <-worker.responses:
		if resp.Error != "" && s.config.Debug {
			fmt.Fprintf(os.Stderr, "Worker error: %s\n", resp.Error)
		}

		for k, v := range resp.Headers {
			w.Header().Set(k, v)
		}
		w.WriteHeader(resp.Status)
		w.Write([]byte(resp.Body))

	case <-time.After(30 * time.Second):
		http.Error(w, "Request timeout", http.StatusGatewayTimeout)
	}
}

// getWorker returns an available worker (round-robin)
var workerIndex int
var workerMu sync.Mutex

func (s *Server) getWorker() *Worker {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if len(s.workers) == 0 {
		return nil
	}

	workerMu.Lock()
	defer workerMu.Unlock()

	worker := s.workers[workerIndex%len(s.workers)]
	workerIndex++
	return worker
}

// Shutdown gracefully shuts down the server
func (s *Server) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Stop HTTP server
	if s.httpServer != nil {
		s.httpServer.Shutdown(ctx)
	}

	// Stop workers
	for _, worker := range s.workers {
		if worker.cmd != nil && worker.cmd.Process != nil {
			worker.stdin.Close()
			worker.cmd.Process.Kill()
		}
	}

	// Cleanup runtime
	if s.runtime != nil {
		s.runtime.Cleanup()
	}

	return nil
}
