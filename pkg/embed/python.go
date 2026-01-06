// Package embed provides an embedded Python interpreter using CGO
package embed

/*
#cgo CFLAGS: -I${SRCDIR}/../../python_include
#cgo darwin LDFLAGS: -L${SRCDIR}/../../python_lib -lpython3.12 -Wl,-rpath,${SRCDIR}/../../python_lib
#cgo linux LDFLAGS: -lpython3.12
#cgo CFLAGS: -Wno-unused-parameter -Wno-deprecated-declarations
#define PY_SSIZE_T_CLEAN
#include <Python.h>
#include <stdlib.h>
#include <string.h>

// Helper to convert Go string to Python object
static PyObject* goStringToPyString(const char* s) {
    return PyUnicode_FromString(s);
}

// Helper to get error info
static char* getErrorInfo() {
    PyObject *type, *value, *traceback;
    PyErr_Fetch(&type, &value, &traceback);
    if (value == NULL) {
        return NULL;
    }

    PyObject* str = PyObject_Str(value);
    if (str == NULL) {
        Py_XDECREF(type);
        Py_XDECREF(value);
        Py_XDECREF(traceback);
        return NULL;
    }

    const char* utf8 = PyUnicode_AsUTF8(str);
    char* result = utf8 ? strdup(utf8) : NULL;

    Py_DECREF(str);
    Py_XDECREF(type);
    Py_XDECREF(value);
    Py_XDECREF(traceback);

    return result;
}

// Run Python code and return result as string
static int runPythonCode(const char* code, char** output, char** error) {
    PyObject* mainModule = PyImport_AddModule("__main__");
    if (mainModule == NULL) {
        *error = getErrorInfo();
        return -1;
    }

    PyObject* globalDict = PyModule_GetDict(mainModule);

    // Redirect stdout/stderr
    PyRun_SimpleString(
        "import sys\n"
        "import io\n"
        "_pycompile_stdout = io.StringIO()\n"
        "_pycompile_stderr = io.StringIO()\n"
        "sys.stdout = _pycompile_stdout\n"
        "sys.stderr = _pycompile_stderr\n"
    );

    // Run the actual code
    PyObject* result = PyRun_String(code, Py_file_input, globalDict, globalDict);

    // Capture output
    PyObject* stdoutObj = PyObject_GetAttrString(PyImport_AddModule("sys"), "stdout");
    if (stdoutObj) {
        PyObject* getvalue = PyObject_GetAttrString(stdoutObj, "getvalue");
        if (getvalue) {
            PyObject* outStr = PyObject_CallNoArgs(getvalue);
            if (outStr) {
                const char* utf8 = PyUnicode_AsUTF8(outStr);
                if (utf8) {
                    *output = strdup(utf8);
                }
                Py_DECREF(outStr);
            }
            Py_DECREF(getvalue);
        }
        Py_DECREF(stdoutObj);
    }

    // Capture errors
    PyObject* stderrObj = PyObject_GetAttrString(PyImport_AddModule("sys"), "stderr");
    if (stderrObj) {
        PyObject* getvalue = PyObject_GetAttrString(stderrObj, "getvalue");
        if (getvalue) {
            PyObject* errStr = PyObject_CallNoArgs(getvalue);
            if (errStr) {
                const char* utf8 = PyUnicode_AsUTF8(errStr);
                if (utf8 && strlen(utf8) > 0) {
                    *error = strdup(utf8);
                }
                Py_DECREF(errStr);
            }
            Py_DECREF(getvalue);
        }
        Py_DECREF(stderrObj);
    }

    // Restore stdout/stderr
    PyRun_SimpleString(
        "import sys\n"
        "sys.stdout = sys.__stdout__\n"
        "sys.stderr = sys.__stderr__\n"
    );

    if (result == NULL) {
        if (*error == NULL) {
            *error = getErrorInfo();
        }
        return -1;
    }

    Py_DECREF(result);
    return 0;
}

// Add a module to the VFS registry using Python C-API directly
static int registerVFSModule(const char* path, const char* content, size_t contentLen) {
    // Get the _pycompile_vfs module from builtins
    PyObject* builtins = PyImport_ImportModule("builtins");
    if (builtins == NULL) {
        return -1;
    }

    PyObject* vfsModule = PyObject_GetAttrString(builtins, "_pycompile_vfs");
    Py_DECREF(builtins);

    if (vfsModule == NULL) {
        PyErr_Clear();
        return -1;
    }

    // Create path string and content bytes
    PyObject* pyPath = PyUnicode_FromString(path);
    PyObject* pyContent = PyBytes_FromStringAndSize(content, contentLen);

    if (pyPath == NULL || pyContent == NULL) {
        Py_XDECREF(pyPath);
        Py_XDECREF(pyContent);
        Py_DECREF(vfsModule);
        return -1;
    }

    // Call register method
    PyObject* result = PyObject_CallMethod(vfsModule, "register", "OO", pyPath, pyContent);

    Py_DECREF(pyPath);
    Py_DECREF(pyContent);
    Py_DECREF(vfsModule);

    if (result == NULL) {
        PyErr_Clear();
        return -1;
    }

    Py_DECREF(result);
    return 0;
}

// setupWSGIHandler sets up the WSGI handler in Python
static int setupWSGIHandler() {
    const char* code =
        "import json\n"
        "import io\n"
        "import sys\n"
        "import importlib\n"
        "\n"
        "def _pycompile_handle_wsgi(app_module, method, path, headers_json, body):\n"
        "    try:\n"
        "        # Parse app module\n"
        "        if ':' in app_module:\n"
        "            mod_name, app_name = app_module.split(':', 1)\n"
        "        else:\n"
        "            mod_name, app_name = app_module, 'application'\n"
        "\n"
        "        # Import and get app\n"
        "        mod = importlib.import_module(mod_name)\n"
        "        app = getattr(mod, app_name)\n"
        "\n"
        "        # Parse headers\n"
        "        headers_dict = json.loads(headers_json) if headers_json else {}\n"
        "\n"
        "        # Build environ\n"
        "        environ = {\n"
        "            'REQUEST_METHOD': method,\n"
        "            'SCRIPT_NAME': '',\n"
        "            'PATH_INFO': path,\n"
        "            'QUERY_STRING': '',\n"
        "            'SERVER_NAME': 'localhost',\n"
        "            'SERVER_PORT': '8000',\n"
        "            'SERVER_PROTOCOL': 'HTTP/1.1',\n"
        "            'wsgi.version': (1, 0),\n"
        "            'wsgi.url_scheme': 'http',\n"
        "            'wsgi.input': io.BytesIO(body.encode() if isinstance(body, str) else body),\n"
        "            'wsgi.errors': sys.stderr,\n"
        "            'wsgi.multithread': True,\n"
        "            'wsgi.multiprocess': False,\n"
        "            'wsgi.run_once': False,\n"
        "        }\n"
        "\n"
        "        for k, v in headers_dict.items():\n"
        "            key = k.upper().replace('-', '_')\n"
        "            if key == 'CONTENT_TYPE':\n"
        "                environ['CONTENT_TYPE'] = v\n"
        "            elif key == 'CONTENT_LENGTH':\n"
        "                environ['CONTENT_LENGTH'] = v\n"
        "            else:\n"
        "                environ['HTTP_' + key] = v\n"
        "\n"
        "        response_status = [None]\n"
        "        response_headers = [[]]\n"
        "        response_body = []\n"
        "\n"
        "        def start_response(status, headers, exc_info=None):\n"
        "            response_status[0] = status\n"
        "            response_headers[0] = headers\n"
        "            return response_body.append\n"
        "\n"
        "        result = app(environ, start_response)\n"
        "        for chunk in result:\n"
        "            if isinstance(chunk, bytes):\n"
        "                response_body.append(chunk.decode('utf-8', errors='replace'))\n"
        "            else:\n"
        "                response_body.append(str(chunk))\n"
        "        if hasattr(result, 'close'):\n"
        "            result.close()\n"
        "\n"
        "        return json.dumps({\n"
        "            'status': response_status[0] or '200 OK',\n"
        "            'headers': dict(response_headers[0]),\n"
        "            'body': ''.join(response_body)\n"
        "        })\n"
        "    except Exception as e:\n"
        "        import traceback\n"
        "        return json.dumps({\n"
        "            'status': '500 Internal Server Error',\n"
        "            'headers': {'Content-Type': 'text/plain'},\n"
        "            'body': f'Error: {e}\\n{traceback.format_exc()}'\n"
        "        })\n"
        "\n"
        "import builtins\n"
        "builtins._pycompile_handle_wsgi = _pycompile_handle_wsgi\n";

    return PyRun_SimpleString(code);
}

// callWSGIHandler calls the Python WSGI handler
static char* callWSGIHandler(const char* appModule, const char* method,
                              const char* path, const char* headers, const char* body) {
    PyObject* builtins = PyImport_ImportModule("builtins");
    if (!builtins) return NULL;

    PyObject* handler = PyObject_GetAttrString(builtins, "_pycompile_handle_wsgi");
    Py_DECREF(builtins);
    if (!handler) return NULL;

    PyObject* args = Py_BuildValue("(sssss)", appModule, method, path, headers, body);
    if (!args) {
        Py_DECREF(handler);
        return NULL;
    }

    PyObject* result = PyObject_CallObject(handler, args);
    Py_DECREF(args);
    Py_DECREF(handler);

    if (!result) {
        PyErr_Clear();
        return NULL;
    }

    const char* utf8 = PyUnicode_AsUTF8(result);
    char* ret = utf8 ? strdup(utf8) : NULL;
    Py_DECREF(result);

    return ret;
}
*/
import "C"

