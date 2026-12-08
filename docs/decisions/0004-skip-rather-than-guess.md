# 4. Skip what can't be followed, and count it

Status: accepted, 2026-12-08

Without types, two struct fields with the same name can hold different metrics, and a variable may be set from a helper. Guessing would produce false panics; on node_exporter it produced ten. When a key holds definitions with different labels or is set from something that isn't a constructor, promvet skips its label checks. Any use it can't classify suppresses UNREGISTERED and NEVER-SET. The NOTE lines count what was skipped, so a quiet run isn't mistaken for a full check.
