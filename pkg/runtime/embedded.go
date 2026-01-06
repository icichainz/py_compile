// Package runtime provides embedded Python runtime using go-embed-python
package runtime

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"

	"github.com/climate/py_compile/pkg/vfs"
	"github.com/kluctl/go-embed-python/python"
)

// EmbeddedRuntime represents a fully embedded Python runtime (no system Python required)
type EmbeddedRuntime struct {
	mu          sync.Mutex
	vfs         *vfs.VFS
	ep          *python.EmbeddedPython
	extractDir  string
	env         []string
	initialized bool
}

// EmbeddedConfig holds embedded runtime configuration
type EmbeddedConfig struct {
	VFS        *vfs.VFS
	ExtraEnv   []string // Additional environment variables
	ExtractDir string   // Directory to extract VFS (empty = temp dir)
}

// NewEmbedded creates a new embedded Python runtime (no system Python required)
func NewEmbedded(cfg EmbeddedConfig) (*EmbeddedRuntime, error) {
	r := &EmbeddedRuntime{
		vfs: cfg.VFS,
		env: cfg.ExtraEnv,
		extractDir: cfg.ExtractDir,
	}

	if r.vfs == nil {
		r.vfs = vfs.New()
	}

	return r, nil
}

// Initialize prepares the embedded runtime for execution
func (r *EmbeddedRuntime) Initialize(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.initialized {
		return nil
	}

	// Create extraction directory if not specified
	if r.extractDir == "" {
		tmpDir, err := os.MkdirTemp("", "pycompile-embedded-*")
		if err != nil {
			return fmt.Errorf("failed to create temp directory: %w", err)
		}
		r.extractDir = tmpDir
	}

	// Extract VFS contents to disk
	if err := r.vfs.ExtractTo(r.extractDir); err != nil {
		return fmt.Errorf("failed to extract VFS: %w", err)
	}

	// Initialize go-embed-python
	ep, err := python.NewEmbeddedPython("pycompile")
	if err != nil {
		return fmt.Errorf("failed to initialize embedded Python: %w", err)
	}
	r.ep = ep

	r.initialized = true
	return nil
}

// ExecFile executes a Python file using embedded Python
func (r *EmbeddedRuntime) ExecFile(ctx context.Context, filePath string, args ...string) (*ExecResult, error) {
	if err := r.Initialize(ctx); err != nil {
		return nil, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	// Resolve file path
	fullPath := filePath
	if !filepath.IsAbs(filePath) {
		if r.vfs.Exists(filePath) {
			fullPath = filepath.Join(r.extractDir, filePath)
		}
	}

	cmdArgs := append([]string{fullPath}, args...)
	return r.execPython(ctx, cmdArgs...)
}

// ExecCode executes Python code directly
func (r *EmbeddedRuntime) ExecCode(ctx context.Context, code string) (*ExecResult, error) {
	if err := r.Initialize(ctx); err != nil {
		return nil, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	return r.execPython(ctx, "-c", code)
}

// ExecModule executes a Python module
func (r *EmbeddedRuntime) ExecModule(ctx context.Context, module string, args ...string) (*ExecResult, error) {
	if err := r.Initialize(ctx); err != nil {
		return nil, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	cmdArgs := append([]string{"-m", module}, args...)
	return r.execPython(ctx, cmdArgs...)
}

// execPython runs the embedded Python interpreter with given arguments
func (r *EmbeddedRuntime) execPython(ctx context.Context, args ...string) (*ExecResult, error) {
	cmd, err := r.ep.PythonCmd(args...)
	if err != nil {
		return nil, fmt.Errorf("failed to create Python command: %w", err)
	}

	cmd.Dir = r.extractDir

	// Set up environment
	env := os.Environ()
	env = append(env, r.env...)

	// Add VFS paths to PYTHONPATH
	pythonPath := r.extractDir
	sitePackages := filepath.Join(r.extractDir, "site-packages")
	if _, err := os.Stat(sitePackages); err == nil {
		pythonPath = sitePackages + string(os.PathListSeparator) + pythonPath
	}
	if existing := os.Getenv("PYTHONPATH"); existing != "" {
		pythonPath = pythonPath + string(os.PathListSeparator) + existing
	}
	env = append(env, "PYTHONPATH="+pythonPath)
	cmd.Env = env

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err = cmd.Run()
	result := &ExecResult{
		Stdout: stdout.String(),
		Stderr: stderr.String(),
	}

	if exitErr, ok := err.(*exec.ExitError); ok {
		result.ExitCode = exitErr.ExitCode()
	} else if err != nil {
		return result, err
	}

	return result, nil
}

// InstallPackage installs a Python package using pip
func (r *EmbeddedRuntime) InstallPackage(ctx context.Context, packages ...string) error {
	if err := r.Initialize(ctx); err != nil {
		return err
	}

	sitePackages := filepath.Join(r.extractDir, "site-packages")
	if err := os.MkdirAll(sitePackages, 0755); err != nil {
		return fmt.Errorf("failed to create site-packages directory: %w", err)
	}

	args := append([]string{"install", "--target", sitePackages}, packages...)
	result, err := r.ExecModule(ctx, "pip", args...)
	if err != nil {
		return fmt.Errorf("pip install failed: %w\n%s", err, result.Stderr)
	}

	if result.ExitCode != 0 {
		return fmt.Errorf("pip install failed with exit code %d: %s", result.ExitCode, result.Stderr)
	}

	return nil
}

// GetExtractDir returns the extraction directory path
func (r *EmbeddedRuntime) GetExtractDir() string {
	return r.extractDir
}

// GetPythonCmd returns an exec.Cmd for Python with given arguments
func (r *EmbeddedRuntime) GetPythonCmd(args ...string) (*exec.Cmd, error) {
	if r.ep == nil {
		return nil, fmt.Errorf("runtime not initialized")
	}
	return r.ep.PythonCmd(args...)
}

// VFS returns the virtual file system
func (r *EmbeddedRuntime) VFS() *vfs.VFS {
	return r.vfs
}

// Cleanup removes temporary files
func (r *EmbeddedRuntime) Cleanup() error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.extractDir != "" {
		return os.RemoveAll(r.extractDir)
	}
	return nil
}

// StartREPL starts an interactive Python REPL using embedded Python
func (r *EmbeddedRuntime) StartREPL(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer) error {
	if err := r.Initialize(ctx); err != nil {
		return err
	}

	cmd, err := r.ep.PythonCmd()
	if err != nil {
		return fmt.Errorf("failed to create Python REPL command: %w", err)
	}

	cmd.Dir = r.extractDir
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	env := os.Environ()
	env = append(env, r.env...)
	pythonPath := r.extractDir
	if existing := os.Getenv("PYTHONPATH"); existing != "" {
		pythonPath = r.extractDir + string(os.PathListSeparator) + existing
	}
	env = append(env, "PYTHONPATH="+pythonPath)
	cmd.Env = env

	return cmd.Run()
}
