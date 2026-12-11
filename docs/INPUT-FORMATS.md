# Input formats

What the SEO team provides to the link engine (`pay links`, built on this module), and in
which format. All lists are CSV files
exported from Google Sheets: one tab per file, first row = column names.

| File | Needed from | Status |
|---|---|---|
| [`mapping.csv`](#1-mappingcsv--the-keyword-mapping) | P0 (now) | read by `pay links mapping …` |
| [Search Console](#2-search-console) | P3 (ranking only) | nothing to export: read through gsc-cli |
| [`exclusions.csv`](#3-exclusionscsv--pages-the-engine-must-not-touch) | P1 | format fixed, reader comes in P1 |
| [`protected.csv`](#4-protectedcsv--phrases-that-must-never-become-a-link) | P2 | format fixed, reader comes in P2 |

Template: [`examples/mapping.csv`](../examples/mapping.csv). Copy it into a Google Sheet,
fill it in, export it, check it:

```sh
pay links mapping validate mapping.csv --language de --market AT
```

---

## 1. `mapping.csv` — the keyword mapping

One row per **target page**: a page that should receive internal links for its keywords.

### Export from Google Sheets

*File → Download → Comma-separated values (.csv)*. This exports the open tab only.
Encoding is UTF-8, which is correct; umlauts and „quotes“ are fine.

### Columns

Column names are not case-sensitive, and their order doesn't matter. Columns the importer
doesn't know (search volume, comments, …) may stay in the sheet: they are ignored, with
one `unknown_column` warning each.

| Column | Required | Content | Example |
|---|---|---|---|
| `url` | **yes** | The target page's canonical, absolute URL. No `?parameters`, no `#anchors`. Keep the trailing slash exactly as the site uses it. | `https://www.example.com/sardinien-urlaub/` |
| `main_keyword` | **yes** | The page's main keyword, one phrase. A separate column, because bold text in the sheet is not read. | `Sardinien Urlaub` |
| `keywords` | no | Further SEO keywords of this page. At most 3, so 4 with the main keyword. | `Sardinien Reisen` |
| `link_variants` | no | Extra anchor texts that may link to this page but are not SEO keywords. See "Variants" below for what you don't need to list. | `Urlaub auf Sardinien\|Ferien auf Sardinien` |
| `never_anchor` | no | Phrases that must **never** link to this page. | `Kreta Wetter` |
| `protected` | no | Phrases **on this page** that must never be turned into a link or reworded. This page's main keyword, its keywords, H1 and title are protected automatically. | `beste Reisezeit für Sardinien` |
| `cluster` | recommended | Name of the topic cluster. Use the same spelling for all pages of the cluster. The Optimizer uses it to choose source pages. | `sardinien` |
| `role` | no | `hub`, `spoke`, `offer`, `blog` or `other`. | `hub` |
| `priority` | no | `1` (highest) to `5`. Empty means "not set", never 0. | `2` |
| `language` | **yes**\* | `de` or `en`. \*Can be left empty for all rows and passed as `--language de`. | `de` |
| `market` | no | `AT`, `DE`, `CH` … Can also be passed as `--market AT`. | `AT` |
| `status` | no | `active` (default) or `paused`. A paused page gets no new links, but its keywords stay protected and still count for conflict checks. | `active` |
| `id` | no | Your own stable id for the row. Must be unique if used. | `m-001` |
| `notes` | no | Free text for people. Ignored by the engine; editing it doesn't create a new mapping version. | |

### Several phrases in one cell

Separate them with `|`. A line break inside the cell (Ctrl+Enter in Google Sheets) works
too. Spaces around the separator don't matter. A phrase that repeats one already in the
row is dropped with a warning.

```
Sardinien Reisen | Sardinien Ferien
```

### Variants: what you do NOT need to list

The importer recognises these forms on its own:

- upper and lower case, ä/ae, ö/oe, ü/ue, ß/ss
- hyphen, space and compound: `Sardinien-Urlaub` = `Sardinien Urlaub` = `Sardinienurlaub`
- inflection: `Urlaubs`, `Reisen` ↔ `Reise`
- word order with small words in between: `Urlaub auf Sardinien` ↔ `Sardinien Urlaub`

Forms found this way need a stronger model score before they are linked. List a
phrase in `link_variants` when you want it treated as an approved anchor in its own right.

### What the check reports

`pay links mapping validate` lists every finding with its **spreadsheet row number**
(the header is row 1).

- **Errors** make the mapping unusable, because a link could go to the wrong page.
  `mapping import` refuses a file that has errors.
- **Warnings** break a team rule or look doubtful. They don't block the import.

| Code | Kind | Meaning | Fix |
|---|---|---|---|
| `empty_file`, `no_targets` | error | the file has no header row, or a header and no rows | export the tab that holds the mapping |
| `missing_column` | error | `url` or `main_keyword` column is missing | add the column |
| `duplicate_column` | error | a column appears twice | delete one |
| `missing_url`, `invalid_url` | error | the URL is empty or not an absolute http(s) URL | write the full URL |
| `url_has_query`, `url_has_fragment` | error | the URL has `?…` or `#…` | use the canonical page URL |
| `duplicate_url` | error | the same page is in several rows | merge the rows |
| `duplicate_id` | error | the same id is in several rows | make the ids unique |
| `missing_main_keyword` | error | `main_keyword` is empty | fill it in |
| `missing_language`, `unsupported_language` | error | no language, or one other than `de`/`en` | fill it in, or pass `--language` |
| `invalid_role`, `invalid_priority`, `invalid_status` | error | a value outside the allowed list | see the columns table |
| `keyword_conflict` | error | one SEO keyword is assigned to two pages, also when spelled differently (`Sardinien-Urlaub` / `Sardinienurlaub`) | give it to one page |
| `anchor_conflict` | error | a link variant equals a keyword or variant of another page | remove it from one page |
| `never_anchor_conflict` | error | a phrase is both an anchor and a never_anchor of the same page | remove one |
| `keyword_overlap` | warning | the same words in another order or form on two pages (`Urlaub auf Sardinien` / `Sardinien Urlaub`). Usually one search intent. The engine won't link these phrases until this is resolved. | give the intent to one page, or confirm both |
| `too_many_keywords` | warning | more than 4 SEO keywords on a page | keep the best 4 |
| `short_phrase` | warning | an anchor shorter than 3 letters | use a longer phrase |
| `missing_cluster`, `no_clusters` | warning | cluster empty in some rows, or in all of them | fill in the cluster |
| `mixed_hosts` | warning | URLs on more than one host (`www.` and without) | use the canonical host everywhere |
| `unknown_column` | warning | a column the importer doesn't read | none needed; it is ignored |
| `duplicate_keyword`, `redundant_variant` | warning | a phrase repeats another one in the same row | none needed; the repeat is ignored |

### Versions

`pay links mapping import mapping.csv --out snapshots/latest.json` stores an accepted
mapping as a **snapshot**. Its id (`km-…`) comes from the content: the same sheet imported
twice gets the same id. Row order, phrase order inside a cell and notes don't change it.
Every link proposal names the snapshot it was made from.

`pay links mapping diff snapshots/latest.json mapping.csv` shows which pages changed in a
new export.

---

## 2. Search Console

Nothing to export. The engine reads Search Console through
[gsc-cli](https://github.com/KLIXPERT-io/gsc-cli), with the same access gsc-cli already
has. For each project we only need the **property** name, e.g.
`https://www.example.com/` or `sc-domain:example.com`.

Search Console data is used only to rank proposals (and later to report on them). It
never decides whether a link is allowed. A missing value stays missing; it is never
treated as 0.

If an export is easier for a project than gsc-cli access, use this format
(`gsc.csv`, one row per page and query):

| Column | Content |
|---|---|
| `page` | absolute URL |
| `query` | search query |
| `clicks`, `impressions` | whole numbers; empty = not available (not 0) |
| `position` | average position |
| `start_date`, `end_date` | the period, `YYYY-MM-DD` |
| `property` | the property the data comes from |

---

## 3. `exclusions.csv` — pages the engine must not touch

Pages that are never edited (as **source**) or never linked to (as **target**): legal
pages, staff pages, expired offers, filter pages, campaign pages.

| Column | Required | Content | Example |
|---|---|---|---|
| `url_pattern` | yes | An exact URL, or a URL prefix ending in `*` | `https://www.example.com/impressum/`, `https://www.example.com/angebote/archiv/*` |
| `applies_to` | no | `source`, `target` or `both` (default) | `both` |
| `reason` | no | for people | `Rechtstext` |

---

## 4. `protected.csv` — phrases that must never become a link

Phrases protected across the whole site or on some pages. Examples: brand and product
names, legal wording, slogans. This is in addition to each page's automatically protected
main keyword, keywords, H1 and title, and the `protected` column of the mapping.

| Column | Required | Content | Example |
|---|---|---|---|
| `phrase` | yes | the phrase | `Bestpreisgarantie` |
| `url_pattern` | no | where it applies, as in exclusions; empty = everywhere | `https://www.example.com/angebote/*` |
| `reason` | no | for people | `rechtlich geprüfte Formulierung` |
