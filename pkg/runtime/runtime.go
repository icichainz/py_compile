// Package runtime provides the Python runtime wrapper using go-embed-python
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
)

// Runtime represents an embedded Python runtime
type Runtime struct {
	mu           sync.Mutex
	vfs          *vfs.VFS
	pythonPath   string
	extractDir   string
	env          []string
	initialized  bool
}

// Config holds runtime configuration
type Config struct {
	VFS          *vfs.VFS
	PythonPath   string   // Path to Python executable (if using system Python)
	ExtraEnv     []string // Additional environment variables
	ExtractDir   string   // Directory to extract VFS (empty = temp dir)
}

// New creates a new Python runtime
func New(cfg Config) (*Runtime, error) {
	r := &Runtime{
		vfs:        cfg.VFS,
		pythonPath: cfg.PythonPath,
		env:        cfg.ExtraEnv,
		extractDir: cfg.ExtractDir,
	}

	if r.vfs == nil {
		r.vfs = vfs.New()
	}

	return r, nil
}

// Initialize prepares the runtime for execution
func (r *Runtime) Initialize(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.initialized {
		return nil
	}

	// Create extraction directory if not specified
	if r.extractDir == "" {
		tmpDir, err := os.MkdirTemp("", "pycompile-*")
		if err != nil {
			return fmt.Errorf("failed to create temp directory: %w", err)
		}
		r.extractDir = tmpDir
	}

	// Extract VFS contents to disk (required for standard Python imports)
	if err := r.vfs.ExtractTo(r.extractDir); err != nil {
		return fmt.Errorf("failed to extract VFS: %w", err)
	}

	// Find Python executable
	if r.pythonPath == "" {
		pythonPath, err := r.findPython()
		if err != nil {
			return err
		}
		r.pythonPath = pythonPath
	}

	r.initialized = true
	return nil
}

// findPython locates a Python executable
func (r *Runtime) findPython() (string, error) {
	// Check for embedded Python first
	embeddedPython := filepath.Join(r.extractDir, "python", "bin", "python3")
	if _, err := os.Stat(embeddedPython); err == nil {
		return embeddedPython, nil
	}

	// Fall back to system Python
	candidates := []string{"python3", "python"}
	for _, name := range candidates {
		path, err := exec.LookPath(name)
		if err == nil {
			return path, nil
		}
	}

	return "", fmt.Errorf("no Python interpreter found")
}

// ExecResult holds the result of a Python execution
type ExecResult struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

// ExecFile executes a Python file
func (r *Runtime) ExecFile(ctx context.Context, filePath string, args ...string) (*ExecResult, error) {
	if err := r.Initialize(ctx); err != nil {
		return nil, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	// Check if file exists in VFS
	fullPath := filePath
	if !filepath.IsAbs(filePath) {
		// Try VFS first
		if r.vfs.Exists(filePath) {
			fullPath = filepath.Join(r.extractDir, filePath)
		}
	}

	cmdArgs := append([]string{fullPath}, args...)
	return r.execPython(ctx, cmdArgs...)
}

// ExecCode executes Python code directly
func (r *Runtime) ExecCode(ctx context.Context, code string) (*ExecResult, error) {
	if err := r.Initialize(ctx); err != nil {
		return nil, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	return r.execPython(ctx, "-c", code)
}

// ExecModule executes a Python module
func (r *Runtime) ExecModule(ctx context.Context, module string, args ...string) (*ExecResult, error) {
	if err := r.Initialize(ctx); err != nil {
		return nil, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	cmdArgs := append([]string{"-m", module}, args...)
	return r.execPython(ctx, cmdArgs...)
}

// execPython runs the Python interpreter with given arguments
func (r *Runtime) execPython(ctx context.Context, args ...string) (*ExecResult, error) {
	cmd := exec.CommandContext(ctx, r.pythonPath, args...)
	cmd.Dir = r.extractDir

	// Set up environment
	env := os.Environ()
	env = append(env, r.env...)

	// Add VFS paths to PYTHONPATH
	pythonPath := r.extractDir
	if existing := os.Getenv("PYTHONPATH"); existing != "" {
		pythonPath = r.extractDir + string(os.PathListSeparator) + existing
	}
	env = append(env, "PYTHONPATH="+pythonPath)
	cmd.Env = env

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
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
func (r *Runtime) InstallPackage(ctx context.Context, packages ...string) error {
	if err := r.Initialize(ctx); err != nil {
		return err
	}

	args := append([]string{"install", "--target", filepath.Join(r.extractDir, "site-packages")}, packages...)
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
func (r *Runtime) GetExtractDir() string {
	return r.extractDir
}

// GetPythonPath returns the Python executable path
func (r *Runtime) GetPythonPath() string {
	return r.pythonPath
}

// VFS returns the virtual file system
func (r *Runtime) VFS() *vfs.VFS {
	return r.vfs
}

// Cleanup removes temporary files
func (r *Runtime) Cleanup() error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.extractDir != "" {
		return os.RemoveAll(r.extractDir)
	}
	return nil
}

// StartREPL starts an interactive Python REPL
func (r *Runtime) StartREPL(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer) error {
	if err := r.Initialize(ctx); err != nil {
		return err
	}

	cmd := exec.CommandContext(ctx, r.pythonPath)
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
