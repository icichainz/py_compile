// Package vfs provides a virtual file system for embedding Python code and dependencies
package vfs

import (
	"archive/zip"
	"bytes"
	"embed"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// VFS represents a virtual file system that can combine multiple sources
type VFS struct {
	mu       sync.RWMutex
	layers   []fs.FS
	memory   map[string][]byte
	metadata map[string]FileMetadata
}

// FileMetadata stores information about virtual files
type FileMetadata struct {
	Size    int64
	Mode    fs.FileMode
	ModTime int64
	IsDir   bool
}

// New creates a new virtual file system
func New() *VFS {
	return &VFS{
		layers:   make([]fs.FS, 0),
		memory:   make(map[string][]byte),
		metadata: make(map[string]FileMetadata),
	}
}

// AddEmbedFS adds an embedded filesystem as a layer
func (v *VFS) AddEmbedFS(efs embed.FS) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.layers = append(v.layers, efs)
}

// AddFS adds any fs.FS implementation as a layer
func (v *VFS) AddFS(fsys fs.FS) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.layers = append(v.layers, fsys)
}

// AddMemoryFile adds a file directly to memory
func (v *VFS) AddMemoryFile(path string, content []byte, mode fs.FileMode) {
	v.mu.Lock()
	defer v.mu.Unlock()

	cleanPath := filepath.Clean(path)
	v.memory[cleanPath] = content
	v.metadata[cleanPath] = FileMetadata{
		Size:    int64(len(content)),
		Mode:    mode,
		ModTime: 0,
		IsDir:   false,
	}

	// Create parent directories in metadata
	dir := filepath.Dir(cleanPath)
	for dir != "." && dir != "/" {
		if _, exists := v.metadata[dir]; !exists {
			v.metadata[dir] = FileMetadata{
				Mode:  fs.ModeDir | 0755,
				IsDir: true,
			}
		}
		dir = filepath.Dir(dir)
	}
}

// ReadFile reads a file from the VFS
func (v *VFS) ReadFile(path string) ([]byte, error) {
	v.mu.RLock()
	defer v.mu.RUnlock()

	cleanPath := filepath.Clean(path)
	cleanPath = strings.TrimPrefix(cleanPath, "/")

	// Check memory first
	if content, ok := v.memory[cleanPath]; ok {
		return content, nil
	}

	// Check layers in reverse order (last added = highest priority)
	for i := len(v.layers) - 1; i >= 0; i-- {
		content, err := fs.ReadFile(v.layers[i], cleanPath)
		if err == nil {
			return content, nil
		}
	}

	return nil, &fs.PathError{Op: "read", Path: path, Err: fs.ErrNotExist}
}

// Open opens a file for reading
func (v *VFS) Open(path string) (fs.File, error) {
	v.mu.RLock()
	defer v.mu.RUnlock()

	cleanPath := filepath.Clean(path)
	cleanPath = strings.TrimPrefix(cleanPath, "/")

	// Check memory first
	if content, ok := v.memory[cleanPath]; ok {
		meta := v.metadata[cleanPath]
		return &memoryFile{
			Reader: bytes.NewReader(content),
			name:   filepath.Base(cleanPath),
			size:   meta.Size,
			mode:   meta.Mode,
		}, nil
	}

	// Check layers
	for i := len(v.layers) - 1; i >= 0; i-- {
		f, err := v.layers[i].Open(cleanPath)
		if err == nil {
			return f, nil
		}
	}

	return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
}

// Exists checks if a file exists in the VFS
func (v *VFS) Exists(path string) bool {
	_, err := v.ReadFile(path)
	return err == nil
}

// ReadDir reads a directory from the VFS
func (v *VFS) ReadDir(path string) ([]fs.DirEntry, error) {
	v.mu.RLock()
	defer v.mu.RUnlock()

	cleanPath := filepath.Clean(path)
	cleanPath = strings.TrimPrefix(cleanPath, "/")
	if cleanPath == "" {
		cleanPath = "."
	}

	entries := make(map[string]fs.DirEntry)

	// Collect from all layers
	for _, layer := range v.layers {
		dirEntries, err := fs.ReadDir(layer, cleanPath)
		if err == nil {
			for _, entry := range dirEntries {
				entries[entry.Name()] = entry
			}
		}
	}

	// Collect from memory
	prefix := cleanPath + "/"
	if cleanPath == "." {
		prefix = ""
	}
	for p, meta := range v.metadata {
		if strings.HasPrefix(p, prefix) {
			remainder := strings.TrimPrefix(p, prefix)
			if remainder != "" && !strings.Contains(remainder, "/") {
				entries[remainder] = &memoryDirEntry{
					name:  remainder,
					isDir: meta.IsDir,
					mode:  meta.Mode,
					size:  meta.Size,
				}
			}
		}
	}

	result := make([]fs.DirEntry, 0, len(entries))
	for _, entry := range entries {
		result = append(result, entry)
	}

	return result, nil
}

