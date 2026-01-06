// Package compiler provides functionality to compile Python projects into standalone binaries
package compiler

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/climate/py_compile/pkg/embedded"
	"github.com/climate/py_compile/pkg/vfs"
)

// Target represents a compilation target platform
type Target struct {
	OS   string
	Arch string
}

// Common targets
var (
	TargetLinuxAMD64   = Target{OS: "linux", Arch: "amd64"}
	TargetLinuxARM64   = Target{OS: "linux", Arch: "arm64"}
	TargetDarwinAMD64  = Target{OS: "darwin", Arch: "amd64"}
	TargetDarwinARM64  = Target{OS: "darwin", Arch: "arm64"}
	TargetWindowsAMD64 = Target{OS: "windows", Arch: "amd64"}
)

// ParseTarget parses a target string like "linux-amd64" or "darwin-arm64"
func ParseTarget(s string) (Target, error) {
	if s == "" {
		return Target{OS: runtime.GOOS, Arch: runtime.GOARCH}, nil
	}

	parts := strings.Split(s, "-")
	if len(parts) != 2 {
		return Target{}, fmt.Errorf("invalid target format: %s (expected os-arch)", s)
	}

	return Target{OS: parts[0], Arch: parts[1]}, nil
}

func (t Target) String() string {
	return fmt.Sprintf("%s-%s", t.OS, t.Arch)
}

// Compiler handles the compilation of Python projects
type Compiler struct {
	vfs       *vfs.VFS
	outputDir string
	verbose   bool
}

// Config holds compiler configuration
type Config struct {
	OutputDir string
	Verbose   bool
}

// New creates a new compiler
func New(cfg Config) *Compiler {
	return &Compiler{
		vfs:       vfs.New(),
		outputDir: cfg.OutputDir,
		verbose:   cfg.Verbose,
	}
}

// ProjectConfig represents a pycompile project configuration
type ProjectConfig struct {
	Name         string            `json:"name"`
	Version      string            `json:"version"`
	Entry        string            `json:"entry"`
	Dependencies []string          `json:"dependencies"`
	Assets       []string          `json:"assets"`
	Env          map[string]string `json:"env"`
}

// LoadProject loads a Python project for compilation
func (c *Compiler) LoadProject(ctx context.Context, projectDir string) (*ProjectConfig, error) {
	// Look for pycompile.json config file
	configPath := filepath.Join(projectDir, "pycompile.json")
	configData, err := os.ReadFile(configPath)

	var config ProjectConfig
	if err == nil {
		if err := json.Unmarshal(configData, &config); err != nil {
			return nil, fmt.Errorf("failed to parse pycompile.json: %w", err)
		}
	} else {
		// Try to auto-detect entry point
		config = ProjectConfig{
			Name:    filepath.Base(projectDir),
			Version: "0.1.0",
		}

		// Look for common entry points
		candidates := []string{"main.py", "app.py", "__main__.py", "src/main.py"}
		for _, candidate := range candidates {
			if _, err := os.Stat(filepath.Join(projectDir, candidate)); err == nil {
				config.Entry = candidate
				break
			}
		}

		if config.Entry == "" {
			return nil, fmt.Errorf("no entry point found. Create pycompile.json or add main.py")
		}

		// Look for requirements.txt
		reqPath := filepath.Join(projectDir, "requirements.txt")
		if reqData, err := os.ReadFile(reqPath); err == nil {
			lines := strings.Split(string(reqData), "\n")
			for _, line := range lines {
				line = strings.TrimSpace(line)
				if line != "" && !strings.HasPrefix(line, "#") {
					config.Dependencies = append(config.Dependencies, line)
				}
			}
		}
	}

	// Add all Python files to VFS
	if err := c.addProjectFiles(projectDir, &config); err != nil {
		return nil, err
	}

	return &config, nil
}

