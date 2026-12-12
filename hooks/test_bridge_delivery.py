"""Exercise the actual shell bridge against an isolated, ephemeral HTTP server."""
from contextlib import ExitStack
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import threading
import time
import unittest


class Handler(BaseHTTPRequestHandler):
    def do_POST(self):
        self.server.event = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        if self.server.status is None:
            time.sleep(3)
            return
        self.send_response(self.server.status)
        self.end_headers()
        self.wfile.write(b"response body must not reach IDE stdout")

    def log_message(self, *args):
        pass


class DeliveryTests(unittest.TestCase):
    def test_http_outcomes_and_observer_stdout(self):
        with ThreadingHTTPServer(("127.0.0.1", 0), Handler) as server, tempfile.TemporaryDirectory() as tmp, ExitStack() as cleanup:
            thread = threading.Thread(target=server.serve_forever, daemon=True)
            thread.start()
            cleanup.callback(thread.join)
            cleanup.callback(server.shutdown)
            script = Path(__file__).with_name("trae-hook-bridge.sh").read_text(encoding="utf-8")
            endpoint = "PET_URL=\"http://127.0.0.1:17521/hook\""
            self.assertEqual(script.count(endpoint), 1)
            bridge = Path(tmp, "bridge.sh")
            bridge.write_bytes(script.replace(endpoint, f'PET_URL="http://127.0.0.1:{server.server_port}/hook"').encode())
            env = dict(os.environ, HOME=Path(tmp).as_posix(), TEST_PYTHON=Path(sys.executable).as_posix(),
                       NO_PROXY="127.0.0.1", no_proxy="127.0.0.1")
            for status, expected in [(204, "ok (HTTP 204)"), (403, "failed (HTTP 403)"),
                                     (503, "failed (HTTP 503)"), (None, "failed (curl exit 28)")]:
                with self.subTest(status=status):
                    server.status, server.event = status, None
                    run = subprocess.run([os.environ.get("TEST_BASH", "bash"), "-c",
                                          'python3() { "$TEST_PYTHON" "$@"; }; source "$@"', "test",
                                          bridge.as_posix(), "antigravity", "Stop"],
                                         env=env, input='{"conversationId":"test"}', text=True,
                                         capture_output=True, timeout=12)
                    self.assertEqual(run.returncode, 0, run.stderr)
                    self.assertEqual(run.stdout, '{"decision":"stop"}\n')
                    self.assertEqual(server.event["hook_event_name"], "Stop")
                    log = Path(tmp, ".dutyon/hooks/bridge.log").read_text()
                    self.assertTrue(log.splitlines()[-1].endswith("POST " + expected), log)


if __name__ == "__main__":
    unittest.main()
