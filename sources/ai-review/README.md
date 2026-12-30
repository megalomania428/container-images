<!-- cspell:ignore pytest -->

# AI Review container

The `pre` job runs upstream `pytest` against the patched checkout in the same Python image used by the build. The final image neither runs the tests nor contains their success marker.

From the repository root:

```bash
GANTRY_SOURCE=ai-review GANTRY_TARGET=pre gantry test
```
