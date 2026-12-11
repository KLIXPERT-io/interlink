// Package guard holds the fixed rules a candidate link must pass: the ILA §5
// checklist written as code (plan §6.1 step 3).
//
// Evaluate runs every per-candidate rule and returns one Check per rule, with
// a reason code from reason.go, so every skipped candidate says why it was
// skipped and the review sheet can show all reasons at once. The rules decide
// only what is allowed; whether the meaning fits is the judge's question, and
// the link budgets need the whole set of candidates, so they live in package
// plan.
//
// The package also reads the two lists the team keeps next to the mapping
// (docs/INPUT-FORMATS.md): exclusions.csv, the pages the engine must not
// touch, and protected.csv, the phrases that must never become a link. They
// are checked the way package mapping checks the mapping: every finding is a
// mapping.Issue with a spreadsheet row and a code, and Fix says what to do
// about each code.
//
// Everything here is pure: no I/O except reading the io.Reader a caller
// passes in, no clock, no environment.
package guard
