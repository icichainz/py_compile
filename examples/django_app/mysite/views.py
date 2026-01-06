"""Views for mysite project."""

import sys
from django.http import HttpResponse, JsonResponse


def home(request):
    """Home page view."""
    python_version = f"{sys.version_info.major}.{sys.version_info.minor}.{sys.version_info.micro}"
    html = f"""<!DOCTYPE html>
<html>
<head>
    <title>Django + PyCompile</title>
    <style>
        body {{
            font-family: system-ui, -apple-system, sans-serif;
            max-width: 800px;
            margin: 50px auto;
            padding: 20px;
            background: linear-gradient(135deg, #667eea 0%, #764ba2 100%);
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
        .badge.django {{ background: #092e20; }}
        code {{
            background: #f1f5f9;
            padding: 2px 8px;
            border-radius: 4px;
            font-family: 'SF Mono', Consolas, monospace;
        }}
        .endpoints {{
            background: #f8fafc;
            padding: 20px;
            border-radius: 8px;
            margin-top: 20px;
        }}
        .endpoints h3 {{ margin-top: 0; color: #334155; }}
        .endpoints ul {{ margin: 0; padding-left: 20px; }}
        .endpoints li {{ margin: 8px 0; }}
        .endpoints a {{ color: #3b82f6; text-decoration: none; }}
        .endpoints a:hover {{ text-decoration: underline; }}
    </style>
</head>
<body>
    <div class="container">
        <h1>Django + PyCompile</h1>
        <p class="subtitle">A Django application running via PyCompile</p>

        <p>
            <span class="badge python">Python {python_version}</span>
            <span class="badge django">Django</span>
            <span class="badge">PyCompile</span>
        </p>

        <p>This Django application is running through PyCompile's WSGI server with
        persistent worker processes - similar to how FrankenPHP runs PHP applications.</p>

        <div class="endpoints">
            <h3>API Endpoints</h3>
            <ul>
                <li><a href="/api/status/">/api/status/</a> - Server status (JSON)</li>
                <li><a href="/api/info/">/api/info/</a> - System information (JSON)</li>
            </ul>
        </div>
    </div>
</body>
</html>"""

    return HttpResponse(html)


def api_status(request):
    """API status endpoint."""
    return JsonResponse({
        'status': 'ok',
        'framework': 'Django',
        'server': 'PyCompile',
        'message': 'Django is running via PyCompile WSGI server!'
    })


def api_info(request):
    """System info endpoint."""
    import django
    return JsonResponse({
        'python_version': f"{sys.version_info.major}.{sys.version_info.minor}.{sys.version_info.micro}",
        'django_version': django.__version__,
        'platform': sys.platform,
        'executable': sys.executable,
        'path': sys.path[:5],  # First 5 paths
    })
