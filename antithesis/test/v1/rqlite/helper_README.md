# rqlite Test Template

This directory is the Antithesis test template for rqlite.

Place test command executables here with the appropriate prefix:
- `parallel_driver_` — run in parallel across timelines
- `singleton_driver_` — run once per timeline
- `serial_driver_` — run serially within a timeline
- `first_` — run once at the start of a timeline
- `eventually_` — must eventually succeed
- `finally_` — run at the end of a timeline
- `anytime_` — can run at any point

Files or directories prefixed with `helper_` are ignored by Test Composer.

Use the `antithesis-workload` skill to implement test commands.
