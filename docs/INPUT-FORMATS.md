# Input formats

What the SEO team provides to the link engine (`pay links`, built on this module), and in
which format. All lists are CSV files
exported from Google Sheets: one tab per file, first row = column names.

| File | Needed from | Status |
|---|---|---|
| [`mapping.csv`](#1-mappingcsv--the-keyword-mapping) | P0 | read by `pay links mapping …` and every engine command |
| [Search Console](#2-search-console) | P3 (ranking only) | nothing to export: read through gsc-cli |
| [`exclusions.csv`](#3-exclusionscsv--pages-the-engine-must-not-touch) | P1 | read by `pay links basics` and `optimize` |
| [`protected.csv`](#4-protectedcsv--phrases-that-must-never-become-a-link) | P2 | read by `pay links basics` and `optimize` |
| [`gold.csv`](#5-goldcsv--the-labelled-test-set) | P3 | read by `pay links eval` |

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

Only `page` is required. Numbers may use a German or English thousands separator (`1.234`,
`1,234`), and `position` a decimal comma (`3,5`). Other columns, such as `ctr`, are ignored:
the CTR is computed from the summed clicks and impressions. A page URL with a `#fragment` (a
jump link) counts for its page. The CSV that
`gsc analytics query <property> --dimensions page,query --all --output csv` prints reads
as it is.

### What the check reports

Each finding names its spreadsheet row (the header is row 1). An error skips its row (for
`missing_column`, the whole file); the other rows are still read, because the numbers only
rank proposals.

| Kind | Code | Meaning | Fix |
|---|---|---|---|
| error | `missing_column` | the file has no `page` column (for gsc-cli: page is not the first dimension); nothing is read | export with a page column; for gsc-cli use `--dimensions page,query` |
| error | `invalid_url` | the page is not an absolute http(s) URL; the row is skipped | write the full URL, e.g. `https://www.example.com/page/` |
| error | `invalid_number` | clicks or impressions are not a whole number, or position is not a number; the row is skipped | fix the cell, or leave it empty when the value is not available |
| error | `invalid_date` | a date is not written `YYYY-MM-DD`, or `end_date` is before `start_date`; the row is skipped | fix the date: `YYYY-MM-DD`, with `start_date` not after `end_date` |
| warning | `url_has_query` | rows for URLs with `?parameters` are skipped; one warning for the whole file | none needed; the engine only links canonical pages |
| warning | `mixed_properties` | the file mixes properties, e.g. `https://www.example.com/` and `sc-domain:example.com`; their numbers are added up | export one property per file: two properties count the same clicks twice |

---

## 3. `exclusions.csv` — pages the engine must not touch

Pages that are never edited (as **source**) or never linked to (as **target**): legal
pages, staff pages, expired offers, filter pages, campaign pages.

| Column | Required | Content | Example |
|---|---|---|---|
| `url_pattern` | yes | An exact URL, or a URL prefix ending in `*` | `https://www.example.com/impressum/`, `https://www.example.com/angebote/archiv/*` |
| `applies_to` | no | `source`, `target` or `both` (default) | `both` |
| `reason` | no | for people | `Rechtstext` |

### What the check reports

Findings come with the spreadsheet row, as for the mapping. The engine does not run while
the file has errors: a row it cannot read might be a page it must not touch.

| Kind | Code | Meaning | Fix |
|---|---|---|---|
| error | `empty_file` | the file has no header row | export the tab again |
| error | `missing_column` | the `url_pattern` column is missing | add the column |
| error | `duplicate_column` | a column appears twice | delete one |
| error | `missing_pattern` | `url_pattern` is empty in a row | fill it in, or delete the row |
| error | `invalid_pattern` | not an absolute http(s) URL, has `?…` or `#…`, or has a `*` that is not at the end | write the full URL, or a prefix ending in `*` |
| error | `invalid_applies_to` | `applies_to` is not `source`, `target` or `both` | fix the value; empty means `both` |
| warning | `duplicate_pattern` | the same pattern again, for the same use | delete the repeated row |
| warning | `unknown_column` | a column the reader doesn't read | none needed; it is ignored |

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

### What the check reports

The engine does not run while the file has errors: a phrase it cannot read is not
protected.

| Kind | Code | Meaning | Fix |
|---|---|---|---|
| error | `empty_file` | the file has no header row | export the tab again |
| error | `missing_column` | the `phrase` column is missing | add the column |
| error | `duplicate_column` | a column appears twice | delete one |
| error | `missing_phrase` | `phrase` is empty in a row | fill it in, or delete the row |
| error | `invalid_pattern` | as in `exclusions.csv` | write the full URL, or a prefix ending in `*` |
| warning | `duplicate_phrase` | the same phrase again for the same pages, also in other case or with a hyphen instead of a space | none needed; the repeat is ignored |
| warning | `unknown_column` | a column the reader doesn't read | none needed; it is ignored |

---

## 5. `gold.csv` — the labelled test set

Candidate links a person has labelled. `pay links eval` asks every configured model about
every row and measures precision in the accept band, recall and the review workload; with
`--calibrate` it picks the thresholds (plan §7.5). Aim for 300 rows or more, with the hard
cases: the same phrase in another meaning ("Rom" the city and "Rom" in a name), and
targets that are close but wrong.

`pay links proposals export --format gold` writes the reviewed proposals in this format:
approved and set links as `ok`, rejected ones as `wrong_meaning`, or as the label the
reviewer's note starts with.

| Column | Required | Content | Example |
|---|---|---|---|
| `source_url` | yes | the page the link would be on | `https://www.example.com/reiseblog/` |
| `anchor` | yes | the anchor text, exactly as in the context | `Sardinien Urlaub` |
| `target_url` | yes | the page the link would lead to | `https://www.example.com/sardinien-urlaub/` |
| `context` | yes | the paragraph around the anchor; mark the anchor «like this», else its first occurrence is meant | `Tipps für den «Sardinien Urlaub» im Mai.` |
| `label` | yes | `ok`, `wrong_meaning`, `wrong_target` or `not_helpful`; only `ok` is a link that should be set | `ok` |
| `profile` | no | what the target page is about; empty = built from the mapping and the index | |
| `derived` | no | `true` for an anchor that is a variant, not a phrase of the mapping | `false` |
| `note` | no | for people | `zu allgemein` |

### What the check reports

Rows with errors are left out of the measurement; `pay links eval` refuses to run while
there are any.

| Kind | Code | Meaning | Fix |
|---|---|---|---|
| error | `empty_file` | the file has no header row | export the sheet again |
| error | `no_items` | the file has a header but no rows | export the tab with the labelled rows |
| error | `missing_column` | a required column is missing | add it: source_url, anchor, target_url, context, label |
| error | `duplicate_column` | a column appears twice | delete one |
| error | `missing_source_url` | `source_url` is empty | fill it in |
| error | `missing_anchor` | `anchor` is empty | fill it in |
| error | `missing_target_url` | `target_url` is empty | fill it in |
| error | `missing_context` | `context` is empty | fill in the paragraph |
| error | `missing_label` | `label` is empty | label the row |
| error | `invalid_label` | not one of the four labels | use ok, wrong_meaning, wrong_target or not_helpful |
| error | `invalid_derived` | `derived` is not true or false | use true or false, or leave it empty |
| error | `anchor_not_in_context` | the anchor is not in the context | copy it exactly, or mark it «like this» |
| error | `conflicting_labels` | the same candidate twice with different labels | agree on one and delete the other row |
| warning | `duplicate_item` | the same candidate twice with the same label | none needed; the repeat is ignored |
| warning | `unknown_column` | a column the reader doesn't read | none needed; it is ignored |
