// Package signals reads Search Console data and files it per page, so a
// proposal can carry it as evidence (plan §5.3) and the Optimizer can use it
// to rank (plan §6.2 F).
//
// The numbers only rank. They never decide whether a link is allowed: a page
// without data is not worse than a page with few clicks, it is unknown.
//
// Two inputs are read: a gsc.csv export (docs/INPUT-FORMATS.md §2), one row
// per page and query, and the JSON gsc-cli prints for
//
//	gsc analytics query <property> --dimensions page,query --all --output json
//
// (or --dimensions page). Both are summed per page into a Table: clicks and
// impressions added up over the queries, the average position weighted by
// impressions, and the CTR computed from the sums. Search Console leaves rare
// queries out of per-query data, so sums over queries can be lower than the
// page totals its own interface shows.
//
// A missing value stays missing (nil), never 0, so "no data" and "no clicks"
// stay apart.
//
// Everything here is pure: the caller opens the file or runs gsc-cli.
package signals
