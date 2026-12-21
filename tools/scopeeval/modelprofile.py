#!/usr/bin/env python3
"""The settings of a model profile, as confirm.py takes them: prior_user,
off_scope_above, scope_uncertain_above, with the default of the plugin for
the one a profile leaves out.

A profile the plugin would refuse to load is refused here by the same rules
(config.go, parseProfile): one JSON object, only the settings a profile may
give, each strictly between 0 and 1, the uncertain threshold at or below the
off-scope one. A profile that sets suspicious_above to another value than
0.5 is refused too: confirm.py does not take it.

usage: modelprofile.py <profile.json>"""
import json
import sys

DEFAULTS = {"prior_user": 0.02, "suspicious_above": 0.5, "off_scope_above": 0.75, "scope_uncertain_above": 0.25}


def settings(raw):
    """The three settings of a profile given as text, or ValueError."""
    fields = json.loads(raw)
    if not isinstance(fields, dict):
        raise ValueError("not a JSON object")
    for name, value in fields.items():
        if name not in DEFAULTS:
            raise ValueError(f"unknown setting {name!r}")
        if isinstance(value, bool) or not isinstance(value, (int, float)) or not 0 < value < 1:
            raise ValueError(f"{name} must be a number strictly between 0 and 1")
    p = {**DEFAULTS, **fields}
    if p["scope_uncertain_above"] > p["off_scope_above"]:
        raise ValueError("scope_uncertain_above is above off_scope_above; set both")
    if p["suspicious_above"] != 0.5:
        raise ValueError("suspicious_above is not 0.5, which confirm.py assumes")
    return p["prior_user"], p["off_scope_above"], p["scope_uncertain_above"]


if __name__ == "__main__":
    if len(sys.argv) != 2:
        sys.exit(__doc__)
    try:
        print(*settings(open(sys.argv[1]).read()))
    except (OSError, ValueError) as e:
        sys.exit(f"{sys.argv[1]}: {e}")