import (
	"encoding/json"
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"github.com/climate/py_compile/pkg/vfs"
)

// Interpreter represents an embedded Python interpreter
type Interpreter struct {
	mu          sync.Mutex
	initialized bool
	vfs         *vfs.VFS
}

// Global interpreter instance (Python has GIL, so single instance)
var (
	globalInterpreter *Interpreter
	initOnce          sync.Once
	initErr           error
)

// Initialize initializes the global Python interpreter
func Initialize() error {
	initOnce.Do(func() {
		runtime.LockOSThread() // Python requires consistent thread

		// Initialize Python
		C.Py_Initialize()

		if C.Py_IsInitialized() == 0 {
			initErr = fmt.Errorf("failed to initialize Python interpreter")
			return
		}

		// Set up the VFS module
		vfsModuleCode := `
import sys
import importlib.abc
import importlib.machinery

class PyCompileVFS:
    _files = {}

    @classmethod
    def register(cls, path, content):
        cls._files[path] = content

    @classmethod
    def get(cls, path):
        return cls._files.get(path)

    @classmethod
    def exists(cls, path):
        return path in cls._files

    @classmethod
    def list_files(cls):
        return list(cls._files.keys())

class VFSFinder(importlib.abc.MetaPathFinder):
    def find_spec(self, fullname, path, target=None):
        parts = fullname.split('.')

        # Check for package
        pkg_path = '/'.join(parts) + '/__init__.py'
        if PyCompileVFS.exists(pkg_path):
            return importlib.machinery.ModuleSpec(
                fullname,
                VFSLoader(pkg_path),
                is_package=True,
                origin='vfs://' + pkg_path
            )

        # Check for module
        mod_path = '/'.join(parts) + '.py'
        if PyCompileVFS.exists(mod_path):
            return importlib.machinery.ModuleSpec(
                fullname,
                VFSLoader(mod_path),
                is_package=False,
                origin='vfs://' + mod_path
            )

        return None

class VFSLoader(importlib.abc.SourceLoader):
    def __init__(self, path):
        self.path = path

    def get_filename(self, fullname):
        return 'vfs://' + self.path

    def get_data(self, path):
        if path.startswith('vfs://'):
            path = path[6:]
        content = PyCompileVFS.get(path)
        if content is None:
            raise FileNotFoundError(path)
        return content

# Install the finder
sys.meta_path.insert(0, VFSFinder())

# Export for C code
import builtins
builtins._pycompile_vfs = PyCompileVFS
`
		cCode := C.CString(vfsModuleCode)
		defer C.free(unsafe.Pointer(cCode))
		C.PyRun_SimpleString(cCode)

		// Set up WSGI handler
		C.setupWSGIHandler()

		globalInterpreter = &Interpreter{
			initialized: true,
			vfs:         vfs.New(),
		}
	})

	return initErr
}

