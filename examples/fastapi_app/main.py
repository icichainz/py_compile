#!/usr/bin/env python3
"""FastAPI server for PyCompile demo."""

import os
import sys
from fastapi import FastAPI
import uvicorn

app = FastAPI(title="PyCompile FastAPI Demo")


@app.get("/")
async def root():
    """Home endpoint."""
    return {
        "message": "Hello from PyCompile!",
        "description": "This FastAPI app is running as a standalone binary with embedded Python 3.13"
    }


@app.get("/api/status")
async def status():
    """Status endpoint."""
    return {
        "status": "ok",
        "server": "PyCompile FastAPI Server",
        "message": "Running as a standalone binary!"
    }


@app.get("/api/info")
async def info():
    """System information endpoint."""
    return {
        "python_version": f"{sys.version_info.major}.{sys.version_info.minor}.{sys.version_info.micro}",
        "platform": sys.platform,
        "executable": sys.executable,
        "cwd": os.getcwd(),
    }


def main():
    """Start the FastAPI server."""
    port = 8000
    host = "0.0.0.0"

    # Simple argument parsing for port
    if len(sys.argv) > 1:
        try:
            port = int(sys.argv[1])
        except ValueError:
            pass

    print(f"Starting FastAPI server on http://{host}:{port}")
    print("Press Ctrl+C to stop")

    uvicorn.run(app, host=host, port=port, log_level="info")


if __name__ == "__main__":
    main()
