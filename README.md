# interlink

The logic of an internal-link engine for content sites, as a Go library. It links
phrases that already exist in the editorial text to the page the keyword mapping assigns
them to (**Basics**). It also runs targeted campaigns for one page, which may propose a
minimal, reviewed text addition (**Optimizer**).

The commands are part of [pay](https://github.com/KLIXPERT-io/pay-cli), the Payload CMS
CLI: `pay links …`. pay reads and writes the CMS, and this module decides what to link.

- The plan is in [docs/PLAN.md](docs/PLAN.md).
- The lists the SEO team provides are specified in
  [docs/INPUT-FORMATS.md](docs/INPUT-FORMATS.md). The template is
  [examples/mapping.csv](examples/mapping.csv).

## Status

**P0 is done.** You can check, import, version, compare and look up the keyword mapping.
Nothing reads the CMS or sets a link yet; that starts with P1 (see the plan, §12).

## Using it through pay

```sh
# check a mapping exported from Google Sheets (File → Download → CSV)
pay links mapping validate mapping.csv --language de --market AT

# store it as a versioned snapshot (refused while it has errors)
pay links mapping import mapping.csv --language de --project demo --out snapshots/latest.json

# what changed in a new export?
pay links mapping diff snapshots/latest.json mapping-new.csv --language de

# which page does a keyword or path belong to?
pay links mapping show snapshots/latest.json "Urlaub auf Sardinien"
```

## Using it as a library

```go
import "github.com/KLIXPERT-io/interlink/mapping"

snap, issues, err := mapping.Import(file, mapping.Options{Language: "de"})
if err != nil { … }               // not a CSV at all
if mapping.HasErrors(issues) { … } // each issue names its sheet row and column
matches := mapping.Resolve(snap, "Urlaub auf Sardinien")
```

| Package | What it does |
|---|---|
| `textnorm` | German-aware normalisation: case, umlauts, hyphens and compounds, stemming, word order |
| `mapping` | mapping CSV import, validation, snapshots with a content-derived id, diff, lookup |

The module does no I/O against a CMS and keeps its dependencies few, because every one of
them becomes a dependency of pay.

## Development

```sh
make check   # gofmt, go vet, go test -race, golangci-lint
```

## License

MIT, see [LICENSE](LICENSE).
