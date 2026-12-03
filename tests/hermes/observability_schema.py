"""Schemas of the three JSONL logs Hermes's own tooling writes, and a CLI to check files against them.

    python3 -I observability_schema.py <tool-calls|decisions|usage> FILE [--count N]
    python3 -I observability_schema.py selftest

Every line must be one JSON object that carries the observability stack's JSONL contract (`time`
as RFC 3339 UTC, `level`, `msg`) and the fields of its log with the right types. `selftest` shows
the validator rejects a record missing each required field and one with a wrong type or an action
outside the vocabulary, so a validator that accepts everything cannot pass.

The action vocabulary is passed in the DECISION_ACTIONS environment variable (space separated), set
by the check from the module's own list; there is no second copy of it here.
"""

import json
import os
import re
import sys

TIME = re.compile(r"^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$")


def _str(v):
    return isinstance(v, str)


def _nonempty(v):
    return isinstance(v, str) and v != ""


def _num_or_null(v):
    return v is None or (isinstance(v, (int, float)) and not isinstance(v, bool))


def _str_or_null(v):
    return v is None or isinstance(v, str)


def _int(v):
    return isinstance(v, int) and not isinstance(v, bool)


def _actions():
    return os.environ["DECISION_ACTIONS"].split()


COMMON = {
    "time": lambda v: _str(v) and TIME.match(v) is not None,
    "level": _nonempty,
    "msg": _nonempty,
}

SCHEMAS = {
    "tool-calls": {
        **COMMON,
        "tool": _nonempty,
        "command": _str_or_null,
        "session": _str,
        "tool_call_id": _str_or_null,
        "duration_ms": _num_or_null,
    },
    "decisions": {
        **COMMON,
        "finding": _nonempty,
        "bead": _nonempty,
        "action": lambda v: v in _actions(),
        "reason": _nonempty,
    },
    "usage": {
        **COMMON,
        "window_seconds": _int,
        "sessions": _int,
        "input_tokens": _int,
        "output_tokens": _int,
        "cache_read_tokens": _int,
        "cache_write_tokens": _int,
        "reasoning_tokens": _int,
        "api_call_count": _int,
        "cache_hit_rate": _num_or_null,
    },
}


def problems(kind, line):
    """The list of reasons `line` is not a valid record of `kind` (empty when valid)."""
    try:
        rec = json.loads(line)
    except ValueError as e:
        return ["not JSON: %s" % e]
    if not isinstance(rec, dict):
        return ["not a JSON object"]
    out = []
    for field, ok in SCHEMAS[kind].items():
        if field not in rec:
            out.append("missing field %s" % field)
        elif not ok(rec[field]):
            out.append("bad value for %s: %r" % (field, rec[field]))
    extra = set(rec) - set(SCHEMAS[kind])
    if extra:
        out.append("unexpected fields: %s" % ", ".join(sorted(extra)))
    return out


def check_file(kind, path, count=None):
    lines = [l for l in open(path, encoding="utf-8").read().split("\n") if l]
    if count is not None and len(lines) != count:
        raise SystemExit("%s: %d line(s), want %d" % (path, len(lines), count))
    if not lines:
        raise SystemExit("%s: no lines" % path)
    for n, line in enumerate(lines, 1):
        bad = problems(kind, line)
        if bad:
            raise SystemExit("%s line %d: %s\n  %s" % (path, n, "; ".join(bad), line))
    return len(lines)


GOOD = {
    "tool-calls": {
        "time": "2026-12-02T10:00:00Z", "level": "info", "msg": "tool_call", "tool": "terminal",
        "command": "echo hello", "session": "s1", "tool_call_id": "c1", "duration_ms": 42,
    },
    "decisions": {
        "time": "2026-12-02T10:00:00Z", "level": "info", "msg": "decision", "finding": "example-finding",
        "bead": "none", "action": "none", "reason": "nothing new",
    },
    "usage": {
        "time": "2026-12-02T10:00:00Z", "level": "info", "msg": "usage", "window_seconds": 86400,
        "sessions": 1, "input_tokens": 1, "output_tokens": 1, "cache_read_tokens": 1,
        "cache_write_tokens": 1, "reasoning_tokens": 0, "api_call_count": 1, "cache_hit_rate": 0.33,
    },
}


def selftest():
    for kind, good in GOOD.items():
        assert not problems(kind, json.dumps(good)), (kind, problems(kind, json.dumps(good)))
        for field in good:
            bad = {k: v for k, v in good.items() if k != field}
            assert problems(kind, json.dumps(bad)), "%s accepted a record without %s" % (kind, field)
        assert problems(kind, json.dumps({**good, "unexpected": 1})), "%s accepted an extra field" % kind
    assert problems("decisions", json.dumps({**GOOD["decisions"], "action": "deleted"})), "bad action accepted"
    assert problems("decisions", json.dumps({**GOOD["decisions"], "reason": ""})), "empty reason accepted"
    assert problems("tool-calls", json.dumps({**GOOD["tool-calls"], "time": "yesterday"})), "bad time accepted"
    assert problems("usage", json.dumps({**GOOD["usage"], "input_tokens": "12"})), "string count accepted"
    assert problems("usage", "not json"), "non-JSON accepted"
    print("schema selftest ok")


if __name__ == "__main__":
    if sys.argv[1:] == ["selftest"]:
        selftest()
    else:
        kind, path = sys.argv[1], sys.argv[2]
        count = int(sys.argv[4]) if len(sys.argv) > 4 and sys.argv[3] == "--count" else None
        print("%s: %d valid line(s)" % (path, check_file(kind, path, count)))
