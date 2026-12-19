{
  lib,
  mkGoApp,
  ...
}:

# The base pg-attention-actions binary: it shares the pg-connector Go module
# (one go.mod, one gomod2nix.toml) and builds only cmd/pg-attention-actions.
# With no registry beside it, every verb refuses with exit 2; the home-manager
# module builds the configured package that places the rendered actions.json
# at ../share/pg-attention-actions/actions.json beside the binary.
mkGoApp {
  pname = "pg-attention-actions";

  # The binary's in-module import closure is its own command directory plus
  # pkg/attentionactions (standard library otherwise), so the fileset is listed
  # here rather than generated: gen-filesets.sh covers only cmd/pg-connector-*
  # binaries.
  src = lib.fileset.toSource {
    root = ./.;
    fileset = lib.fileset.unions [
      ./go.mod
      ./go.sum
      ./gomod2nix.toml
      ./cmd/pg-attention-actions/main.go
      ./cmd/pg-attention-actions/locate.go
      ./cmd/pg-attention-actions/locate_testbuild.go
      ./cmd/pg-attention-actions/trust.go
      ./cmd/pg-attention-actions/grammar.go
      ./cmd/pg-attention-actions/exec.go
      ./cmd/pg-attention-actions/run.go
      ./cmd/pg-attention-actions/record.go
      ./pkg/attentionactions/attentionactions.go
    ];
  };
  gomod2nixToml = ./gomod2nix.toml;

  subPackages = [ "cmd/pg-attention-actions" ];

  versionPath = "main.Version";

  meta = with lib; {
    description = "Shows and runs operator-defined attention actions from a registry baked beside the binary";
    platforms = platforms.all;
  };
}