// addProjectFiles adds all project files to the VFS
func (c *Compiler) addProjectFiles(projectDir string, config *ProjectConfig) error {
	return filepath.Walk(projectDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		// Skip hidden files and directories
		if strings.HasPrefix(info.Name(), ".") {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		// Skip common non-essential directories
		if info.IsDir() {
			skip := []string{"__pycache__", ".git", ".venv", "venv", "node_modules", ".pytest_cache"}
			for _, s := range skip {
				if info.Name() == s {
					return filepath.SkipDir
				}
			}
			return nil
		}

		// Include Python files and assets
		ext := filepath.Ext(path)
		include := false

		switch ext {
		case ".py", ".pyw", ".pyi":
			include = true
		case ".json", ".yaml", ".yml", ".toml", ".ini", ".cfg":
			include = true
		case ".txt", ".md", ".rst":
			include = true
		case ".html", ".css", ".js":
			include = true
		}

		// Check if file is in assets list
		relPath, _ := filepath.Rel(projectDir, path)
		for _, asset := range config.Assets {
			if matched, _ := filepath.Match(asset, relPath); matched {
				include = true
				break
			}
		}

		if include {
			content, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			c.vfs.AddMemoryFile(relPath, content, info.Mode())
		}

		return nil
	})
}

// InstallDependencies installs Python dependencies using system pip
func (c *Compiler) InstallDependencies(ctx context.Context, config *ProjectConfig, targetDir string) error {
	if len(config.Dependencies) == 0 {
		return nil
	}

	// Create a temporary requirements file
	reqFile := filepath.Join(targetDir, "requirements.txt")
	reqContent := strings.Join(config.Dependencies, "\n")
	if err := os.WriteFile(reqFile, []byte(reqContent), 0644); err != nil {
		return err
	}

	// Install dependencies using pip
	sitePackages := filepath.Join(targetDir, "site-packages")
	if err := os.MkdirAll(sitePackages, 0755); err != nil {
		return err
	}

	cmd := exec.CommandContext(ctx, "pip3", "install",
		"-r", reqFile,
		"--target", sitePackages,
		"--no-compile",
	)

	if c.verbose {
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
	}

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed to install dependencies: %w", err)
	}

	// Add installed packages to VFS
	return c.addSitePackagesToVFS(targetDir, sitePackages)
}

