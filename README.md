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

**P0–P6 are built and tested** against a simulated Payload site and simulated model
servers: index, Basics, models, apply/publish/revert, Optimizer and the automatic cycle.
Each phase's acceptance criterion (plan §12) still needs the first real project: its
sheet, its pages, a labelled test set and a model server.

## Using it through pay

```sh
# a workspace for one project: links.toml, the input files, state/
pay links init --project demo --language de --market AT --collections pages,posts
pay links mapping validate links/mapping.csv --language de --market AT

# read the site, see where links are missing
pay links index sync
pay links graph report --out md

# one cycle: find, check, judge, budget → proposals
pay links basics run

# review, write as drafts, publish, check
pay links proposals export --status proposed --format html --out review.html
pay links proposals approve lp-3f2a9c01de --by anna
pay links apply lp-3f2a9c01de --yes          # a draft, with a backup and an audit record
pay links publish lp-3f2a9c01de --yes
pay links verify --live

# a campaign for one page, with drafted sentences for pages without an anchor
pay links optimize --target "Sardinien Urlaub" --mode draft

# measure the models, calibrate the thresholds
pay links models check
pay links eval --gold gold.csv --calibrate --write
```

Rules find the phrases; models only judge whether the meaning fits. Every write is a
draft first; publishing is a separate step, automatic only where a person set
`publish = "auto"` for the project. The engine never writes over an editor's unpublished
changes and never touches links editors wrote.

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
| `content` | neutral page types: paragraphs with their runs and links, spans, references |
| `match` | finds the mapping's phrases in text: exact, compound, stem and word-order matches |
| `guard` | the fixed rules (no self links, no duplicates, protected phrases, exclusions, …) |
| `model` | Embedder, Reranker, Decider and Drafter interfaces, with backends for OpenAI-compatible servers (llama.cpp, Ollama, vLLM, TEI), the AI Gateway Decisions API and the Anthropic API |
| `judge` | the model cascade: reranker, then yes/no questions, into accept, review or reject |
| `plan` | link budgets, ranking, and the Optimizer's source pages |
| `draft` | the Optimizer's added sentence: prompt, parsing, and the checks it must pass |
| `signals` | Search Console numbers from a CSV or gsc-cli JSON |
| `ledger` | the content index, proposals with their life cycle, rejections, runs |
| `eval` | the labelled test set, metrics, threshold calibration |

The module does no I/O against a CMS and keeps its dependencies few, because every one of
them becomes a dependency of pay. The model backends are the only network I/O; they take
their `*http.Client` from the caller.

## Development

```sh
make check   # gofmt, go vet, go test -race, golangci-lint
```

## License

MIT, see [LICENSE](LICENSE).