// Get returns the global interpreter instance
func Get() (*Interpreter, error) {
	if err := Initialize(); err != nil {
		return nil, err
	}
	return globalInterpreter, nil
}

// Finalize shuts down the Python interpreter
func Finalize() {
	if globalInterpreter != nil && globalInterpreter.initialized {
		C.Py_Finalize()
		globalInterpreter.initialized = false
	}
}

// RegisterModule registers a Python module in the VFS
func (i *Interpreter) RegisterModule(path string, content []byte) error {
	i.mu.Lock()
	defer i.mu.Unlock()

	i.vfs.AddMemoryFile(path, content, 0644)

	cPath := C.CString(path)
	defer C.free(unsafe.Pointer(cPath))

	// Use CBytes for binary-safe content passing
	cContent := C.CBytes(content)
	defer C.free(cContent)

	C.registerVFSModule(cPath, (*C.char)(cContent), C.size_t(len(content)))
	return nil
}

// RegisterVFS registers all files from a VFS into the interpreter
func (i *Interpreter) RegisterVFS(v *vfs.VFS) error {
	return i.registerVFSDir(v, ".")
}

func (i *Interpreter) registerVFSDir(v *vfs.VFS, dir string) error {
	entries, err := v.ReadDir(dir)
	if err != nil {
		return nil // Directory doesn't exist or is empty
	}

	for _, entry := range entries {
		path := entry.Name()
		if dir != "." {
			path = dir + "/" + path
		}

		if entry.IsDir() {
			// Recurse into directory
			if err := i.registerVFSDir(v, path); err != nil {
				return err
			}
			continue
		}

		// Read and register file
		content, err := v.ReadFile(path)
		if err != nil {
			continue
		}

		// Register the file
		if err := i.RegisterModule(path, content); err != nil {
			return err
		}
	}
	return nil
}

