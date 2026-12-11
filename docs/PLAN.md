# interlink — implementation plan

**Status:** decisions recorded 2026-12-09 and 2026-12-11 (§14) · P0 implemented
**Module:** `github.com/KLIXPERT-io/interlink`, a library. The commands are `pay links …` in
[pay-cli](https://github.com/KLIXPERT-io/pay-cli) (D9).
**Input formats:** [INPUT-FORMATS.md](INPUT-FORMATS.md)
**Requirements come from:** two internal requirement documents of the SEO team, *Internal
Links Agents* (cited as **ILA**) and *Keyword-Mapping* (cited as **KM**). They are not part
of this repository. This plan says **how to build** what they describe. It does not repeat
their rules. It points at them instead, e.g. *ILA §4 C* = "Verbindlicher Ablauf, Schritt C".

---

## 0. Summary

- **One engine, two modes.** `basics` runs on a schedule, links existing unlinked phrases
  and never edits text. `optimize` is started by hand for one target page and may propose
  one added sentence. Both modes share the same matcher, rule checks, ledger and writer,
  so they cannot work against each other (ILA "Zusammenspiel").
- **Content comes from the CMS API, not from an HTML crawl.** For Payload sites pay reads
  the Lexical rich text with its own client, and only documents that changed since the last sync.
  Navigation, footer and teasers are not stored in the rich-text fields. So telling body
  text from navigation becomes a fact of the data model, not a guess. This answers the
  "full crawl every time" concern.
- **Rules first, models second.** Plain code finds candidate phrases, using German-aware
  phrase matching against the keyword mapping, and enforces the fixed rules. Models only
  judge the **meaning in context** of a phrase that was already found. They never choose
  the phrase and never choose a URL.
- **Local models by default.** Fast "System 1" classifiers do most of the work: an
  embedding model plus a reranker, both small enough to run on a CPU. A local LLM is used
  only for the cases those two can't decide, and to draft Optimizer sentences. The hosted
  decision model (Jev via the Vercel AI Gateway, already used in text-cli) and a hosted
  LLM can replace any local model behind the same interface. Which one we use is decided
  by measuring against a labelled test set.
- **Every link the engine sets goes into a ledger** with its owner, mapping version and
  evidence. Each cycle re-checks those links. Links written by editors are never touched.
- **Proposals first.** Writes use pay's write path and create drafts, which gives us a
  diff, a backup and an audit log. Publishing needs a separate approval. `basics` publishes
  on its own only for projects where a person has switched that on. The engine reports its
  measured precision so that person can decide.
- **Library here, commands in pay.** This module holds the logic and does no I/O against a
  CMS. pay-cli imports it and provides the commands (`pay links …`), so reading Payload,
  backups, the audit log, the output envelope and the agent skill come from pay (D9).

---

## 1. Scope

**In scope**

- Internal Links Basics (ILA §2) and Internal Links Optimizer (ILA "Möglicher Aufbau" §1–7).
- A read-only link-graph report: links pointing to each target, orphan pages, anchor
  distribution. It comes almost for free from the index and is useful from day one.
- Term suggestions for the content-writing agent: which anchor phrases and cluster pages new content for a
  target should mention, so Basics can link them later (ILA "Zusammenspiel").

**Out of scope**

- Creating or editing the keyword mapping (KM agents 1–3). interlink reads it, versions it
  and flags conflicts. It may *suggest* variants, but it never writes to the mapping.
- Keyword research, SERP checks, GEO.
- CMSs other than Payload in v1. The source interface leaves room for an HTML-crawl
  adapter later (§4).

---

## 2. Design decisions

**D1 — One engine, two modes.** The Optimizer's priority 1 ("vorhandener Anker") is the
same job as Basics, limited to one target, with wider variants and more candidate source
pages. Priority 2 adds generated text on top. So there is one pipeline, and `mode` decides
three things: the scope, whether generated text is allowed, and which approval is needed.

*Answer to the comment "Optimizer müsste gar nichts verlinken":* the Optimizer writes the
new anchor text, and the link is set by the same writer Basics uses. There is no second
link-setting system to keep in sync. A priority-2 proposal carries the sentence and its
link together, for two reasons. Editors review a sentence more easily when its link is in
place. And a later Basics cycle might not match the new phrase if it is a variant that is
not in the mapping.

**D2 — Read from the CMS, use HTTP only to verify.** For Payload, `pay links` reads
the documents that changed since the last sync (`updatedAt` greater than the last sync
time) in the editorial collections, with `--depth 0`. pay already knows the rest:

- which fields are rich text, including rich text inside blocks (block census),
- the locales,
- the `url_paths` templates (document → public URL),
- each document's draft or published status,
- the preview URL for a draft (`pay url … --preview`).

The live site is fetched only for pages that a proposal touches: to confirm status,
canonical and rendered H1, and to check the link after it is applied. Responses are cached
with ETag and Last-Modified. The ILA rule that navigation, footer and teasers must be told
apart from body text becomes config: a list of the editorial rich-text field paths for
each collection, proposed from pay's block census and confirmed once per project.

**D3 — Rules first, models second.** The phrase to link always comes from the matcher, the
same principle text-cli's compliance check follows ("spans come from the tokenizer, never
from the model"). Models only answer scored questions about a phrase they are given. As a
result, anchors can't be hallucinated, every link has an exact position in a Lexical node,
and runs are reproducible and cacheable.

**D4 — Local models by default, behind provider-neutral interfaces.** Four interfaces:
`Embedder`, `Reranker` (query, document → score in [0,1]), `Decider` (yes/no question →
probability) and `Drafter` (constrained text generation). Backends:

- local models: any OpenAI-compatible HTTP server (llama.cpp, Ollama, vLLM, TEI),
- hosted decisions: the Vercel AI Gateway Decisions API (Jev),
- hosted drafting: the Anthropic API.

The binary stays pure Go, with no cgo. Models run in a separate local server.

**D5 — One ledger.** One workspace folder per project (`pay links init`), with the state
as JSON files under `state/` (decided 2026-12-11, decision 10): `index.json` (the content
index and its links), `proposals.json` (every proposal with its checks, scores, decisions
and applied changes, plus the remembered rejections and the version of each page right
after the engine's last write to it), `runs.jsonl` (one line per run with
the data versions it used), `cache.json` (model answers), `targets.json` (live checks of
the targets) and `snapshots/` (every mapping snapshot used). Both modes read the same
proposals, so they can't create duplicate or conflicting links (ILA §7, last paragraph).
Each file is rewritten atomically, and a lock file allows one run at a time. A SQLite
driver would have been a large addition to pay for a few thousand pages; if several
people or machines need to run it at the same time, a shared Postgres can replace the
files later (P7).

**D6 — All writes use pay's write path.** `pay links apply` computes the edited field and
writes it the way `pay update <collection> <id> --data @- --draft` does, first as a dry run
to get the diff. So every write gets pay's backup, its audit log and the guard that refuses
a save that would take a live page offline. The interlink library never sends requests to
the CMS. The field is
sent as a whole: rich text inside a block row means the whole `layout` array, because pay
refuses a partial write into a block row and a write body replaces the full field anyway.
Before the real write, code checks that the diff touches only the expected node path
(§8). We do not round-trip through Markdown (`--set-md`), because a round trip could
normalise nodes that we didn't mean to change.

**D7 — Internal links point to documents, not URLs.** A Payload Lexical link node can be
`linkType: internal` with `doc: {relationTo, value}` instead of a URL. That form survives
slug changes, and it is what editors produce in the admin UI. We use it whenever the
target is a CMS document and fall back to a `custom` URL otherwise. Existing links of
either kind are normalised to the same canonical target, so duplicates are detected
(ILA §5 "kein Duplikat").

**D8 — The mapping is versioned input.** Each import is stored as an immutable snapshot
with a content hash, and every proposal records the snapshot it used. The diff between two
snapshots tells us which targets and keywords changed, and only those are matched again.
This also answers comment 3 (§10).

**D9 — interlink is a library; the commands live in pay (decided 2026-12-11).** pay already
has what the engine needs around the matching: the Payload client, the block census, Lexical
conversion, backups, the audit log, the output envelope, the error codes and the agent
skill. So pay-cli imports this module and adds the `pay links` command family. interlink
keeps the logic that does not depend on a CMS (normalisation, mapping, matcher, rules,
model cascade, selection) and is tested on its own. Two consequences:

- Every dependency of interlink becomes a dependency of pay, so this module keeps its
  dependency list short. That decided the ledger's storage (D5): JSON files, no database
  driver. The one large dependency is the Anthropic SDK of the hosted drafter.
- The Lexical work (paragraphs with node paths, wrapping a span in a link) uses pay's
  `internal/lexical`. interlink works on neutral types (`content`: page, paragraph, span),
  which keeps a later HTML source possible.

---

## 3. Architecture

```
 mapping (sheet / CSV / DB) ─import─▶ ┌──────────── ledger (JSON files) ────────────┐
                                      │ mapping snapshots · pages · paragraphs        │
 Payload ─pay find (changes only)────▶│ links (editorial | engine) · proposals · runs │
 Search Console (optional) ─gsc──────▶│ model decisions + model ids · applied changes │
                                      └──────────▲──────────────────┬────────────────┘
                                                 │                  │
   ┌──────────── pipeline (shared by basics and optimize) ──────────┴────────────┐
   │ 1 scope → 2 match (phrases) → 3 guard (fixed rules) → 4 judge (models)       │
   │ → 5 draft (optimize, priority 2 only) → 6 select and rank → 7 report         │
   └───────────────────────────────────────────────────────────────────────────────┘
                                                 │ approved
        apply: edit Lexical ─▶ pay update --draft ─▶ check preview ─▶ publish (approval) ─▶ check live page
```

| ILA component (§3)   | interlink                                    | Note |
|----------------------|----------------------------------------------|------|
| Orchestrator         | `pay links` (in pay)                         | modes, approvals, run log with data versions |
| Keyword-Mapping-Modul| `mapping`                                    | import, validate, snapshot, diff, lookup |
| Crawler/Linkgraph    | `pay links index` (in pay), `linkgraph`      | reads the CMS; HTTP only to verify |
| Themenmodul          | `judge`, `model` (embeddings)                | target profile against the context of a phrase |
| Linkplaner           | `match`, `draft`, `plan`                     | phrases, priority-2 drafts, selection |
| Validator            | `guard`                                      | the ILA §5 checklist written as code |
| SEO-Datenmodul       | `signals`                                    | optional, from gsc-cli or `gsc.csv` |
| CMS-Agent            | `pay links apply` (in pay)                   | edits the field with pay's Lexical code, writes through pay's write path |
| Browser-QA           | `pay links verify` (in pay)                  | checks the preview and the live HTML |

---

## 4. Module layout

interlink, this module: a library with no CLI and no I/O against a CMS.

```
interlink/
  textnorm/             German-aware normalisation: case, umlauts, hyphens, compounds, stemming  (P0 ✅)
  mapping/              mapping CSV import, validation, snapshots, diff, lookup                  (P0 ✅)
  content/              neutral types: Page, Paragraph, Span, Link                               (P1–P6 ✅)
  match/                phrase index (hashed token windows), variant rules                       (P1–P6 ✅)
  guard/                fixed rules (ILA §5) as pure functions that return reason codes          (P1–P6 ✅)
  model/                Embedder, Reranker, Decider, Drafter interfaces                          (P1–P6 ✅)
    openaicompat/       llama.cpp, Ollama, vLLM, TEI
    aigateway/          Decisions API (Jev)
    anthropic/          hosted drafting fallback
  judge/                model cascade (embed → rerank → decide), calibration                     (P1–P6 ✅)
  draft/                Optimizer priority 2: prompt, constraints, diff and repetition checks    (P1–P6 ✅)
  plan/                 selection, link budgets, ranking (ILA §4 F)                              (P1–P6 ✅)
  signals/              Search Console data, from gsc-cli output or gsc.csv                      (P1–P6 ✅)
  ledger/               content index, proposals, rejections, runs; JSON (D5)                    (P1–P6 ✅)
  eval/                 test-set runner, metrics, threshold calibration                          (P1–P6 ✅)
```

pay-cli: the commands, in `internal/cli/links*.go`.

```
pay links mapping …     the mapping commands over interlink/mapping                              (P0 ✅)
pay links init          creates the workspace: links.toml, state/                                (P1–P6 ✅)
pay links index …       reads changed Payload documents, extracts paragraphs and links with
                        pay's internal/lexical, fills the ledger                                 (P1–P6 ✅)
pay links basics | optimize | proposals | apply | publish | revert | verify | eval | models …
                        the pipeline; writes go through pay's write path: backups, audit, drafts (P1–P6 ✅)
```

The model backends are the only part of interlink that does network I/O. They talk to
model servers and take their `*http.Client` from the caller.

---

## 5. Data model

### 5.1 Mapping (input contract)

Each entry is one target page and carries the minimum fields from ILA §2, plus three
fields for linking. The team provides it as a CSV export of a Google Sheet, specified in
[INPUT-FORMATS.md](INPUT-FORMATS.md). The YAML below shows the same fields as they look
in a snapshot:

```yaml
project: demo
language: de
market: AT
snapshot: km-2026-10-01T13:44Z        # id, plus a content hash computed on import
targets:
  - id: m-0142
    url: https://www.example.com/sardinien-urlaub/
    main_keyword: Sardinien Urlaub
    keywords: [Urlaub auf Sardinien, Sardinien Reisen]   # SEO terms, max 4 incl. main (KM §9)
    cluster: sardinien
    role: hub                           # hub | spoke | offer | blog (optional)
    priority: 2                         # optional
    link_variants: [Sardinien-Urlaub]   # extra anchors allowed for linking; not SEO terms
    never_anchor: []                    # phrases that must not link here
    protected: []                       # extra protected phrases when this page is a SOURCE
```

- KM leaves open whether SEO keywords and link texts should be separate lists. Proposal:
  one entry with two lists. `keywords` are the SEO terms and belong to exactly one page.
  `link_variants` are extra anchors. An empty `link_variants` means only the variants
  derived from `keywords` by the rules in §6.1. If a variant resolves to two targets, that
  is an ambiguity: it is reported and never linked.
- In today's sheet the main keyword is marked by bold text, which a machine can't read
  reliably. The CSV therefore has an explicit `main_keyword` column.
- Import checks: a keyword used on two targets, or two keywords that become identical after
  normalisation (error, because the match would be ambiguous). A target URL that redirects
  or isn't canonical (warning, after verification). A missing number is stored as missing,
  never as 0 (KM §4).

### 5.2 Content index

- **Page:** source id (collection, document id, locale), URL, canonical, status, title,
  H1, `updatedAt`, content hash, editorial field paths.
- **Paragraph:** page, field path plus Lexical node path, kind, text, hash, position,
  embedding (computed only when needed). Kind is one of: paragraph, list item, quote, or
  heading. Headings are kept as context but are never linked.
- **Link:** source page, paragraph and node path; anchor text; normalised target (document
  reference or canonical URL); `linkType`; origin (`editorial`, or `engine:<proposal>`);
  first seen; last seen.

### 5.3 Proposal

A proposal holds the ILA §6 output fields, plus these:

- id, mode, priority (P1 or P2), rank, mapping snapshot
- target, source page, paragraph hash, span (node path and offsets), anchor
- original paragraph, and the proposed paragraph for P2
- the result of every guard check (pass or fail, with a reason code)
- judge scores, each with model id and version
- Search Console evidence with its source, period and date (missing stays missing)
- status: `proposed → approved | rejected → drafted → published → verified`, or `stale`
  or `reverted`
- reviewer and timestamps

**Rejections are remembered**, keyed by (paragraph hash, anchor, target). The same
proposal is never made again until that paragraph changes. That is what stops scheduled
cycles from asking editors the same thing every night. A link the engine took back
(reverted, or removed by an editor and found gone) is remembered the same way, so it is
not set again by the next cycle. Approvals and rejections also
become labelled data for calibration (§7.5).

---

## 6. Pipeline

### 6.1 Basics (one cycle)

1. **Sync.** Take the mapping snapshot and diff it against the last one. Read the CMS
   documents changed since the last sync. The work set is: every changed paragraph against
   all targets, plus every paragraph against the targets whose mapping entry changed.
2. **Match (rules only).** Find spans that are equal to a keyword or variant of a target
   after normalisation:
   - case folding, Unicode NFC, and equivalence of ä/ae, ö/oe, ü/ue and ß/ss
   - hyphen, space and compound forms are equal: "Sardinien-Urlaub" = "Sardinien Urlaub"
     = "Sardinienurlaub". Compounds are split against the mapping's own vocabulary, so we
     don't need a dictionary.
   - inflection: the Snowball German stemmer on each token ("Urlaubs", "Urlaube")
   - word order with small function words in between: "Urlaub auf Sardinien" ⇔
     "Sardinien Urlaub" when the content words match as a set and the words in between
     come from a short list of prepositions and articles (auf, in, im, am, an, nach, der,
     die, das, dem, den …), configured per language. Variants produced this way are
     marked `derived` and need a higher judge score than exact mapping entries.
   - matching works on tokens, never substrings ("Rom" never matches inside "Romantik")
   - the longest match wins. If two overlapping matches point to different targets, the
     longer one wins; on a tie the case is ambiguous, skipped and reported.
3. **Guard (fixed rules, each with a reason code).** Sources: ILA §2 table, §4 C and §5.
   - the span is already inside a link → skip
   - the paragraph is not editorial (heading, caption, button, teaser block) → skip
   - the source is the target, canonical aliases included → skip
   - the source already links to the target anywhere in its editorial content → skip
     (ILA example 2: never a second link)
   - the span overlaps a protected phrase of the source → skip (ILA §4 C basic rule).
     Protected phrases are the source page's main keyword, its keywords, phrases from its
     H1 and title, and the project's protected list.
   - the target isn't 200, isn't indexable or isn't canonical → skip and flag
   - link budgets: at most N new links per page per cycle (default 3), at most one per
     paragraph, at most M per target per cycle, and a cap on links per 100 words. All
     limits apply together and each is configurable per project (decision 7).
   - the document has an unpublished draft newer than the published version → skip, so
     we never overwrite an editor's work in progress
   - the same paragraph, anchor and target were rejected before → skip
4. **Judge (models).** Only one question: do the meaning and the context fit? (ILA §2).
   The cascade is described in §7. The output is a probability and a band: accept,
   review or reject.
5. **Select.** Per page and target, take the first eligible occurrence and prefer
   paragraphs that come earlier in the body. The order follows ILA §4 F.
6. **Output.** Proposals. In `--auto` mode, proposals in the accept band go straight to
   apply (§8).

*Example (ILA example 2).* On `/reiseblog/sardinien/sardinien-tipps/` the phrase
"Urlaub auf Sardinien" matches target `m-0142` through the word-order rule (`derived`).
The guard finds no overlap with that page's own protected phrases and no existing link to
`/sardinien-urlaub/`. The judge scores it high, and the proposal links the phrase without
changing the sentence. If the page already links to `/sardinien-urlaub/`, the guard stops
it with reason `already_linked` and no second link is made.

### 6.2 Optimize (one campaign)

These are the ILA §4 steps A–F:

- **A. Resolve the target.** The input is a URL or a keyword, looked up in the mapping. If
  there are zero or several matches, stop and list the candidates (exit code
  `needs_input`). Never guess. Then read the target and build its **target profile**:
  title, H1, main keyword, the topics it covers (headings plus the first paragraphs) and
  an embedding. Flag it when the mapping and the page content disagree.
- **B. Choose candidate source pages.** The four sets ILA lists: (1) pages in the cluster,
  (2) pages in adjacent clusters, (3) parent pages, hubs and the home page, (4) pages the
  target links to. Plus a fifth: (5) the top-k paragraphs on the whole site by embedding
  similarity to the target profile. Set 5 is what finds sources for "a topic that hardly
  appears anywhere else". The report names which sets were checked (ILA coverage rule).
- **C. Build the protection set** for each source page. This is the same guard as in
  Basics. The exact wording of the paragraph is also stored, for the check before apply.
- **D. Priority 1.** Run the matcher for this one target with wider variants: the mapping
  keywords, the derived variants, and paraphrases suggested by the drafter (for example
  "Sommerurlaub am Strand" for a summer-holiday hub). A paraphrase becomes a candidate
  only if it occurs word for word in the text, which the matcher confirms. So no anchor
  is ever invented.
- **E. Priority 2.** Only when priority 1 finds fewer links than requested. For the
  best-scoring paragraphs that have no priority-1 anchor, the drafter writes the smallest
  possible edit: extend one sentence, or add one sentence. It produces three candidates
  per paragraph. After generation, code checks each candidate:
  - the original paragraph is kept: the edit must be a single insertion, and no protected
    word may be changed or removed
  - the inserted text contains the anchor exactly once, and the anchor is not a protected
    phrase of the source page
  - at most about 25 inserted words
  - not a near-copy of another sentence the engine has inserted anywhere on the site,
    measured by character 5-gram Jaccard similarity and embedding cosine (ILA: "keine
    Serien aus nahezu identischen Standardsätzen")
  - correct language. A German style check through `text lint` (text-cli) is optional.
  - the judge scores the edited paragraph again, for naturalness and fit with the target

  The best candidate that passes every check is kept.
- **F. Rank.** As ILA §4 F orders it. Search Console data only breaks ties and never
  blocks or allows a link.

The output is a review sheet (Markdown or HTML, plus JSON) with the ILA §6 fields. Nothing
is written without approval.

---

## 7. Models

### 7.1 Which question each model answers

| Step | Question | Model type | When it runs |
|---|---|---|---|
| Find sources (Optimize B, set 5) | Which paragraphs talk about the target's topic? | embedding model | once per paragraph, cached by its hash |
| Judge, stage 1 | Does this phrase in this sentence mean the target's topic? | reranker. Query = the sentence and its neighbours, with the anchor marked. Document = the target profile. | for every candidate; milliseconds on a CPU |
| Judge, stage 2 (only when stage 1 is unsure) | Yes/no: "Would a reader who clicks '‹anchor›' here expect a page about ‹profile›?" and "Does the link fit what the sentence says?" | decision model: a local LLM reading the yes/no probabilities, or Jev | only for candidates between the thresholds |
| Draft (Optimize priority 2) | Write the smallest possible extension | instruction-following LLM | only for the paragraphs selected |

The "System 1" classifiers are the reranker and the decision model. They are fast, return
a probability and produce no text, so they can't make up an anchor. Only drafting
generates text, and every draft is reviewed by a person.

### 7.2 Local models (default)

The models run in a local server that speaks the OpenAI-compatible HTTP API. The reference
setup is llama.cpp `llama-server`: it serves embeddings, `/v1/rerank`, and chat with
constrained output and token probabilities. Ollama, vLLM and Hugging Face TEI work for
the parts they support.

Candidates to measure on German content. This list is from mid-2026 and gets refreshed at
the start of phase 3:

| Role | Candidates | Note |
|---|---|---|
| Embeddings | Qwen3-Embedding-0.6B, BAAI bge-m3, EmbeddingGemma-300M, multilingual-e5-large-instruct | ≤0.6B runs fine on a CPU |
| Reranker | Qwen3-Reranker-0.6B, bge-reranker-v2-m3 | the main classifier. Check each licence: jina-reranker-v2-multilingual, for example, is non-commercial and therefore excluded. |
| Decision / judge LLM | Qwen3 8B–14B, Gemma 3 12B, Mistral Small 3.x 24B | yes/no from token probabilities, constrained output |
| Drafter | the same families, the largest the hardware allows | editors judge the German |

Hardware (decision 1): GPU and CPU machines are available. Embeddings and the reranker
run on the CPU, or on the GPU when it is free. The judge and drafter LLMs run on the GPU.

### 7.3 Hosted alternatives (same interfaces)

- **Decider:** Jev (`typesafe-ai/jev`) through the Vercel AI Gateway Decisions API. text-cli
  already has this client (`internal/aigateway`). We copy its wire types, or move them into
  a shared module. According to text-cli's README it costs fractions of a cent per sentence.
- **Drafter:** Claude Opus 5.5 (`claude-opus-5-5`) through the Anthropic API, if local
  German drafts don't pass editorial review. The model id is a config value.
- **Data protection:** hosted backends are allowed (decision 2). A per-project switch
  stays, for clients whose contracts forbid sending text out.

### 7.4 Cascade and thresholds

Let `s` be the reranker score:

- `s ≥ t_hi` → accept
- `s ≤ t_lo` → reject
- in between → ask the decision model for probability `p`. `p ≥ t_dec` → accept,
  otherwise review or reject.

The mode decides what "accept" means. In `basics --auto`, accepted proposals are applied,
and published only if the project allows it (§8). Everywhere else they go to a person for
review. Thresholds are set per project by
calibration (§7.5) and stored together with the model ids they were measured with.

**Cache.** Results are stored under the key (model id and version, question fingerprint,
input hash), the way text-cli's compliance check caches. A rerun over unchanged paragraphs
calls no model.

### 7.5 Evaluation: measurements pick models and thresholds, not taste

- **Test set from the first project.** Start with the link connections the SEO team
  already reviewed in the KM work. Add 300–500 labelled candidates sampled from the matcher's output, spread over
  exact matches, derived variants, ambiguous terms and priority-2 drafts. Labels: link ok,
  wrong meaning, wrong target, not helpful. The SEO team labels them in roughly 2–3 hours;
  the review sheet doubles as the labelling tool.
- **Metrics:**
  - precision in the auto-apply band. Proposed bar: ≥ 0.97 before `basics` may publish
    on its own.
  - recall against the test set
  - size of the review band, i.e. how much editors have to review
  - time and cost per 1,000 candidates
- `pay links eval` runs every backend combination on the same set and prints one table.
- Every approval and rejection in production is added to the set.

---

## 8. Apply, verify, revert

1. **Check again before applying** (ILA §7). Is the mapping snapshot still current for
   this target? Is the paragraph hash unchanged? Run the guard again on the current
   content. If anything changed, mark the proposal `stale` and validate it again instead
   of applying it blindly.
2. **Edit.** `lexical` splits the text node into before, link and after. The link node
   keeps the original text node, including its format bitmask. A span that crosses text
   nodes with different formatting is not applied automatically in v1; it is reported.
   For priority 2, the approved run of text is inserted.
3. **Write.** Through pay's update path as a draft, first as a dry run. Check in code that
   the diff touches only the expected node path. Then run the real write; pay makes a backup.
4. **Verify (Browser-QA).** Open the draft's preview (`pay url … --preview`) and parse the
   HTML. Check that the anchor is in the main content with the expected href, that the
   paragraph's other links are unchanged, and that nothing else in the paragraph changed.
5. **Publish.** Needs a separate approval (`pay links publish <ids>`). The one exception
   is `basics --auto` for a project where a person has set `publish = "auto"` in the
   project config (decision 4). Without that setting, auto mode stops at drafts.
   Afterwards, check the live page.
6. **Ledger.** The link is recorded with origin `engine:<proposal>`, the mapping snapshot,
   the model scores and the reviewer.
7. **Revert.** `pay links revert <id>` removes exactly the engine's link node, or the
   inserted sentence, through the same write path. pay's backups are the safety net.

---

## 9. Maintaining engine-owned links (answer to comment 2)

Each cycle checks every link the engine set. The check uses the index, not a crawl:

- Is the link still there, with the same anchor text?
- Does the target still return 200, and is it still indexable and canonical?
- Does the mapping still assign this anchor to this target?

If the mapping moved the keyword to another target, the engine proposes to retarget the
link (needs review). If the target is gone, it proposes to remove the link.

Links written by editors are never changed. They are only read, to avoid duplicates. The
engine never takes over or deletes a link it didn't set.

---

## 10. Operations

- **Cycle.** `pay links basics run`, scheduled with cron or a systemd timer, e.g. nightly.
  It can also be started by hand at any time.
- **Size and cost.** To be measured in phases 1 and 3. Order of magnitude: 400–1,000
  documents and tens of thousands of paragraphs. The first full index with embeddings takes
  minutes on a GPU, or tens of minutes on a CPU. A daily cycle only reads changed
  documents and takes seconds to minutes. The reranker handles a few hundred candidates per
  cycle in seconds to minutes on a CPU.
- **How often the mapping is updated (comment 3).** Mapping changes belong to the KM
  workflow and need a person's approval; KM says final main keywords are a team decision.
  The engine reads the current snapshot every cycle, and a changed snapshot triggers
  re-matching of what changed. Recommendation: update the mapping when new content is
  published (by the content-writing agent) and in a monthly review. Don't let it change on its own. Sources
  (decision 3): Google Sheets as a CSV export, and Search Console read through gsc-cli.
- **Locks.** One run per project at a time, enforced by `state/lock` in the workspace, so
  Basics and Optimize never write at the same time. A lock older than 24 hours is taken
  over with a warning (a crashed run).
- **Audit.** Every run logs the data versions it used: mapping snapshot, CMS sync time and
  model ids (ILA §3, Orchestrator).

---

## 11. CLI surface

The commands are a `pay` command family (D9), so they follow pay's rules: one JSON
envelope, pay's error codes and exit codes, `--dry-run` on every write, help with examples
and common mistakes, and a section in pay's agent skill. Shipped (P0–P6):

```
pay links mapping validate|import|diff|show     # the keyword mapping
pay links init [--collections a,b]              # the workspace: links.toml, input files, state/
pay links index sync [--full]                   # incremental read from the CMS
pay links graph report [--target T]             # links per target, orphans, anchors
pay links basics run [--auto] [--no-sync] [--no-models] [--limit N]
                                                # one cycle; proposals, or apply in auto mode
pay links optimize --target <url|phrase> [--mode analyze|draft] [--want N] [--paraphrase]
pay links proposals list|show|approve|reject|export [--format md|html|json|gold]
pay links apply <ids> [--publish]               # write approved proposals as drafts
pay links publish <ids>                         # separate approval
pay links revert <ids> [--draft-only]
pay links verify [ids] [--live]                 # §9 maintenance and §8 checks
pay links eval [--gold <file>] [--calibrate [--write]]   # §7.5
pay links models check [--draft]                # is the model server reachable, are models loaded
```

Planned (P7): `pay links suggest-terms --target <url>` for the content-writing agent.

---

## 12. Phases

| Phase | Deliverable | Done when | Size |
|---|---|---|---|
| **P0 Foundations** ✅ code done 2026-12-09 | module; `textnorm` (German normalisation); mapping CSV format, importer, validator, snapshots, diff, lookup; `pay links mapping validate\|import\|diff\|show` in pay-cli | ✅ code and tests. ⏳ the first project's sheet imports with no errors, or with every conflict documented | S |
| **P1 Index (read-only)** ✅ code done 2026-12-11 | ledger (JSON files, D5); Payload source in pay; Lexical → paragraphs and links; incremental sync; `exclusions.csv`; link-graph report; start labelling the test set | the report matches a spot check of 20 pages of the first project | M |
| **P2 Basics without models** ✅ code done 2026-12-11 | matcher, `textnorm`, guard, proposals | precision and recall of the rules alone measured on the test set (the baseline) | M |
| **P3 Models** ✅ code done 2026-12-11 | model interfaces, local backends, judge cascade, eval harness, Jev backend for comparison | a chosen model setup and thresholds, with precision in the accept band documented | M |
| **P4 Apply** ✅ code done 2026-12-11 | Lexical edit, pay draft write, preview check, publish, revert, link ownership in the ledger | 20 approved links applied end to end as drafts, and reverted cleanly | M |
| **P5 Optimizer** ✅ code done 2026-12-11 | target resolution, semantic source search, wider priority-1 variants, priority-2 drafting with constraints, review sheet | the Sommerurlaub example (ILA example 1) runs end to end, and editors accept an agreed share of the priority-2 drafts | L |
| **P6 Autonomous Basics** ✅ code done 2026-12-11 | schedule, maintenance of engine links, auto-apply above the calibrated band, per-project `publish = "auto"` switch, cycle report | proposal-only runs that report precision in the accept band (recommended: ≥ 0.97 over 4 weeks); a person then switches on auto-publish per project | S |
| **P7 Later** | term suggestions for the content-writing agent, HTML-crawl source for other sites, shared Postgres ledger | — | — |

P1 is useful by itself: it shows where internal links are missing before any link is set.

"Code done" means built and tested against a simulated Payload site and simulated model
servers. Each phase's "done when" needs the first real project: its sheet, its pages, a
labelled test set and a model server. The schedule of P6 is the caller's (cron or CI
running `pay links basics run --auto --yes` and `pay links verify --live`).

---

## 13. Answers to the open questions in ILA ("Kommentare/Fragen")

| Question | Answer |
|---|---|
| "Optimizer müsste gar nichts verlinken, wenn Basics aktiv ist" | Yes, with one writer: the Optimizer creates anchor text, and the link goes through the same apply path and ledger as Basics. A priority-2 proposal carries sentence and link together so it is reviewed as one change (D1). |
| "Bestehende Links bei jedem Sync prüfen oder ignorieren?" | Check the links the engine set (presence, target status, mapping still valid); ignore editors' links except for duplicate detection (§9). This uses the index, so it is cheap. |
| "Wie oft muss das Keyword Mapping aktualisiert werden, autonom?" | Not autonomous. The mapping is input with versions and a person's approval. Snapshot diffs trigger re-matching only of what changed (D8, §10). |
| "Beide Tools müssen immer einen kompletten Crawl machen" | No. Content is read from the CMS API, only what changed since the last sync. Live HTTP requests are made only for pages that a proposal touches (D2). |

---

## 14. Decisions

Decisions 1–7 were made on 2026-12-09, 8 to 10 on 2026-12-11.

| # | Question | Decision | Where it shows |
|---|---|---|---|
| 1 | Hardware for local models | GPU and CPU machines are available | §7.2: judge and drafter on the GPU, embeddings and reranker on the CPU |
| 2 | May customer text go to hosted models? | Yes | §7.3: hosted backends allowed; a per-project switch stays |
| 3 | Mapping source of truth | Google Sheets, plus Search Console. The team provides lists in the format we define. | [INPUT-FORMATS.md](INPUT-FORMATS.md); Search Console through gsc-cli |
| 4 | How autonomous Basics should be | It may publish if the user allows it | §8 step 5: per-project `publish = "auto"`, set by a person |
| 5 | Payload only in v1 | Yes | §1 |
| 6 | Module name | `github.com/KLIXPERT-io/interlink` | go.mod |
| 7 | Link budgets | All three: per page per cycle, per paragraph, per target per cycle | §6.1 step 3, configurable per project |
| 8 | Repository visibility | Public. Client names, client URLs and client data stay out of the repository; examples use example.com | README, `examples/` |
| 9 | Where the commands live | In pay, as `pay links …`; interlink is the library | D9, §4, §11 |
| 10 | The ledger's storage | JSON files in a per-project workspace folder, written atomically, one run at a time by a lock file | D5, §10 |

---

## 15. Risks

| Risk | Mitigation |
|---|---|
| False matches from German morphology (e.g. "Rom" inside "Romantik") | match tokens, never substrings; `derived` variants need a higher score |
| Ambiguous place or brand names | judge stage 2; `never_anchor` in the mapping |
| Editorial text stored outside rich text (plain teaser fields) | v1 links only rich-text fields from the configured editorial paths |
| An editor saves while the engine writes | check `updatedAt` right before the write; skip documents with a pending draft; pay's draft guard |
| Over-linking, or the same anchor all over the site | link budgets; anchor variety per target shown in the report |
| Model behaviour changes with a new version | pin model versions; versions are part of cache keys; rerun the eval on every upgrade |
| A wrong mapping produces wrong links | the guard flags mismatches between mapping and content (ILA §4 C) instead of linking |
