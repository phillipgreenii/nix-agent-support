{
  lib,
  mkGoApp,
  makeWrapper,
  pg-connector,
}:

mkGoApp {
  pname = "work-report";

  # go.mod locally replaces ../pg-connector (production code imports its
  # published client package; the test suite also drives pkg/scriptout's
  # fake-backend doubles), so the build sandbox must contain both package dirs at their relative
  # positions (Pattern B, `phillipg-nix-repo-base` ADR 0008; mirrors
  # packages/pg-desk/default.nix).
  src = lib.fileset.toSource {
    root = ./..;
    fileset = lib.fileset.unions [
      ./.
      ../pg-connector
      # pg-connector's go.mod replaces the shared alert rule reader (its tests use it).
      ../alert-rules
      ../pg-sqlite
    ];
  };
  modRoot = "work-report";

  # gomod2nix engine (ADR 0008, Case B): the toml tracks only third-party
  # deps; the local-replace module (../pg-connector) is symlinked from source
  # and is intentionally absent from it.
  gomod2nixToml = ./gomod2nix.toml;

  # This package build is NOT the Go test gate: mkGoApp defaults
  # `doCheck = false`. The whole-module gate is
  # `checks.<system>.work-report-go-tests` in flake.nix (base `mkGoTest`, same
  # Pattern-B fileset + modRoot as `src` above).

  # Exports its version as `main.Version` (cmd/work-report/main.go),
  # mkGoApp's default ldflag target, so no versionPath override is needed.

  nativeBuildInputs = [ makeWrapper ];

  # No subPackages: the builder compiles every cmd/ program, so the second
  # binary bin/work-report-narrative (the narrative generator, docket pg2-6oop0)
  # is installed beside bin/work-report. Verified by `nix build .#work-report`.
  #
  # work-report execs the pg-connector binary from PATH; the wrapper supplies it
  # at runtime, resolved by its bare $PATH name. Its only compile-time import
  # of pg-connector is the published client package (result types). work-report-narrative is deliberately NOT wrapped: it
  # execs only `claude`, which is the operator's own install and not a nix
  # package of this flake, so it is resolved from the PATH the report runner
  # passes (the runner's base environment always includes PATH).
  postInstall = ''
    wrapProgram $out/bin/work-report --prefix PATH : ${lib.makeBinPath [ pg-connector ]}
  '';

  meta = {
    description = "work-report records and reports work activity surfaced through pg-connector";
    mainProgram = "work-report";
  };
}