// LoadFromZip loads files from a zip archive into memory
func (v *VFS) LoadFromZip(data []byte) error {
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}

	for _, file := range reader.File {
		if file.FileInfo().IsDir() {
			continue
		}

		rc, err := file.Open()
		if err != nil {
			return err
		}

		content, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return err
		}

		v.AddMemoryFile(file.Name, content, file.Mode())
	}

	return nil
}

// ExportToZip exports the entire VFS to a zip archive
func (v *VFS) ExportToZip() ([]byte, error) {
	v.mu.RLock()
	defer v.mu.RUnlock()

	buf := new(bytes.Buffer)
	w := zip.NewWriter(buf)

	// Export memory files
	for path, content := range v.memory {
		meta := v.metadata[path]
		if meta.IsDir {
			continue
		}

		header := &zip.FileHeader{
			Name:   path,
			Method: zip.Deflate,
		}
		header.SetMode(meta.Mode)

		f, err := w.CreateHeader(header)
		if err != nil {
			return nil, err
		}

		if _, err := f.Write(content); err != nil {
			return nil, err
		}
	}

	// Export from layers
	for _, layer := range v.layers {
		err := fs.WalkDir(layer, ".", func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}

			// Skip if already in memory
			if _, exists := v.memory[path]; exists {
				return nil
			}

			content, err := fs.ReadFile(layer, path)
			if err != nil {
				return err
			}

			info, _ := d.Info()
			header := &zip.FileHeader{
				Name:   path,
				Method: zip.Deflate,
			}
			if info != nil {
				header.SetMode(info.Mode())
			}

			f, err := w.CreateHeader(header)
			if err != nil {
				return err
			}

			_, err = f.Write(content)
			return err
		})
		if err != nil {
			return nil, err
		}
	}

	if err := w.Close(); err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}

// ExtractTo extracts the VFS contents to a real directory
func (v *VFS) ExtractTo(destDir string) error {
	v.mu.RLock()
	defer v.mu.RUnlock()

	// Extract memory files
	for path, content := range v.memory {
		meta := v.metadata[path]
		if meta.IsDir {
			continue
		}

		destPath := filepath.Join(destDir, path)
		if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
			return err
		}

		if err := os.WriteFile(destPath, content, meta.Mode); err != nil {
			return err
		}
	}

	// Extract from layers
	for _, layer := range v.layers {
		err := fs.WalkDir(layer, ".", func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}

			content, err := fs.ReadFile(layer, path)
			if err != nil {
				return err
			}

			destPath := filepath.Join(destDir, path)
			if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
				return err
			}

			info, _ := d.Info()
			mode := fs.FileMode(0644)
			if info != nil {
				mode = info.Mode()
			}

			return os.WriteFile(destPath, content, mode)
		})
		if err != nil {
			return err
		}
	}

	return nil
}

// memoryFile implements fs.File for in-memory files
type memoryFile struct {
	*bytes.Reader
	name string
	size int64
	mode fs.FileMode
}

func (f *memoryFile) Stat() (fs.FileInfo, error) {
	return &memoryFileInfo{
		name: f.name,
		size: f.size,
		mode: f.mode,
	}, nil
}

func (f *memoryFile) Close() error {
	return nil
}

// memoryFileInfo implements fs.FileInfo
type memoryFileInfo struct {
	name string
	size int64
	mode fs.FileMode
}

func (fi *memoryFileInfo) Name() string       { return fi.name }
func (fi *memoryFileInfo) Size() int64        { return fi.size }
func (fi *memoryFileInfo) Mode() fs.FileMode  { return fi.mode }
func (fi *memoryFileInfo) ModTime() time.Time { return time.Time{} }
func (fi *memoryFileInfo) IsDir() bool        { return fi.mode.IsDir() }
func (fi *memoryFileInfo) Sys() any           { return nil }

// memoryDirEntry implements fs.DirEntry
type memoryDirEntry struct {
	name  string
	isDir bool
	mode  fs.FileMode
	size  int64
}

func (de *memoryDirEntry) Name() string               { return de.name }
func (de *memoryDirEntry) IsDir() bool                { return de.isDir }
func (de *memoryDirEntry) Type() fs.FileMode          { return de.mode.Type() }
func (de *memoryDirEntry) Info() (fs.FileInfo, error) {
	return &memoryFileInfo{
		name: de.name,
		size: de.size,
		mode: de.mode,
	}, nil
}
