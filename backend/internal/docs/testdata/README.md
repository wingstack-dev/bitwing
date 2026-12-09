# Markdown renderer fixtures

`renderer-cases.json` pairs Markdown input with hand-written expected HTML.
Tests select the `common`, `wrapped`, `full`, and `authority-rejection` profiles.
The shared corpus also includes cases for reduced renderer profiles. Bitwing
skips those cases. Page-link resolution has separate tests.

The corpus comes from Sparkwing's docs renderer. Keep inputs and expected output
in sync when bringing in changes. Run `go -C backend test ./internal/docs` after
editing the fixture or renderer.
