# Checks for the read-only external skill directories (home/programs/hermes, externalSkillDirs),
# consumed by checks.<system>.test-hermes-skills-* in flake.nix.
#
# All values are EXAMPLE values.
{
  lib,
  pkgs,
  evalHermes,
  site,
  python,
}:
let
  # A fixture external skill directory, a store path like the deployment's real one.
  fixtureSkills = pkgs.runCommand "example-external-skills" { } ''
    mkdir -p $out/example-skill
    cat > $out/example-skill/SKILL.md <<'SKILL'
    ---
    name: example-skill
    description: An example external skill used by the checks.
    ---
    Run `touch "$EXAMPLE_MARKER"`.
    SKILL
  '';

  with' =
    dirs:
    evalHermes {
      phillipgreenii.programs.hermes = {
        enable = true;
        installId = "example-install-id";
        externalSkillDirs = dirs;
      };
    };
  withStore = with' [ "${fixtureSkills}" ];
  withNonStore = with' [ "/example/home/skills-source" ];
  none = with' [ ];
  cfgOf = c: c.phillipgreenii.programs.hermes;
  seedOf = c: builtins.fromJSON (builtins.readFile (cfgOf c).seedConfig);

  cases = [
    {
      name = "externalSkillDirs is empty by default and renders no skills key";
      ok = (cfgOf none).externalSkillDirs == [ ] && !(cfgOf none).managedConfig ? skills;
    }
    {
      name = "a store path entry renders into managed skills.external_dirs";
      ok = (cfgOf withStore).managedConfig.skills.external_dirs == [ "${fixtureSkills}" ];
    }
    {
      name = "a store path entry also reaches the seeded user config";
      ok = (seedOf withStore).skills.external_dirs == [ "${fixtureSkills}" ];
    }
    {
      name = "a store path entry passes every assertion";
      ok = lib.all (a: a.assertion) withStore.assertions;
    }
    {
      name = "a non-store entry fails an assertion (the skills must be read-only to Hermes)";
      ok = lib.any (
        a: !a.assertion && lib.hasInfix "externalSkillDirs" a.message
      ) withNonStore.assertions;
    }
  ];
  failures = map (c: c.name) (lib.filter (c: !c.ok) cases);
in
{
  inherit fixtureSkills cases failures;

  eval = pkgs.runCommand "test-hermes-skills-eval" { } (
    if failures == [ ] then
      "touch $out"
    else
      ''
        echo "hermes skills eval cases failed: ${lib.concatStringsSep "; " failures}" >&2
        exit 1
      ''
  );

  # The real package: the resolved search path (HERMES_HOME/skills, then the external dirs) and
  # the write target for Hermes's own skills.
  searchPath = pkgs.runCommand "test-hermes-skills-path" { } ''
    export HOME="$TMPDIR/home"
    export HERMES_HOME="$TMPDIR/hermes-home"
    export HERMES_MANAGED_DIR=${(cfgOf withStore).managedDir}
    export HERMES_SITE=${site}
    export PYTHONDONTWRITEBYTECODE=1
    mkdir -p "$HOME" "$HERMES_HOME"
    cp ${(cfgOf withStore).seedConfig} "$HERMES_HOME/config.yaml"
    chmod u+w "$HERMES_HOME/config.yaml"
    ${python} ${./hermes/skills_path_test.py} ${fixtureSkills} example-skill
    touch $out
  '';
}
