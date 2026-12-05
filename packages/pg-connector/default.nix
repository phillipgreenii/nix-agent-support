{
  pkgs,
  lib,
  mkGoApp,
  ...
}:

let
  bareCommands = import ../bare-commands.nix { inherit lib; };
in
mkGoApp {
  pname = "pg-connector";

  # Filtered src (pg2-p5at3): this Tier-1 umbrella's OWN test suite is a
  # deliberate whole-module architecture-conformance check — layout_convention_test.go,
  # backend_internal_sync_test.go, chokepoint_test.go, dependency_direction_test.go and
  # stack_readonly_test.go all `filepath.Abs("../..")`/walk the MODULE ROOT to verify
  # cross-backend layout/naming/isolation invariants over every cmd/pg-connector-*
  # tree and pkg/*, so (unlike the four Tier-2 backends below) this derivation's `src`
  # cannot be scoped down to only cmd/pg-connector's own dependency graph without
  # breaking those tests — they exist specifically to inspect the OTHER backends'
  # trees. `./cmd` and `./pkg` are therefore included whole (every backend and every
  # shared package), and the only thing excluded is `./docs` (prose behavior docs,
  # read by no test or build).
  #
  # The five `*.nix` derivation files ARE included too (pg2-p5at3 fast-follow,
  # not the original cut here): a section-sign citation guard test (since
  # replaced by the `section-sign-citations` pre-commit hook, bead pg2-2yayms)
  # — one of this same whole-module
  # suite, and itself part of `./cmd` above — deliberately scanned "every file
  # type, not just Go" for forbidden section-sign citations, and its own
  # wantNixFiles self-check (`t.Errorf("guard never scanned %s ...")`) failed
  # loudly if any of the 5 `*.nix` files is absent from the tree it walks
  # (pgConnectorModuleRoot, rooted at wherever go.mod lands in THIS src).
  # Excluding them was this fix's original premise ("irrelevant to go
  # build/go test") — that premise is false for this one Tier-1 derivation,
  # caught only once f44fa5d0 (landed on main after this fix's first attempt)
  # added test-pg-connector-version-stamped's dependency on `pkgs.pg-connector`,
  # which forces THIS derivation itself to build under `nix flake check` and
  # therefore actually run doCheck's `go test ./...` against this filtered
  # src for the first time. (Superseded: repo-base's mkGoApp defaults
  # `doCheck = false`, so this package build runs no tests at all and the
  # whole-module suite runs only in `checks.<system>.pg-connector-go-tests`,
  # whose own `src` is the raw, unfiltered package dir. Further, mkGoApp now
  # excludes every `*_test.go` file and `testdata/` directory from `src` and
  # from the version digest unless `doCheck = true` (repo-base ADR 0006
  # amendment 2026-11-10), so a test-only edit no longer re-digests this
  # derivation or the packages that consume it through a local replace.
  # Production code here MUST NOT depend on tests or testdata/, and `testdata`
  # MUST NOT be renamed to dodge the filter (operator ruling, Phillip,
  # 2026-11-10). Setting `doCheck = true` would opt out of the filter and
  # make test edits re-digest again; the `*.nix` inclusion below is kept for
  # that case.) This still means an edit to ANY backend's Go
  # source, or to any of the 5 `*.nix` files, legitimately re-digests this
  # ONE derivation — that is correct, not a bug: the guard must re-verify the
  # invariant over the new content. Each Tier-2 backend below stays isolated
  # from its siblings AND from these `*.nix` files (their own filtered `src`
  # never includes `./cmd/pg-connector`, so this test isn't even compiled
  # there). Technique: `lib.fileset.toSource`/`unions`, the same fileset idiom
  # `phillipg-nix-repo-base`'s `mkGoApp` Pattern B and this repo's own
  # `packages/pg-router/default.nix` (excluding `./docs`) already use — adapted
  # here for per-binary isolation within one shared go.mod rather than a
  # local module replace.
  src = lib.fileset.toSource {
    root = ./.;
    fileset = lib.fileset.unions [
      ./go.mod
      ./go.sum
      ./gomod2nix.toml
      ./cmd
      ./share/bare-commands
      ./pkg
      ./client
      ./internal
      ./default.nix
      ./pg-connector-github.nix
      ./pg-connector-issue-beads.nix
      ./pg-connector-scm-git.nix
    ];
  };

  # gomod2nix engine (ADR 0008, Case A): no local replace, so third-party
  # deps are pinned in gomod2nix.toml and buildGoApplication builds from
  # src — no vendorHash FOD.
  gomod2nixToml = ./gomod2nix.toml;

  subPackages = [ "cmd/pg-connector" ];

  # This package exports its version as `main.Version` (capitalised).
  versionPath = "main.Version";

  nativeBuildInputs = [ pkgs.help2man ];

  # Hard failures, no `|| true` (bead pg2-z28y9): the previous `|| true` on
  # each of these 4 generators swallowed any failure, so a cobra/help2man
  # regression could ship an empty or stale man page/completion with
  # nothing asserting non-empty output — and nothing in `nix flake check`
  # forced this package to build at all until the pg-connector-* checks
  # added alongside this fix started referencing it. Matches the
  # established convention in this repo's OTHER postInstall shell-completion
  # generation (packages/claude-extended-tool-approver/default.nix has no
  # `|| true`/`2>/dev/null` guard on its own completion generators).
  postInstall = ''
    # Generate man page
    mkdir -p $out/share/man/man1
    help2man --no-info --no-discard-stderr $out/bin/pg-connector \
      > $out/share/man/man1/pg-connector.1

    # Generate shell completions
    mkdir -p $out/share/bash-completion/completions
    mkdir -p $out/share/zsh/site-functions
    mkdir -p $out/share/fish/vendor_completions.d
    $out/bin/pg-connector completion bash > $out/share/bash-completion/completions/pg-connector
    $out/bin/pg-connector completion zsh > $out/share/zsh/site-functions/_pg-connector
    $out/bin/pg-connector completion fish > $out/share/fish/vendor_completions.d/pg-connector.fish

    # The tldr page, flat under share/tldr/pages.common (the layout pg-desk
    # ships); the home module registers it through programs.tldr.customPages.
    mkdir -p $out/share/tldr/pages.common
    cp ${./share/tldr/pages.common/pg-connector-issue-list.md} $out/share/tldr/pages.common/pg-connector-issue-list.md
    cp ${./share/tldr/pages.common/pg-connector-pr-review-publish.md} $out/share/tldr/pages.common/pg-connector-pr-review-publish.md
    cp ${./share/tldr/pages.common/pg-connector-pr-reply.md} $out/share/tldr/pages.common/pg-connector-pr-reply.md

    ${bareCommands.install [
      {
        bin = "pg-connector";
        manifest = ./share/bare-commands/pg-connector.txt;
        path = "";
      }
    ]}
  '';

  # The package passes no PATH to a wrapper, so the shipped .path is empty.
  doInstallCheck = true;
  installCheckPhase = ''
    runHook preInstallCheck
    ${bareCommands.installCheck [ { bin = "pg-connector"; } ]}
    runHook postInstallCheck
  '';

  meta = with lib; {
    description = "Unified pluggable connector umbrella CLI (pg-connector)";
    platforms = platforms.all;
  };
}
