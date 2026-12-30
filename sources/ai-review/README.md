<!-- cspell:ignore pytest -->

# AI Review container

The `pre` job mounts the repository and checkout read-only in the build’s Python image. It runs upstream `pytest` in a writable copy of the patched checkout. The final image neither runs the tests nor contains their success marker.

From the repository root:

```bash
GANTRY_SOURCE=ai-review GANTRY_TARGET=pre gantry test
```
