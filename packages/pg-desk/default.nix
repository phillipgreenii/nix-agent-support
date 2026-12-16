{
  lib,
  mkGoApp,
  makeWrapper,
  pg-connector,
}:

let
  bareCommands = import ../bare-commands.nix { inherit lib; };
  # The PATH value the wrapper passes to wrapProgram; the shipped
  # share/bare-commands/pg-desk.path is this same value.
  wrapperPath = lib.makeBinPath [ pg-connector ];
in
mkGoApp {
  pname = "pg-desk";

  # go.mod locally replaces ../pg-connector (internal/gather's own test
  # suite reuses pkg/scriptout/conformance's real wire-envelope schema
  # checker rather than hand-rolling a parallel one — docket pg2-2j5ac.32,
  # packet 4's own Files instruction), so the build sandbox must contain
  # both package dirs at their relative positions (Pattern B,
  # `phillipg-nix-repo-base` ADR 0008; mirrors packages/pg-router's own
  # local replace of `../ccpool`/`../claude-transcript` in
  # packages/pg-router/default.nix).
  src = lib.fileset.toSource {
    root = ./..;
    fileset = lib.fileset.unions [
      ./.
      ../pg-connector
      ../pg-sqlite
      # go.mod replaces the shared alert rule reader (alertrules and httpapi tests).
      ../alert-rules
      ../pg-router/go.mod
      ../pg-router/api/event
    ];
  };
  modRoot = "pg-desk";

  # gomod2nix engine (ADR 0008, Case B): buildGoApplication symlinks the
  # local-replace module (../pg-connector) from source — live, no
  # vendorHash, no localReplaceModules overlay. The toml tracks only
  # third-party deps; pg-connector is intentionally absent from it.
  gomod2nixToml = ./gomod2nix.toml;

  subPackages = [ "cmd/pg-desk" ];

  # Pinned to cmd/pg-desk: the module also carries cmd/pg-desk-attention (the
  # list_attention plugin, built by ./pg-desk-attention.nix), which must not
  # ride in this package's bin/ (this derivation wraps pg-desk with
  # pg-connector on PATH; the plugin execs nothing and is installed
  # separately).
  #
  # This package build is NOT the Go test gate: repo-base's mkGoApp defaults
  # `doCheck = false` (bead pg2-pla9d.2, operator ruling 2026-10-01), so
  # `nix build .#pg-desk` compiles the binary and runs no tests. The
  # whole-module gate is `checks.<system>.pg-desk-go-tests` in flake.nix
  # (base `mkGoTest`, same Pattern-B fileset + modRoot as `src` above), which
  # runs `go test ./...` across every cmd/* and internal/* package (repo
  # CLAUDE.md's package-versioning path-rule "Go test gate"). Until that
  # change this comment named the package build's own gomod2nix checkPhase
  # as the gate (bead pg2-3nb2t); the doCheck flip retired that.

  # This package exports its version as `main.Version` (capitalised) —
  # cmd/pg-desk/main.go's `var Version = "dev"` — matching mkGoApp's
  # default ldflag target, so no versionPath override is needed (unlike
  # packages/pg-router/default.nix, whose cmd declares lowercase
  # `main.version`).

  nativeBuildInputs = [ makeWrapper ];

  # D10 composition rule (docs/behavior/pg-desk/README.md "Composition
  # rule"): pg-desk execs no binary other than pg-connector and the
  # operator-configured browser opener, directly or transitively.
  # cmd/pg-desk/composition_test.go's chokepoint test enforces this at the
  # SOURCE level (pre-wrap, scanning for any OTHER literal exec.Command
  # binary name). This wrapProgram call is the other half — it is what
  # actually SUPPLIES pg-connector at runtime, resolved by its bare $PATH
  # name (internal/gather's own `pgConnectorBinary = "pg-connector"` /
  # cmd/pg-desk/doctor.go's `doctorLookPath("pg-connector")`), never a
  # compile-time import — mirroring packages/pg-router/default.nix's own
  # wrapProgram call for ccpool/bd/jq. Proven post-wrap by this
  # packet's own bats smoke test (packages/pg-desk/tests/composition-rule.bats),
  # which runs the nix-wrapped binary (this wrapper, pointed at a stub
  # pg-connector) against the unwrapped binary under `env -i` as a negative
  # control.
  #
  # The same hook installs the `pg-desk-focus` tldr page (flat under
  # share/tldr/pages.common, the layout wtdone and the retired PR tool ship; the home
  # module registers it through programs.tldr.customPages) and the shell
  # completions cobra generates, written the way packages/pg-connector does
  # (no `|| true`: a generator failure must fail the build, never ship an
  # empty completion). `pg-desk completion <shell>` reads no config and no
  # store, so it runs in the build sandbox; the focus verbs' key completion
  # itself runs at tab time against the operator's store.
  postInstall = ''
    wrapProgram $out/bin/pg-desk --prefix PATH : ${wrapperPath}

    ${bareCommands.install [
      {
        bin = "pg-desk";
        manifest = ./share/bare-commands/pg-desk.txt;
        path = wrapperPath;
      }
    ]}

    mkdir -p $out/share/tldr/pages.common
    cp ${./share/tldr/pages.common/pg-desk-focus.md} $out/share/tldr/pages.common/pg-desk-focus.md
    cp ${./share/tldr/pages.common/pg-desk-matter.md} $out/share/tldr/pages.common/pg-desk-matter.md

    # The safe-verb list (PR lane refactor, P0b): the verbs that run on a store
    # migrated to schema 2, one verb path per line. The deployment check reads
    # it from this fixed path and carries no copy of its own; the verb
    # exhaustiveness test (cmd/pg-desk/verbs_schema2_test.go, in
    # checks.<system>.pg-desk-go-tests) fails when this file and the command
    # tree disagree.
    mkdir -p $out/share/pg-desk
    cp ${./share/pg-desk/safe-verbs.txt} $out/share/pg-desk/safe-verbs.txt

    mkdir -p $out/share/bash-completion/completions
    mkdir -p $out/share/zsh/site-functions
    mkdir -p $out/share/fish/vendor_completions.d
    $out/bin/pg-desk completion bash > $out/share/bash-completion/completions/pg-desk
    $out/bin/pg-desk completion zsh > $out/share/zsh/site-functions/_pg-desk
    $out/bin/pg-desk completion fish > $out/share/fish/vendor_completions.d/pg-desk.fish
  '';

  # Fails when a `wrapper` line of the bare-command manifest does not resolve
  # in the shipped .path (the wrapper's PATH value).
  doInstallCheck = true;
  installCheckPhase = ''
    runHook preInstallCheck
    ${bareCommands.installCheck [ { bin = "pg-desk"; } ]}
    runHook postInstallCheck
  '';

  meta = {
    description = "pg-desk operator triage desk for PR/issue work surfaced through pg-connector";
    mainProgram = "pg-desk";
  };
}