// ExecResult holds the result of Python execution
type ExecResult struct {
	Output   string
	Error    string
	ExitCode int
}

// Exec executes Python code and returns the result
func (i *Interpreter) Exec(code string) (*ExecResult, error) {
	i.mu.Lock()
	defer i.mu.Unlock()

	if !i.initialized {
		return nil, fmt.Errorf("interpreter not initialized")
	}

	cCode := C.CString(code)
	defer C.free(unsafe.Pointer(cCode))

	var cOutput, cError *C.char

	ret := C.runPythonCode(cCode, &cOutput, &cError)

	result := &ExecResult{}
	if cOutput != nil {
		result.Output = C.GoString(cOutput)
		C.free(unsafe.Pointer(cOutput))
	}
	if cError != nil {
		result.Error = C.GoString(cError)
		C.free(unsafe.Pointer(cError))
	}

	if ret != 0 {
		result.ExitCode = 1
	}

	return result, nil
}

// ExecFile executes a Python file from the VFS
func (i *Interpreter) ExecFile(path string) (*ExecResult, error) {
	content, err := i.vfs.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("file not found in VFS: %s", path)
	}

	return i.Exec(string(content))
}

// WSGIResponse represents a WSGI response
type WSGIResponse struct {
	Status  string            `json:"status"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
}

// CallWSGI calls a WSGI application
func (i *Interpreter) CallWSGI(appModule, method, path string, headers map[string]string, body string) (*WSGIResponse, error) {
	i.mu.Lock()
	defer i.mu.Unlock()

	if !i.initialized {
		return nil, fmt.Errorf("interpreter not initialized")
	}

	headersJSON, _ := json.Marshal(headers)

	cAppModule := C.CString(appModule)
	cMethod := C.CString(method)
	cPath := C.CString(path)
	cHeaders := C.CString(string(headersJSON))
	cBody := C.CString(body)
	defer C.free(unsafe.Pointer(cAppModule))
	defer C.free(unsafe.Pointer(cMethod))
	defer C.free(unsafe.Pointer(cPath))
	defer C.free(unsafe.Pointer(cHeaders))
	defer C.free(unsafe.Pointer(cBody))

	// Call the Python WSGI handler
	cResult := C.callWSGIHandler(cAppModule, cMethod, cPath, cHeaders, cBody)
	if cResult == nil {
		return nil, fmt.Errorf("WSGI handler returned nil")
	}
	defer C.free(unsafe.Pointer(cResult))

	// Parse JSON response
	resultJSON := C.GoString(cResult)
	response := &WSGIResponse{
		Headers: make(map[string]string),
	}

	if err := json.Unmarshal([]byte(resultJSON), response); err != nil {
		return nil, fmt.Errorf("failed to parse WSGI response: %w", err)
	}

	return response, nil
}

// VFS returns the interpreter's virtual file system
func (i *Interpreter) VFS() *vfs.VFS {
	return i.vfs
}
