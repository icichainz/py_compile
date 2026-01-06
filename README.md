# PyCompile

A tool for bundling Python applications into standalone, self-contained binaries. Inspired by [Bun](https://bun.sh), PyCompile solves Python's distribution challenges by creating single-file executables that don't require a system Python installation.

## Features

- **Standalone Binaries**: Compile Python apps into single executables with embedded Python 3.13 runtime
- **Cross-Platform**: Build for Linux, macOS, and Windows from any platform
- **Native Extensions**: Full support for native Python extensions (numpy, pandas, etc.)
- **Web Server Mode**: Built-in WSGI/ASGI server with persistent worker pool
- **Fast Startup**: VFS caching and parallel extraction for optimized cold starts
- **Zero Dependencies**: Standalone binaries require no system Python installation

## Installation

### From Source

```bash
# Clone the repository
git clone https://github.com/yourusername/pycompile.git
cd pycompile

# Build the binary
go build -o pycompile ./cmd/pycompile

# Optional: Install to your PATH
sudo mv pycompile /usr/local/bin/
```

### Requirements

- Go 1.22 or later
- Python 3.13+ (only for building, not required at runtime for standalone binaries)

## Quick Start

### 1. Initialize a New Project

```bash
pycompile init myapp
cd myapp
```

This creates a `pycompile.json` configuration file and a sample `main.py`.

### 2. Compile to Standalone Binary

```bash
# Standalone mode (includes Python runtime, ~25-30MB)
pycompile compile . -o dist --standalone

# Run the binary
./dist/myapp
```

### 3. Run Without Compiling

```bash
pycompile run main.py
```

## Usage

### Commands

| Command | Description |
|---------|-------------|
| `init` | Initialize a new PyCompile project |
| `compile` | Compile Python project to standalone binary |
| `run` | Execute a Python script with embedded runtime |
| `serve` | Run WSGI/ASGI app with built-in server |
| `bundle` | Create distributable bundle (.pyz) without compiling |

### Compile Options

```bash
pycompile compile [path] [flags]

Flags:
  -o, --output string     Output directory (default "dist")
  -n, --name string       Output binary name
  -t, --target string     Target platform (linux-amd64, darwin-arm64, windows-amd64)
  --standalone            Include embedded Python runtime
  -v, --verbose           Enable verbose output
```

### Serve Options

```bash
pycompile serve [path] [flags]

Flags:
  --host string     Host to bind (default "127.0.0.1")
  --port int        Port to listen on (default 8000)
  --app string      WSGI/ASGI application (e.g., "main:app")
  --workers int     Number of worker processes (default 4)
  --type string     Application type: wsgi or asgi (default "wsgi")
  --debug           Enable debug mode
```

## Configuration

PyCompile uses `pycompile.json` for project configuration:

```json
{
  "name": "myapp",
  "version": "1.0.0",
  "entry": "main.py",
  "dependencies": [
    "requests",
    "pydantic>=2.0"
  ],
  "assets": [
    "templates/**/*",
    "static/**/*"
  ],
  "env": {
    "MY_ENV_VAR": "value"
  }
}
```

### Configuration Fields

| Field | Description |
|-------|-------------|
| `name` | Application name (used for output binary) |
| `version` | Application version |
| `entry` | Entry point script (default: `main.py`) |
| `dependencies` | List of pip dependencies |
| `assets` | Glob patterns for additional files to bundle |
| `env` | Environment variables to inject at runtime |

## Examples

### Simple CLI Application

```python
# main.py
import sys

def main():
    print(f"Hello from PyCompile!")
    print(f"Arguments: {sys.argv[1:]}")

if __name__ == "__main__":
    main()
```

```bash
pycompile compile . -o dist --standalone
./dist/myapp --help
```

### FastAPI Web Application

```python
# main.py
from fastapi import FastAPI

app = FastAPI()

@app.get("/")
def read_root():
    return {"message": "Hello, World!"}

if __name__ == "__main__":
    import uvicorn
    uvicorn.run(app, host="0.0.0.0", port=8000)
```

```json
{
  "name": "fastapi-demo",
  "version": "1.0.0",
  "entry": "main.py",
  "dependencies": ["fastapi", "uvicorn"]
}
```

```bash
pycompile compile . -o dist --standalone
./dist/fastapi-demo
```

### Django Application

```json
{
  "name": "django-demo",
  "version": "1.0.0",
  "entry": "manage.py",
  "dependencies": ["django>=4.2"],
  "assets": ["templates/**/*", "static/**/*", "*.sqlite3"],
  "env": {
    "DJANGO_SETTINGS_MODULE": "mysite.settings"
  }
}
```

```bash
pycompile compile . -o dist --standalone
./dist/django-demo runserver 0.0.0.0:8000
```

## How It Works

1. **Dependency Resolution**: PyCompile reads dependencies from `pycompile.json` or `requirements.txt` and installs them using the embedded Python's pip
2. **Virtual File System**: All Python files, dependencies, and assets are packaged into an embedded VFS (ZIP archive)
3. **Binary Generation**: A Go stub is generated that extracts the VFS and executes the Python entry point
4. **Runtime**: For standalone builds, the Python 3.13 interpreter is embedded directly in the binary

### Performance Optimizations

- **VFS Caching**: Extracted files are cached in `~/.cache/pycompile/` using content-addressed storage (SHA256)
- **Parallel Extraction**: ZIP extraction uses a worker pool for faster startup
- **Cache Bypass**: Use `--pycompile-no-cache` flag for temporary extraction (useful for debugging)

## Build Targets

| Target | Description |
|--------|-------------|
| `linux-amd64` | Linux x86_64 |
| `linux-arm64` | Linux ARM64 |
| `darwin-amd64` | macOS Intel |
| `darwin-arm64` | macOS Apple Silicon |
| `windows-amd64` | Windows x86_64 |

```bash
# Cross-compile for Linux from macOS
pycompile compile . -o dist --target linux-amd64 --standalone
```

## Project Structure

```
py_compile/
├── cmd/pycompile/       # CLI entry point
├── pkg/
│   ├── compiler/        # Compilation logic
│   ├── vfs/             # Virtual filesystem
│   ├── runtime/         # Python runtime wrapper
│   └── server/          # WSGI/ASGI web server
├── examples/            # Example applications
│   ├── hello/           # Simple CLI app
│   ├── webapp/          # WSGI application
│   ├── fastapi_app/     # FastAPI example
│   └── django_app/      # Django example
└── internal/            # Internal packages
```

## Limitations

- Native extensions must be compatible with Python 3.13
- Cross-compilation of native extensions requires appropriate build toolchains
- Binary size is ~25-30MB due to embedded Python runtime

## Contributing

Contributions are welcome! Please feel free to submit a Pull Request.

## License

MIT License - see [LICENSE](LICENSE) for details.
