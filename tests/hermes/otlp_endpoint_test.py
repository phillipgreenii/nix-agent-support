"""The rendered OTLP endpoint reaches the collector's signal paths.

Run by checks.<system>.test-hermes-otlp-endpoint with the package's own Python and HERMES_SITE.

argv: <base.json> <slash.json> <loopback.json> <null.json>, each the rendered managed config for
otlpEndpoint = http://127.0.0.1:4318, http://127.0.0.1:4318/, http://127.0.0.1:18893 and null.
"""

import json
import os
import site
import sys
import threading
from http.server import BaseHTTPRequestHandler, HTTPServer

site.addsitedir(os.environ["HERMES_SITE"])

base, slash, loopback, null = [json.load(open(p)) for p in sys.argv[1:5]]

from agent.monitoring.otlp_exporter import _signal_endpoint, build_exporter  # noqa: E402

failures = []


def otlp(cfg):
    return cfg["monitoring"]["export"]["otlp"]


for label, cfg, want in (
    ("base", base, "http://127.0.0.1:4318/v1/traces"),
    ("trailing slash", slash, "http://127.0.0.1:4318/v1/traces"),
):
    got = otlp(cfg)["endpoint"]
    if got != want:
        failures.append("%s: endpoint %r, want %r" % (label, got, want))

ep = otlp(base)["endpoint"]
for signal in ("traces", "metrics", "logs"):
    got = _signal_endpoint(ep, signal)
    want = "http://127.0.0.1:4318/v1/%s" % signal
    if got != want:
        failures.append("_signal_endpoint(%s): %r, want %r" % (signal, got, want))

if "export" in null["monitoring"] or "gateway_health_export" in null["monitoring"]:
    failures.append("null otlpEndpoint still renders export keys: %r" % (null["monitoring"],))

# the real span exporter, built from the rendered config, POSTs to the traces path
seen = []


class Handler(BaseHTTPRequestHandler):
    def do_POST(self):
        self.rfile.read(int(self.headers.get("Content-Length", 0)))
        seen.append(self.path)
        self.send_response(200)
        self.send_header("Content-Length", "0")
        self.end_headers()

    def log_message(self, *a):
        pass


server = HTTPServer(("127.0.0.1", 18893), Handler)
threading.Thread(target=server.serve_forever, daemon=True).start()

from opentelemetry.sdk.resources import Resource  # noqa: E402
from opentelemetry.sdk.trace import TracerProvider  # noqa: E402
from opentelemetry.sdk.trace.export import SimpleSpanProcessor  # noqa: E402

exporter = build_exporter(loopback)
provider = TracerProvider(resource=Resource.create({"service.name": "example"}))
provider.add_span_processor(SimpleSpanProcessor(exporter))
with provider.get_tracer("example").start_as_current_span("example-span"):
    pass
provider.force_flush()
server.shutdown()
if seen != ["/v1/traces"]:
    failures.append("loopback server saw POST paths %r, want ['/v1/traces']" % (seen,))

if failures:
    print("otlp endpoint wrong:\n  " + "\n  ".join(failures), file=sys.stderr)
    sys.exit(1)
print("otlp endpoint: traces path rendered and honoured")
