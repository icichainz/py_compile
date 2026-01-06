// Package main provides the pycompile CLI tool
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/climate/py_compile/pkg/compiler"
	"github.com/climate/py_compile/pkg/runtime"
	"github.com/climate/py_compile/pkg/server"
	"github.com/climate/py_compile/pkg/vfs"
)

var version = "0.1.0"

func main() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

var rootCmd = &cobra.Command{
	Use:   "pycompile",
	Short: "PyCompile - Bundle and compile Python applications",
	Long: `PyCompile is a tool for bundling Python applications into standalone
executables with an embedded virtual file system, similar to Bun for JavaScript.

Features:
  - Compile Python projects to standalone binaries
  - Cross-platform compilation (Linux, macOS, Windows)
  - Embedded virtual file system for dependencies
  - WSGI/ASGI server mode with persistent workers
  - Fast startup with pre-bundled dependencies`,
	Version: version,
}

// Compile command
var compileCmd = &cobra.Command{
	Use:   "compile [project-dir]",
	Short: "Compile a Python project to a standalone binary",
	Long: `Compile a Python project to a standalone binary with all dependencies bundled.

The project should have either:
  - A pycompile.json configuration file
  - A main.py or app.py entry point with requirements.txt`,
	Args: cobra.MaximumNArgs(1),
	RunE: runCompile,
}

var (
	compileOutput     string
	compileTarget     string
	compileVerbose    bool
	compileStandalone bool
	compileName       string
)

func init() {
	compileCmd.Flags().StringVarP(&compileOutput, "output", "o", "dist", "Output directory")
	compileCmd.Flags().StringVarP(&compileTarget, "target", "t", "", "Target platform (e.g., linux-amd64, darwin-arm64)")
	compileCmd.Flags().BoolVarP(&compileVerbose, "verbose", "v", false, "Verbose output")
	compileCmd.Flags().BoolVar(&compileStandalone, "standalone", false, "Create fully standalone binary with embedded Python (no system Python required)")
	compileCmd.Flags().StringVarP(&compileName, "name", "n", "", "Output binary name (default: name from pycompile.json)")
	rootCmd.AddCommand(compileCmd)
}

func runCompile(cmd *cobra.Command, args []string) error {
	projectDir := "."
	if len(args) > 0 {
		projectDir = args[0]
	}

	absDir, err := filepath.Abs(projectDir)
	if err != nil {
		return err
	}

	target, err := compiler.ParseTarget(compileTarget)
	if err != nil {
		return err
	}

	mode := "standard"
	if compileStandalone {
		mode = "standalone (embedded Python)"
	}

	fmt.Printf("Compiling project: %s\n", absDir)
	fmt.Printf("   Target: %s\n", target)
	fmt.Printf("   Mode: %s\n", mode)

	ctx := context.Background()
	comp := compiler.New(compiler.Config{
		OutputDir: compileOutput,
		Verbose:   compileVerbose,
	})

	config, err := comp.LoadProject(ctx, absDir)
	if err != nil {
		return fmt.Errorf("failed to load project: %w", err)
	}

	// Override name if provided via flag
	if compileName != "" {
		config.Name = compileName
	}

	fmt.Printf("   Entry: %s\n", config.Entry)
	if len(config.Dependencies) > 0 {
		fmt.Printf("   Dependencies: %d packages\n", len(config.Dependencies))
	}

	var result *compiler.CompileResult
	if compileStandalone {
		fmt.Println("   Building with embedded Python runtime...")
		result, err = comp.CompileStandalone(ctx, config, target)
	} else {
		result, err = comp.Compile(ctx, config, target)
	}

	if err != nil {
		return fmt.Errorf("compilation failed: %w", err)
	}

	sizeMB := float64(result.Size) / 1024 / 1024
	if compileStandalone {
		fmt.Printf("Standalone binary created: %s (%.1f MB)\n", result.OutputPath, sizeMB)
		fmt.Println("   This binary includes an embedded Python interpreter - no system Python required!")
	} else {
		fmt.Printf("Binary created: %s (%d KB)\n", result.OutputPath, result.Size/1024)
	}
	return nil
}

// Serve command
var serveCmd = &cobra.Command{
	Use:   "serve [project-dir]",
	Short: "Run a Python web application with embedded server",
	Long: `Run a Python WSGI or ASGI application with an embedded high-performance server.

Similar to FrankenPHP, this creates persistent Python workers that handle
requests without the overhead of starting new processes.`,
	Args: cobra.MaximumNArgs(1),
	RunE: runServe,
}

var (
	serveHost    string
	servePort    int
	serveApp     string
	serveWorkers int
	serveType    string
	serveDebug   bool
)

func init() {
	serveCmd.Flags().StringVar(&serveHost, "host", "127.0.0.1", "Host to bind to")
	serveCmd.Flags().IntVarP(&servePort, "port", "p", 8000, "Port to listen on")
	serveCmd.Flags().StringVarP(&serveApp, "app", "a", "", "Application module (e.g., app:application)")
	serveCmd.Flags().IntVarP(&serveWorkers, "workers", "w", 4, "Number of worker processes")
	serveCmd.Flags().StringVar(&serveType, "type", "wsgi", "Application type (wsgi or asgi)")
	serveCmd.Flags().BoolVar(&serveDebug, "debug", false, "Enable debug mode")
	rootCmd.AddCommand(serveCmd)
}

