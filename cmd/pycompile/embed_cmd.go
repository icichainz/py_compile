// +build cgo

package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/climate/py_compile/pkg/embed"
	"github.com/climate/py_compile/pkg/vfs"
)

// Embed serve command (FrankenPHP-style)
var embedServeCmd = &cobra.Command{
	Use:   "embed-serve [project-dir]",
	Short: "Run with embedded Python interpreter (like FrankenPHP)",
	Long: `Run a Python WSGI application with a truly embedded Python interpreter.

Unlike the regular 'serve' command which spawns Python subprocesses,
this command embeds libpython directly into the Go process, similar to
how FrankenPHP embeds PHP.

Benefits:
  - No subprocess overhead
  - Shared memory between Go and Python
  - Faster request handling
  - True single-binary potential

Requirements:
  - CGO enabled
  - Python development headers (python3-dev)
  - libpython3.so or libpython3.dylib`,
	Args: cobra.MaximumNArgs(1),
	RunE: runEmbedServe,
}

var (
	embedHost    string
	embedPort    int
	embedApp     string
	embedWorkers int
	embedType    string
	embedDebug   bool
)

func init() {
	embedServeCmd.Flags().StringVar(&embedHost, "host", "127.0.0.1", "Host to bind to")
	embedServeCmd.Flags().IntVarP(&embedPort, "port", "p", 8000, "Port to listen on")
	embedServeCmd.Flags().StringVarP(&embedApp, "app", "a", "app:application", "Application module")
	embedServeCmd.Flags().IntVarP(&embedWorkers, "workers", "w", 1, "Number of workers (limited by GIL)")
	embedServeCmd.Flags().StringVar(&embedType, "type", "wsgi", "Application type (wsgi or asgi)")
	embedServeCmd.Flags().BoolVar(&embedDebug, "debug", false, "Enable debug mode")
	rootCmd.AddCommand(embedServeCmd)
}

func runEmbedServe(cmd *cobra.Command, args []string) error {
	projectDir := "."
	if len(args) > 0 {
		projectDir = args[0]
	}

	absDir, err := filepath.Abs(projectDir)
	if err != nil {
		return err
	}

	// Create VFS and add project files
	v := vfs.New()
	if err := addDirectoryToVFS(v, absDir, ""); err != nil {
		return fmt.Errorf("failed to load project: %w", err)
	}

	// Create embedded server
	cfg := embed.ServerConfig{
		Host:        embedHost,
		Port:        embedPort,
		AppModule:   embedApp,
		AppType:     embedType,
		WorkerCount: embedWorkers,
		Debug:       embedDebug,
	}

	srv, err := embed.NewServer(cfg, v)
	if err != nil {
		return fmt.Errorf("failed to create embedded server: %w", err)
	}

	// Handle shutdown
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigChan
		fmt.Println("\n⏹️  Shutting down embedded server...")
		cancel()
	}()

	return srv.Start(ctx)
}

// Embed run command
var embedRunCmd = &cobra.Command{
	Use:   "embed-run <code>",
	Short: "Execute Python code in the embedded interpreter",
	Long: `Execute Python code directly in the embedded Python interpreter.

This runs code without spawning a subprocess, using CGO to call
libpython directly.`,
	Args: cobra.ExactArgs(1),
	RunE: runEmbedExec,
}

func init() {
	rootCmd.AddCommand(embedRunCmd)
}

func runEmbedExec(cmd *cobra.Command, args []string) error {
	code := args[0]

	result, err := embed.EmbeddedExec(code)
	if err != nil {
		return err
	}

	if result.Output != "" {
		fmt.Print(result.Output)
	}
	if result.Error != "" {
		fmt.Fprint(os.Stderr, result.Error)
	}

	if result.ExitCode != 0 {
		os.Exit(result.ExitCode)
	}

	return nil
}

// Embed file command
var embedFileCmd = &cobra.Command{
	Use:   "embed-file <script.py>",
	Short: "Execute a Python file in the embedded interpreter",
	Args:  cobra.ExactArgs(1),
	RunE:  runEmbedFile,
}

func init() {
	rootCmd.AddCommand(embedFileCmd)
}

func runEmbedFile(cmd *cobra.Command, args []string) error {
	filePath := args[0]

	// Read the file
	content, err := os.ReadFile(filePath)
	if err != nil {
		return err
	}

	// Create VFS with the file's directory
	v := vfs.New()
	dir := filepath.Dir(filePath)
	if dir != "." {
		if err := addDirectoryToVFS(v, dir, ""); err != nil {
			return err
		}
	}
	v.AddMemoryFile(filepath.Base(filePath), content, 0644)

	// Execute
	result, err := embed.EmbeddedExecFile(v, filepath.Base(filePath))
	if err != nil {
		return err
	}

	if result.Output != "" {
		fmt.Print(result.Output)
	}
	if result.Error != "" {
		fmt.Fprint(os.Stderr, result.Error)
	}

	if result.ExitCode != 0 {
		os.Exit(result.ExitCode)
	}

	return nil
}

// REPL command for embedded interpreter
var embedReplCmd = &cobra.Command{
	Use:   "embed-repl",
	Short: "Start an interactive Python REPL in the embedded interpreter",
	RunE:  runEmbedRepl,
}

func init() {
	rootCmd.AddCommand(embedReplCmd)
}

func runEmbedRepl(cmd *cobra.Command, args []string) error {
	fmt.Println("🐍 PyCompile Embedded Python REPL")
	fmt.Println("   Type 'exit()' or Ctrl+D to quit")
	fmt.Println()

	// Initialize interpreter
	_, err := embed.Get()
	if err != nil {
		return err
	}
	defer embed.Finalize()

	// Simple REPL loop
	// Note: For a real REPL, you'd want readline support
	code := `
import code
import sys

# Create an interactive console
console = code.InteractiveConsole()
console.interact(banner='', exitmsg='Goodbye!')
`

	result, err := embed.EmbeddedExec(code)
	if err != nil {
		return err
	}

	if result.Error != "" {
		return fmt.Errorf("%s", result.Error)
	}

	return nil
}