// InstallDependenciesWithEmbeddedPython installs dependencies using the embedded Python's pip
// This ensures native extensions are compiled for the correct Python version (3.13.1)
func (c *Compiler) InstallDependenciesWithEmbeddedPython(ctx context.Context, config *ProjectConfig, targetDir string) error {
	if len(config.Dependencies) == 0 {
		return nil
	}

	if c.verbose {
		fmt.Println("   Installing dependencies with embedded Python 3.13...")
	}

	// Create a temporary requirements file
	reqFile := filepath.Join(targetDir, "requirements.txt")
	reqContent := strings.Join(config.Dependencies, "\n")
	if err := os.WriteFile(reqFile, []byte(reqContent), 0644); err != nil {
		return err
	}

	// Create site-packages directory
	sitePackages := filepath.Join(targetDir, "site-packages")
	if err := os.MkdirAll(sitePackages, 0755); err != nil {
		return err
	}

	// Create a temporary Go program that uses go-embed-python to run pip
	pipInstallerDir, err := os.MkdirTemp("", "pycompile-pip-installer-*")
	if err != nil {
		return fmt.Errorf("failed to create pip installer directory: %w", err)
	}
	defer os.RemoveAll(pipInstallerDir)

	// Encode get-pip.py as base64 to embed in the generated Go program
	getPipB64 := base64.StdEncoding.EncodeToString(embedded.GetPipPy)

	// Generate the pip installer Go program that uses embedded get-pip.py
	pipInstallerCode := fmt.Sprintf(`package main

import (
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/kluctl/go-embed-python/python"
)

// Embedded get-pip.py (base64 encoded)
var getPipB64 = %q

func main() {
	ep, err := python.NewEmbeddedPython("pycompile-pip")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error initializing embedded Python: %%v\n", err)
		os.Exit(1)
	}

	// Check if pip is already installed (cached from previous run)
	checkCmd, _ := ep.PythonCmd("-m", "pip", "--version")
	if checkCmd.Run() != nil {
		// pip not installed, bootstrap it using embedded get-pip.py
		fmt.Println("   Bootstrapping pip in embedded Python (first run)...")

		// Decode and write get-pip.py to temp location
		getPipData, err := base64.StdEncoding.DecodeString(getPipB64)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error decoding get-pip.py: %%v\n", err)
			os.Exit(1)
		}

		getPipPath := filepath.Join(os.TempDir(), "pycompile-get-pip.py")
		if err := os.WriteFile(getPipPath, getPipData, 0644); err != nil {
			fmt.Fprintf(os.Stderr, "Error writing get-pip.py: %%v\n", err)
			os.Exit(1)
		}

		// Run get-pip.py with embedded Python
		bootstrapCmd, err := ep.PythonCmd(getPipPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error creating bootstrap command: %%v\n", err)
			os.Exit(1)
		}
		bootstrapCmd.Stdout = os.Stdout
		bootstrapCmd.Stderr = os.Stderr
		if err := bootstrapCmd.Run(); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to bootstrap pip: %%v\n", err)
			os.Exit(1)
		}
	} else {
		fmt.Println("   Using cached pip installation...")
	}

	// Now run pip install with the embedded Python
	fmt.Println("   Installing packages with embedded Python 3.13 pip...")
	cmd, err := ep.PythonCmd("-m", "pip", "install",
		"-r", %q,
		"--target", %q,
		"--no-compile",
		"--disable-pip-version-check",
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error creating pip command: %%v\n", err)
		os.Exit(1)
	}

	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			os.Exit(exitErr.ExitCode())
		}
		fmt.Fprintf(os.Stderr, "pip install failed: %%v\n", err)
		os.Exit(1)
	}
}
`, getPipB64, reqFile, sitePackages)

	// Write the pip installer program
	if err := os.WriteFile(filepath.Join(pipInstallerDir, "main.go"), []byte(pipInstallerCode), 0644); err != nil {
		return err
	}

	// Write go.mod for pip installer
	goModContent := `module pycompile_pip_installer

go 1.22

require github.com/kluctl/go-embed-python v0.0.0-3.13.1-20241219-1
`
	if err := os.WriteFile(filepath.Join(pipInstallerDir, "go.mod"), []byte(goModContent), 0644); err != nil {
		return err
	}

	// Run go mod tidy
	tidyCmd := exec.CommandContext(ctx, "go", "mod", "tidy")
	tidyCmd.Dir = pipInstallerDir
	tidyCmd.Env = os.Environ()
	if c.verbose {
		tidyCmd.Stdout = os.Stdout
		tidyCmd.Stderr = os.Stderr
	}
	if err := tidyCmd.Run(); err != nil {
		return fmt.Errorf("go mod tidy failed for pip installer: %w", err)
	}

	// Run the pip installer (go run .)
	runCmd := exec.CommandContext(ctx, "go", "run", ".")
	runCmd.Dir = pipInstallerDir
	runCmd.Env = os.Environ()

	var stderr bytes.Buffer
	if c.verbose {
		runCmd.Stdout = os.Stdout
		runCmd.Stderr = os.Stderr
	} else {
		runCmd.Stderr = &stderr
	}

	if err := runCmd.Run(); err != nil {
		if !c.verbose {
			return fmt.Errorf("pip install with embedded Python failed: %w\n%s", err, stderr.String())
		}
		return fmt.Errorf("pip install with embedded Python failed: %w", err)
	}

	// Add installed packages to VFS
	return c.addSitePackagesToVFS(targetDir, sitePackages)
}

// addSitePackagesToVFS adds all files from site-packages to the VFS
func (c *Compiler) addSitePackagesToVFS(targetDir, sitePackages string) error {
	return filepath.Walk(sitePackages, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}

		relPath, _ := filepath.Rel(targetDir, path)
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}

		c.vfs.AddMemoryFile(relPath, content, info.Mode())
		return nil
	})
}

// CompileResult holds the result of a compilation
type CompileResult struct {
	OutputPath string
	Size       int64
	Target     Target
}

