#!/usr/bin/env python3
"""A simple WSGI application for testing PyCompile server mode."""

import json
from datetime import datetime


def application(environ, start_response):
    """WSGI application entry point."""
    path = environ.get('PATH_INFO', '/')
    method = environ.get('REQUEST_METHOD', 'GET')

    if path == '/':
        status = '200 OK'
        headers = [('Content-Type', 'text/html')]
        body = b'''<!DOCTYPE html>
<html>
<head>
    <title>PyCompile Web App</title>
    <style>
        body { font-family: system-ui; max-width: 800px; margin: 50px auto; padding: 20px; }
        h1 { color: #3b82f6; }
        code { background: #f1f5f9; padding: 2px 6px; border-radius: 4px; }
    </style>
</head>
<body>
    <h1>&#127917; Welcome to PyCompile!</h1>
    <p>This is a Python WSGI application running with the embedded PyCompile server.</p>
    <h2>API Endpoints</h2>
    <ul>
        <li><a href="/api/status">/api/status</a> - Server status</li>
        <li><a href="/api/time">/api/time</a> - Current time</li>
    </ul>
</body>
</html>'''

    elif path == '/api/status':
        status = '200 OK'
        headers = [('Content-Type', 'application/json')]
        data = {
            'status': 'ok',
            'server': 'PyCompile',
            'python': 'embedded',
        }
        body = json.dumps(data).encode()

    elif path == '/api/time':
        status = '200 OK'
        headers = [('Content-Type', 'application/json')]
        data = {
            'timestamp': datetime.now().isoformat(),
            'unix': datetime.now().timestamp(),
        }
        body = json.dumps(data).encode()

    else:
        status = '404 Not Found'
        headers = [('Content-Type', 'text/plain')]
        body = b'Not Found'

    start_response(status, headers)
    return [body]


# For testing directly with Python
if __name__ == '__main__':
    from wsgiref.simple_server import make_server
    server = make_server('127.0.0.1', 8000, application)
    print('Serving on http://127.0.0.1:8000')
    server.serve_forever()
