# bash-language-server: the language server behind the `bash-lsp` Claude plugin.
#
# The plugin runs the bare command `bash-language-server start`, so a machine that
# loads the plugin MUST have the binary on PATH. The plugin declares
# `requires: ["bash-language-server"]` (fail-closed gate in ../claude-marketplaces), so it
# loads only when this feature is on, and this feature defaults on exactly when claude-code
# is on: the plugin and its binary move together. Veto with
# `phillipgreenii.programs.bash-language-server.enable = false`, which also turns the
# plugin off.
#
# The nix-personal neovim `shell` language flag installs the same nixpkgs package into
# neovim's own wrapper (not onto PATH); the two sources are independent and harmless
# together.
{
  config,
  lib,
  pkgs,
  ...
}:
let
  cfg = config.phillipgreenii.programs.bash-language-server;
in
{
  options.phillipgreenii.programs.bash-language-server = {
    enable = lib.mkOption {
      type = lib.types.bool;
      default = config.phillipgreenii.programs.claude-code.enable;
      defaultText = lib.literalExpression "config.phillipgreenii.programs.claude-code.enable";
      example = true;
      description = ''
        Install bash-language-server, which the bash-lsp Claude plugin runs. Defaults on exactly
        when claude-code is enabled; setting it false also turns the bash-lsp plugin off.
      '';
    };
    package = lib.mkPackageOption pkgs "bash-language-server" { };
  };

  config = lib.mkIf cfg.enable {
    home.packages = [ cfg.package ];
  };
}
