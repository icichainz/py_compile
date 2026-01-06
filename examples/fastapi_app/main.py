#!/usr/bin/env python3
"""Simple HTTP server for PyCompile demo (no external dependencies)."""

import os
import sys
import json
from http.server import HTTPServer, BaseHTTPRequestHandler


class RequestHandler(BaseHTTPRequestHandler):
    """Simple HTTP request handler."""

    def do_GET(self):
        """Handle GET requests."""
        if self.path == "/":
            self.send_html_response(self.get_home_page())
        elif self.path == "/api/status":
            self.send_json_response({
                "status": "ok",
                "server": "PyCompile HTTP Server",
                "message": "Running as a standalone binary!"
            })
        elif self.path == "/api/info":
            self.send_json_response({
                "python_version": f"{sys.version_info.major}.{sys.version_info.minor}.{sys.version_info.micro}",
                "platform": sys.platform,
                "executable": sys.executable,
                "cwd": os.getcwd(),
                "path": sys.path[:5],
            })
        else:
            self.send_error(404, "Not Found")

    def send_html_response(self, content):
        """Send HTML response."""
        self.send_response(200)
        self.send_header("Content-Type", "text/html")
        self.send_header("Content-Length", str(len(content)))
        self.end_headers()
        self.wfile.write(content.encode())

    def send_json_response(self, data):
        """Send JSON response."""
        content = json.dumps(data, indent=2)
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(content)))
        self.end_headers()
        self.wfile.write(content.encode())

    def log_message(self, format, *args):
        """Log HTTP request."""
        print(f"{self.address_string()} - {format % args}")

    def get_home_page(self):
        """Generate home page HTML."""
        python_version = f"{sys.version_info.major}.{sys.version_info.minor}.{sys.version_info.micro}"
        return f"""<!DOCTYPE html>
<html>
<head>
    <title>PyCompile HTTP Server</title>
    <style>
        body {{
            font-family: system-ui, -apple-system, sans-serif;
            max-width: 800px;
            margin: 50px auto;
            padding: 20px;
            background: linear-gradient(135deg, #009688 0%, #00796b 100%);
            min-height: 100vh;
        }}
        .container {{
            background: white;
            padding: 40px;
            border-radius: 16px;
            box-shadow: 0 20px 60px rgba(0,0,0,0.3);
        }}
        h1 {{ color: #1a1a2e; margin-bottom: 10px; }}
        .subtitle {{ color: #666; font-size: 1.2em; margin-bottom: 30px; }}
        .badge {{
            display: inline-block;
            background: #10b981;
            color: white;
            padding: 4px 12px;
            border-radius: 20px;
            font-size: 0.9em;
            margin-right: 8px;
        }}
        .badge.python {{ background: #3776ab; }}
        .endpoints {{
            background: #f8fafc;
            padding: 20px;
            border-radius: 8px;
            margin-top: 20px;
        }}
        .endpoints h3 {{ margin-top: 0; color: #334155; }}
        .endpoints ul {{ margin: 0; padding-left: 20px; }}
        .endpoints li {{ margin: 8px 0; }}
        .endpoints a {{ color: #009688; text-decoration: none; }}
        .endpoints a:hover {{ text-decoration: underline; }}
    </style>
</head>
<body>
    <div class="container">
        <h1>PyCompile HTTP Server</h1>
        <p class="subtitle">A pure Python HTTP server running as a standalone binary</p>

        <p>
            <span class="badge python">Python {python_version}</span>
            <span class="badge">PyCompile</span>
            <span class="badge">Standalone</span>
        </p>

        <p>This is a simple HTTP server compiled into a standalone binary with an embedded
        Python interpreter - no system Python or external dependencies required!</p>

        <div class="endpoints">
            <h3>API Endpoints</h3>
            <ul>
                <li><a href="/api/status">/api/status</a> - Server status (JSON)</li>
                <li><a href="/api/info">/api/info</a> - System information (JSON)</li>
            </ul>
        </div>
    </div>
</body>
</html>"""


def main():
    """Start the HTTP server."""
    port = 8000
    host = "0.0.0.0"

    # Simple argument parsing for port
    if len(sys.argv) > 1:
        try:
            port = int(sys.argv[1])
        except ValueError:
            pass

    server = HTTPServer((host, port), RequestHandler)
    print(f"Starting HTTP server on http://{host}:{port}")
    print("Press Ctrl+C to stop")

    try:
        server.serve_forever()
    except KeyboardInterrupt:
        print("\nShutting down...")
        server.shutdown()


if __name__ == "__main__":
    main()
