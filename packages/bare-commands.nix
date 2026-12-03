# Shared install and installCheck fragments for the bare-command manifests that
# command-role payloads ship (see each package's share/bare-commands or, for the
# pg-router members, cmd/<bin>/bare-commands.txt).
#
# Each adopted binary <bin> ships two files:
#   $out/share/bare-commands/<bin>.txt   the code-derived manifest (the Go test
#                                        in cmd/<bin> asserts it equals the set the
#                                        scanner finds), and
#   $out/share/bare-commands/<bin>.path  the PATH-style `:`-separated value the
#                                        package passes to wrapProgram --prefix PATH
#                                        (empty when the package passes none).
# The installCheck fails when a `wrapper` line of the manifest does not resolve
# to an executable file in one of the .path directories.
#
# bins is a list of { bin, manifest, path } where path is the nix value the
# package ALSO passes to wrapProgram (double-quoted in the shell, so `$out`
# expands the same way it does in the wrapProgram line).
{ lib }:
{
  install = bins: ''
    mkdir -p $out/share/bare-commands
    ${lib.concatMapStringsSep "\n" (b: ''
      install -Dm644 ${b.manifest} $out/share/bare-commands/${b.bin}.txt
      printf '%s' "${b.path}" > $out/share/bare-commands/${b.bin}.path
    '') bins}
  '';

  installCheck = bins: ''
    checkBareCommands() {
      local bin="$1"
      local txt="$out/share/bare-commands/$bin.txt"
      local pathf="$out/share/bare-commands/$bin.path"
      local dirs=() name class rest d found status=0
      if [ ! -f "$txt" ] || [ ! -f "$pathf" ]; then
        echo "bare-commands: $bin: missing $txt or $pathf" >&2
        return 1
      fi
      IFS=: read -r -a dirs < "$pathf" || true
      while read -r name class rest; do
        case "$name" in
          "" | "#"* | "@"*) continue ;;
        esac
        [ "$class" = wrapper ] || continue
        found=0
        for d in ''${dirs[@]+"''${dirs[@]}"}; do
          if [ -f "$d/$name" ] && [ -x "$d/$name" ]; then
            found=1
            break
          fi
        done
        if [ "$found" != 1 ]; then
          echo "bare-commands: $bin: wrapper line '$name' does not resolve in $(cat "$pathf")" >&2
          status=1
        fi
      done < "$txt"
      return $status
    }
    ${lib.concatMapStringsSep "\n" (b: "checkBareCommands ${b.bin}") bins}
  '';
}