// Compile compiles the project to a standalone binary
func (c *Compiler) Compile(ctx context.Context, config *ProjectConfig, target Target) (*CompileResult, error) {
	// Create output directory
	if c.outputDir == "" {
		c.outputDir = "dist"
	}

	// Make output directory absolute
	absOutputDir, err := filepath.Abs(c.outputDir)
	if err != nil {
		return nil, err
	}
	c.outputDir = absOutputDir

	if err := os.MkdirAll(c.outputDir, 0755); err != nil {
		return nil, err
	}

	// Create a temporary build directory
	buildDir, err := os.MkdirTemp("", "pycompile-build-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(buildDir)

	// Install dependencies
	if err := c.InstallDependencies(ctx, config, buildDir); err != nil {
		return nil, err
	}

	// Export VFS to a zip archive
	vfsData, err := c.vfs.ExportToZip()
	if err != nil {
		return nil, fmt.Errorf("failed to export VFS: %w", err)
	}

	// Generate the stub Go program
	stubCode := c.generateStub(config)
	stubPath := filepath.Join(buildDir, "main.go")
	if err := os.WriteFile(stubPath, []byte(stubCode), 0644); err != nil {
		return nil, err
	}

	// Write VFS data as embedded file
	vfsDataPath := filepath.Join(buildDir, "vfs_data.zip")
	if err := os.WriteFile(vfsDataPath, vfsData, 0644); err != nil {
		return nil, err
	}

	// Initialize Go module in build directory
	goModContent := `module pycompile_stub

go 1.22
`
	if err := os.WriteFile(filepath.Join(buildDir, "go.mod"), []byte(goModContent), 0644); err != nil {
		return nil, err
	}

	// Build the binary
	outputName := config.Name
	if target.OS == "windows" {
		outputName += ".exe"
	}
	outputPath := filepath.Join(c.outputDir, outputName)

	cmd := exec.CommandContext(ctx, "go", "build", "-o", outputPath, "-ldflags=-s -w", ".")
	cmd.Dir = buildDir
	cmd.Env = append(os.Environ(),
		"GOOS="+target.OS,
		"GOARCH="+target.Arch,
		"CGO_ENABLED=0",
	)

	var stderr bytes.Buffer
	if c.verbose {
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
	} else {
		cmd.Stderr = &stderr
	}

	if err := cmd.Run(); err != nil {
		if !c.verbose {
			return nil, fmt.Errorf("build failed: %w\n%s", err, stderr.String())
		}
		return nil, fmt.Errorf("build failed: %w", err)
	}

	// Get output file info
	info, err := os.Stat(outputPath)
	if err != nil {
		return nil, err
	}

	return &CompileResult{
		OutputPath: outputPath,
		Size:       info.Size(),
		Target:     target,
	}, nil
}

// generateStub generates the Go stub program that will be compiled
func (c *Compiler) generateStub(config *ProjectConfig) string {
	return fmt.Sprintf(`package main

import (
	"archive/zip"
	"bytes"
	_ "embed"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
)

//go:embed vfs_data.zip
var vfsData []byte

func main() {
	// Create temporary directory for extraction
	tmpDir, err := os.MkdirTemp("", "pycompile-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error creating temp directory: %%v\n", err)
		os.Exit(1)
	}
	defer os.RemoveAll(tmpDir)

	// Extract VFS
	if err := extractZip(vfsData, tmpDir); err != nil {
		fmt.Fprintf(os.Stderr, "Error extracting VFS: %%v\n", err)
		os.Exit(1)
	}

	// Find Python
	pythonPath, err := findPython()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %%v\n", err)
		os.Exit(1)
	}

	// Run the entry point
	entryPoint := filepath.Join(tmpDir, %q)
	cmd := exec.Command(pythonPath, entryPoint)
	cmd.Args = append(cmd.Args, os.Args[1:]...)
	cmd.Dir = tmpDir
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	// Set PYTHONPATH
	pythonPath_ := tmpDir
	if sp := filepath.Join(tmpDir, "site-packages"); dirExists(sp) {
		pythonPath_ = pythonPath_ + string(os.PathListSeparator) + sp
	}
	cmd.Env = append(os.Environ(), "PYTHONPATH="+pythonPath_)

	if err := cmd.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			os.Exit(exitErr.ExitCode())
		}
		fmt.Fprintf(os.Stderr, "Error running Python: %%v\n", err)
		os.Exit(1)
	}
}

func extractZip(data []byte, destDir string) error {
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}

	for _, file := range reader.File {
		path := filepath.Join(destDir, file.Name)

		if file.FileInfo().IsDir() {
			os.MkdirAll(path, 0755)
			continue
		}

		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return err
		}

		destFile, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, file.Mode())
		if err != nil {
			return err
		}

		srcFile, err := file.Open()
		if err != nil {
			destFile.Close()
			return err
		}

		_, err = io.Copy(destFile, srcFile)
		srcFile.Close()
		destFile.Close()
		if err != nil {
			return err
		}
	}

	return nil
}

func findPython() (string, error) {
	candidates := []string{"python3", "python"}
	for _, name := range candidates {
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
	}
	return "", fmt.Errorf("Python interpreter not found. Please install Python 3")
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
`, config.Entry)
}

// CreateBundle creates a distributable bundle (zip) without compiling
func (c *Compiler) CreateBundle(ctx context.Context, config *ProjectConfig) ([]byte, error) {
	// Create temp directory for dependencies
	tmpDir, err := os.MkdirTemp("", "pycompile-bundle-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)

	// Install dependencies
	if err := c.InstallDependencies(ctx, config, tmpDir); err != nil {
		return nil, err
	}

	// Export VFS
	return c.vfs.ExportToZip()
}

// VFS returns the compiler's virtual file system
func (c *Compiler) VFS() *vfs.VFS {
	return c.vfs
}

// CompileStandalone compiles the project to a truly standalone binary with embedded Python
// This uses go-embed-python to bundle the Python interpreter into the binary
func (c *Compiler) CompileStandalone(ctx context.Context, config *ProjectConfig, target Target) (*CompileResult, error) {
	// Create output directory
	if c.outputDir == "" {
		c.outputDir = "dist"
	}

	// Make output directory absolute
	absOutputDir, err := filepath.Abs(c.outputDir)
	if err != nil {
		return nil, err
	}
	c.outputDir = absOutputDir

	if err := os.MkdirAll(c.outputDir, 0755); err != nil {
		return nil, err
	}

	// Create a temporary build directory
	buildDir, err := os.MkdirTemp("", "pycompile-standalone-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(buildDir)

	// Install dependencies using embedded Python's pip
	// This ensures native extensions are compatible with the embedded Python 3.13.1
	if err := c.InstallDependenciesWithEmbeddedPython(ctx, config, buildDir); err != nil {
		return nil, err
	}

	// Export VFS to a zip archive
	vfsData, err := c.vfs.ExportToZip()
	if err != nil {
		return nil, fmt.Errorf("failed to export VFS: %w", err)
	}

	// Generate the standalone Go program with embedded Python
	stubCode := c.generateStandaloneStub(config)
	stubPath := filepath.Join(buildDir, "main.go")
	if err := os.WriteFile(stubPath, []byte(stubCode), 0644); err != nil {
		return nil, err
	}

	// Write VFS data as embedded file
	vfsDataPath := filepath.Join(buildDir, "vfs_data.zip")
	if err := os.WriteFile(vfsDataPath, vfsData, 0644); err != nil {
		return nil, err
	}

	// Initialize Go module in build directory with go-embed-python dependency
	goModContent := `module pycompile_standalone

go 1.22

require github.com/kluctl/go-embed-python v0.0.0-3.13.1-20241219-1
`
	if err := os.WriteFile(filepath.Join(buildDir, "go.mod"), []byte(goModContent), 0644); err != nil {
		return nil, err
	}

	// Run go mod tidy to resolve dependencies
	tidyCmd := exec.CommandContext(ctx, "go", "mod", "tidy")
	tidyCmd.Dir = buildDir
	tidyCmd.Env = os.Environ()

	var tidyStderr bytes.Buffer
	tidyCmd.Stderr = &tidyStderr
	if c.verbose {
		tidyCmd.Stdout = os.Stdout
		tidyCmd.Stderr = os.Stderr
	}

	if err := tidyCmd.Run(); err != nil {
		if !c.verbose {
			return nil, fmt.Errorf("go mod tidy failed: %w\n%s", err, tidyStderr.String())
		}
		return nil, fmt.Errorf("go mod tidy failed: %w", err)
	}

	// Build the binary
	outputName := config.Name
	if target.OS == "windows" {
		outputName += ".exe"
	}
	outputPath := filepath.Join(c.outputDir, outputName)

	cmd := exec.CommandContext(ctx, "go", "build", "-o", outputPath, "-ldflags=-s -w", ".")
	cmd.Dir = buildDir
	cmd.Env = append(os.Environ(),
		"GOOS="+target.OS,
		"GOARCH="+target.Arch,
		// Note: go-embed-python does NOT require CGO
		"CGO_ENABLED=0",
	)

	var stderr bytes.Buffer
	if c.verbose {
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
	} else {
		cmd.Stderr = &stderr
	}

	if err := cmd.Run(); err != nil {
		if !c.verbose {
			return nil, fmt.Errorf("build failed: %w\n%s", err, stderr.String())
		}
		return nil, fmt.Errorf("build failed: %w", err)
	}

	// Get output file info
	info, err := os.Stat(outputPath)
	if err != nil {
		return nil, err
	}

	return &CompileResult{
		OutputPath: outputPath,
		Size:       info.Size(),
		Target:     target,
	}, nil
}

// generateStandaloneStub generates the Go program with embedded Python runtime
// Includes VFS caching and parallel extraction for improved startup performance
func (c *Compiler) generateStandaloneStub(config *ProjectConfig) string {
	// Build environment variables string
	envSetup := ""
	for key, value := range config.Env {
		envSetup += fmt.Sprintf("\tos.Setenv(%q, %q)\n", key, value)
	}

	return fmt.Sprintf(`package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"

	"github.com/kluctl/go-embed-python/python"
)

//go:embed vfs_data.zip
var vfsData []byte

func main() {
	// Set up environment variables from config
%s
	// Determine extraction directory (cached or temp)
	var extractDir string
	var cleanup func()

	if shouldUseCache() {
		extractDir = getCacheDir()
		if !isCacheValid(extractDir) {
			fmt.Fprintln(os.Stderr, "Extracting application files (first run)...")
			if err := extractZipParallel(vfsData, extractDir); err != nil {
				fmt.Fprintf(os.Stderr, "Error extracting VFS: %%v\n", err)
				os.Exit(1)
			}
			writeMarkerFile(extractDir)
		}
		cleanup = func() {} // No cleanup for cached extraction
	} else {
		// Use temp directory when caching is disabled
		var err error
		extractDir, err = os.MkdirTemp("", "pycompile-*")
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error creating temp directory: %%v\n", err)
			os.Exit(1)
		}
		cleanup = func() { os.RemoveAll(extractDir) }
		if err := extractZipParallel(vfsData, extractDir); err != nil {
			fmt.Fprintf(os.Stderr, "Error extracting VFS: %%v\n", err)
			os.Exit(1)
		}
	}
	defer cleanup()

	// Initialize embedded Python (no system Python required!)
	ep, err := python.NewEmbeddedPython("pycompile")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error initializing embedded Python: %%v\n", err)
		os.Exit(1)
	}

	// Build the Python command
	entryPoint := filepath.Join(extractDir, %q)
	args := append([]string{entryPoint}, os.Args[1:]...)
	cmd, err := ep.PythonCmd(args...)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error creating Python command: %%v\n", err)
		os.Exit(1)
	}

	// Use current working directory for data persistence (SQLite, etc.)
	cwd, cwdErr := os.Getwd()
	if cwdErr != nil {
		cwd = extractDir
	}
	cmd.Dir = cwd
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	// Set PYTHONPATH to include extracted files and site-packages
	pythonPath := extractDir
	if sp := filepath.Join(extractDir, "site-packages"); dirExists(sp) {
		pythonPath = sp + string(os.PathListSeparator) + pythonPath
	}
	cmd.Env = append(os.Environ(), "PYTHONPATH="+pythonPath)

	if err := cmd.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			os.Exit(exitErr.ExitCode())
		}
		fmt.Fprintf(os.Stderr, "Error running Python: %%v\n", err)
		os.Exit(1)
	}
}

// shouldUseCache checks if caching should be used (default: yes)
func shouldUseCache() bool {
	for _, arg := range os.Args {
		if arg == "--pycompile-no-cache" {
			return false
		}
	}
	return true
}

// getCacheDir returns the cache directory path based on VFS content hash
func getCacheDir() string {
	// Compute SHA256 hash of VFS data for cache key
	hash := sha256.Sum256(vfsData)
	hashStr := hex.EncodeToString(hash[:])[:16] // Use first 16 chars

	// Use XDG_CACHE_HOME if set, otherwise ~/.cache
	cacheBase := os.Getenv("XDG_CACHE_HOME")
	if cacheBase == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			// Fallback to temp if home dir unavailable
			return filepath.Join(os.TempDir(), "pycompile-cache", hashStr)
		}
		cacheBase = filepath.Join(home, ".cache")
	}

	return filepath.Join(cacheBase, "pycompile", hashStr)
}

// isCacheValid checks if a valid cache exists
func isCacheValid(cacheDir string) bool {
	marker := filepath.Join(cacheDir, ".pycompile-cache")
	_, err := os.Stat(marker)
	return err == nil
}

// writeMarkerFile writes a marker file to indicate successful extraction
func writeMarkerFile(cacheDir string) error {
	marker := filepath.Join(cacheDir, ".pycompile-cache")
	return os.WriteFile(marker, []byte("v1"), 0644)
}

// extractZipParallel extracts zip data to destDir using parallel workers
func extractZipParallel(data []byte, destDir string) error {
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}

	// Phase 1: Create all directories first (sequential to avoid races)
	for _, file := range reader.File {
		if file.FileInfo().IsDir() {
			path := filepath.Join(destDir, file.Name)
			if err := os.MkdirAll(path, 0755); err != nil {
				return err
			}
		}
	}

	// Collect files to extract
	var files []*zip.File
	for _, file := range reader.File {
		if !file.FileInfo().IsDir() {
			files = append(files, file)
		}
	}

	if len(files) == 0 {
		return nil
	}

	// Phase 2: Extract files in parallel
	workers := runtime.NumCPU()
	if workers > 8 {
		workers = 8 // Cap at 8 to avoid too many open files
	}
	if workers < 1 {
		workers = 1
	}

	fileChan := make(chan *zip.File, len(files))
	var wg sync.WaitGroup
	var extractErr error
	var errMu sync.Mutex

	// Start workers
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for file := range fileChan {
				if err := extractFile(file, destDir); err != nil {
					errMu.Lock()
					if extractErr == nil {
						extractErr = err
					}
					errMu.Unlock()
				}
			}
		}()
	}

	// Send files to workers
	for _, file := range files {
		fileChan <- file
	}
	close(fileChan)
	wg.Wait()

	return extractErr
}

// extractFile extracts a single file from the zip
func extractFile(file *zip.File, destDir string) error {
	path := filepath.Join(destDir, file.Name)

	// Ensure parent directory exists
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}

	destFile, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, file.Mode())
	if err != nil {
		return err
	}
	defer destFile.Close()

	srcFile, err := file.Open()
	if err != nil {
		return err
	}
	defer srcFile.Close()

	_, err = io.Copy(destFile, srcFile)
	return err
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
`, envSetup, config.Entry)
}

// AddFile adds a file to the compiler's VFS
func (c *Compiler) AddFile(path string, content []byte) {
	c.vfs.AddMemoryFile(path, content, 0644)
}

// BundleInfo contains information about a bundle
type BundleInfo struct {
	Files       []string
	TotalSize   int64
	Config      *ProjectConfig
}

// AnalyzeBundle analyzes a VFS bundle
func AnalyzeBundle(data []byte) (*BundleInfo, error) {
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}

	info := &BundleInfo{
		Files: make([]string, 0, len(reader.File)),
	}

	for _, file := range reader.File {
		info.Files = append(info.Files, file.Name)
		info.TotalSize += int64(file.UncompressedSize64)

		// Look for config
		if file.Name == "pycompile.json" {
			rc, err := file.Open()
			if err != nil {
				continue
			}
			data, _ := io.ReadAll(rc)
			rc.Close()

			var config ProjectConfig
			if json.Unmarshal(data, &config) == nil {
				info.Config = &config
			}
		}
	}

	return info, nil
}