func runServe(cmd *cobra.Command, args []string) error {
	projectDir := "."
	if len(args) > 0 {
		projectDir = args[0]
	}

	absDir, err := filepath.Abs(projectDir)
	if err != nil {
		return err
	}

	// Auto-detect app if not specified
	appModule := serveApp
	if appModule == "" {
		candidates := []string{"app:app", "app:application", "main:app", "wsgi:application"}
		for _, candidate := range candidates {
			appModule = candidate
			break
		}
	}

	// Create VFS and add project files
	vfsys := vfs.New()
	if err := addDirectoryToVFS(vfsys, absDir, ""); err != nil {
		return fmt.Errorf("failed to load project: %w", err)
	}

	// Create server
	srv, err := server.New(server.ServerConfig{
		Host:        serveHost,
		Port:        servePort,
		WorkerCount: serveWorkers,
		AppModule:   appModule,
		AppType:     serveType,
		Debug:       serveDebug,
	}, vfsys)
	if err != nil {
		return fmt.Errorf("failed to create server: %w", err)
	}

	// Handle shutdown
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigChan
		fmt.Println("\n⏹️  Shutting down...")
		cancel()
	}()

	return srv.Start(ctx)
}

// Run command
var runCmd = &cobra.Command{
	Use:   "run <script.py> [args...]",
	Short: "Run a Python script with the embedded runtime",
	Args:  cobra.MinimumNArgs(1),
	RunE:  runScript,
}

func init() {
	rootCmd.AddCommand(runCmd)
}

func runScript(cmd *cobra.Command, args []string) error {
	scriptPath := args[0]
	scriptArgs := args[1:]

	vfsys := vfs.New()

	// Add script directory to VFS
	scriptDir := filepath.Dir(scriptPath)
	if scriptDir != "." {
		if err := addDirectoryToVFS(vfsys, scriptDir, ""); err != nil {
			return err
		}
	}

	// Add script file
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		return err
	}
	vfsys.AddMemoryFile(filepath.Base(scriptPath), content, 0644)

	// Create runtime
	rt, err := runtime.New(runtime.Config{
		VFS: vfsys,
	})
	if err != nil {
		return err
	}
	defer rt.Cleanup()

	ctx := context.Background()
	result, err := rt.ExecFile(ctx, filepath.Base(scriptPath), scriptArgs...)
	if err != nil {
		return err
	}

	fmt.Print(result.Stdout)
	if result.Stderr != "" {
		fmt.Fprint(os.Stderr, result.Stderr)
	}

	if result.ExitCode != 0 {
		os.Exit(result.ExitCode)
	}

	return nil
}

// Bundle command
var bundleCmd = &cobra.Command{
	Use:   "bundle [project-dir]",
	Short: "Create a distributable bundle without compiling",
	Args:  cobra.MaximumNArgs(1),
	RunE:  runBundle,
}

var bundleOutput string

func init() {
	bundleCmd.Flags().StringVarP(&bundleOutput, "output", "o", "", "Output file (default: <name>.pyz)")
	rootCmd.AddCommand(bundleCmd)
}

func runBundle(cmd *cobra.Command, args []string) error {
	projectDir := "."
	if len(args) > 0 {
		projectDir = args[0]
	}

	absDir, err := filepath.Abs(projectDir)
	if err != nil {
		return err
	}

	ctx := context.Background()
	comp := compiler.New(compiler.Config{})

	config, err := comp.LoadProject(ctx, absDir)
	if err != nil {
		return err
	}

	bundle, err := comp.CreateBundle(ctx, config)
	if err != nil {
		return err
	}

	outputPath := bundleOutput
	if outputPath == "" {
		outputPath = config.Name + ".pyz"
	}

	if err := os.WriteFile(outputPath, bundle, 0644); err != nil {
		return err
	}

	fmt.Printf("✅ Bundle created: %s (%d KB)\n", outputPath, len(bundle)/1024)
	return nil
}

// Init command
var initCmd = &cobra.Command{
	Use:   "init [name]",
	Short: "Initialize a new PyCompile project",
	Args:  cobra.MaximumNArgs(1),
	RunE:  runInit,
}

func init() {
	rootCmd.AddCommand(initCmd)
}

func runInit(cmd *cobra.Command, args []string) error {
	name := "myapp"
	if len(args) > 0 {
		name = args[0]
	}

	// Create pycompile.json
	config := fmt.Sprintf(`{
  "name": "%s",
  "version": "0.1.0",
  "entry": "main.py",
  "dependencies": [],
  "assets": []
}
`, name)

	if err := os.WriteFile("pycompile.json", []byte(config), 0644); err != nil {
		return err
	}

	// Create main.py if it doesn't exist
	if _, err := os.Stat("main.py"); os.IsNotExist(err) {
		mainPy := `#!/usr/bin/env python3
"""Main entry point for the application."""


def main():
    print("Hello from PyCompile!")


if __name__ == "__main__":
    main()
`
		if err := os.WriteFile("main.py", []byte(mainPy), 0644); err != nil {
			return err
		}
		fmt.Println("✅ Created main.py")
	}

	fmt.Println("✅ Created pycompile.json")
	fmt.Println("\nNext steps:")
	fmt.Println("  1. Edit pycompile.json to configure your project")
	fmt.Println("  2. Add dependencies to the 'dependencies' array")
	fmt.Println("  3. Run 'pycompile compile' to build your binary")

	return nil
}

// Helper function to add a directory to VFS
func addDirectoryToVFS(vfsys *vfs.VFS, dir string, prefix string) error {
	return filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}

		// Skip hidden files and common non-essential paths
		if info.Name()[0] == '.' {
			return nil
		}
		relPath, _ := filepath.Rel(dir, path)
		for _, skip := range []string{"__pycache__", ".git", ".venv", "venv"} {
			if filepath.HasPrefix(relPath, skip) {
				return nil
			}
		}

		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}

		vfsPath := relPath
		if prefix != "" {
			vfsPath = filepath.Join(prefix, relPath)
		}
		vfsys.AddMemoryFile(vfsPath, content, info.Mode())
		return nil
	})
}
