# The Hermes package this module runs: llm-agents' hermes-agent with the `otlp` extra (SDK and
# HTTP exporter and the Matrix adapter's dependencies, because runtime pip installs are off) and
# ONE source patch.
#
# The patch: Hermes fetches its plugin catalog from the vendor's docs host whenever the dashboard
# builds its plugins page (hermes_cli/plugin_catalog.py fetch_live_catalog, a module constant URL
# with no config key, environment variable or flag). The managed scope keeps Hermes off the
# vendor's hosts, so the function returns None before it touches the cache or the network, and
# every caller falls back to the catalog and removed-plugin list shipped in the package.
# --replace-fail makes a package bump that renames or reshapes the function fail the build.
#
# Used by the module's `package` default and by the flake's checks, so both run the same build.
hermes-agent:
let
  unwrapped = hermes-agent.unwrapped.overridePythonAttrs (old: {
    postPatch = (old.postPatch or "") + ''
      substituteInPlace hermes_cli/plugin_catalog.py \
        --replace-fail \
          'def fetch_live_catalog(*, force: bool = False) -> Optional[dict[str, Any]]:' \
          'def fetch_live_catalog(*, force: bool = False) -> Optional[dict[str, Any]]:
          return None  # nix: no live plugin-catalog fetch; callers use the shipped catalog'
    '';
  });
in
(hermes-agent.override { hermes-agent-unwrapped = unwrapped; }).withPythonPackages (ps: [
  ps.opentelemetry-sdk
  ps.opentelemetry-exporter-otlp-proto-http
  # The Matrix adapter's imports (hermes `pm/extras.py` "matrix" extra: mautrix, asyncpg, aiosqlite,
  # markdown, aiohttp_socks), because runtime pip installs are off. Plain mautrix, not
  # mautrix[encryption]: end-to-end encryption is off (MATRIX_E2EE_MODE=off), so no libolm.
  # matrix_deps_present() is the guard (test-hermes-matrix-import).
  ps.mautrix
  ps.asyncpg
  ps.aiosqlite
  ps.markdown
  ps.aiohttp-socks
])
