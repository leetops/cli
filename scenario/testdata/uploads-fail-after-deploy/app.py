"""Tiny upload service. /health writes a file, as a real upload would."""
import http.server
import tempfile


class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        status, body = 200, "ok"
        if self.path == "/health":
            try:
                with tempfile.TemporaryFile(dir="/srv/uploads"):
                    pass
            except OSError as error:
                status, body = 500, f"cannot write upload: {error}"
        self.send_response(status)
        self.end_headers()
        self.wfile.write(f"{body}\n".encode())


http.server.ThreadingHTTPServer(("", 8080), Handler).serve_forever()
