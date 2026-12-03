"""The skill search path and write target, read through Hermes's own skill code.

Run by checks.<system>.test-hermes-skills-path with the package's own Python and HERMES_SITE
pointing at its site-packages. HERMES_HOME is a throwaway home whose config.yaml is the one the
module SEEDS (carrying skills.external_dirs); HERMES_MANAGED_DIR is the directory the module renders.

argv: <external-dir> <skill-name-in-it>
"""

import json
import os
import pathlib
import site
import sys

site.addsitedir(os.environ["HERMES_SITE"])

external, fixture = sys.argv[1:3]
home = pathlib.Path(os.environ["HERMES_HOME"])

from agent import skill_utils  # noqa: E402
from hermes_cli import managed_scope  # noqa: E402
from tools import skill_manager_tool as smt  # noqa: E402

# 1. The managed scope carries the key (what the module renders)...
managed = managed_scope.load_managed_config()
assert managed["skills"]["external_dirs"] == [external], managed.get("skills")

# 2. ...and the search path Hermes resolves is HERMES_HOME/skills first, then the external dir.
roots = skill_utils.get_all_skills_dirs()
want = [(home / "skills").resolve(), pathlib.Path(external).resolve()]
assert [r.resolve() for r in roots] == want, "search path %s != %s" % (roots, want)
print("search path:", [str(r) for r in roots])

# 3. The external skill is found, and Hermes classes it as external (read-only to it).
found = smt._find_skill(fixture)
assert found is not None, "fixture skill %s not found on the search path" % fixture
assert skill_utils.is_external_skill_path(found["path"]), found
assert str(found["path"].resolve()).startswith(str(pathlib.Path(external).resolve()))

# 4. Hermes's own new skill is written under HERMES_HOME/skills, never into the external dir.
res = json.loads(json.dumps(smt._create_skill(
    "own-skill", "---\nname: own-skill\ndescription: written by the test\n---\nbody\n")))
assert res.get("success"), res
own = home / "skills" / "own-skill" / "SKILL.md"
assert own.is_file(), "own skill not written under HERMES_HOME/skills: %s" % res
assert not (pathlib.Path(external) / "own-skill").exists(), "write leaked into the external dir"
assert not skill_utils.is_external_skill_path(own.parent)
assert smt._resolve_skill_dir("another") == (home / "skills" / "another"), smt._resolve_skill_dir("another")
print("write target:", own.parent)

# 5. The managed scope ALONE is not read by the skill search (it reads the user config only):
#    with a user config lacking the key, the external dir is not on the path. This pins why the
#    module also seeds the key; when Hermes starts honouring the managed key this assertion
#    fails, and the seeding can go.
cfg_file = home / "config.yaml"
saved = cfg_file.read_text()
cfg_file.write_text(json.dumps({"terminal": {"cwd": str(home)}}))
skill_utils._external_dirs_cache_clear()
only_managed = [r.resolve() for r in skill_utils.get_all_skills_dirs()]
cfg_file.write_text(saved)
skill_utils._external_dirs_cache_clear()
assert only_managed == [(home / "skills").resolve()], (
    "Hermes now honours managed skills.external_dirs (%s): drop the seed of the key" % only_managed)
print("managed scope alone: external dirs not on the search path (the seed supplies them)")
