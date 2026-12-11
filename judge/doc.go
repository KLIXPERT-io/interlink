// Package judge runs the model cascade that decides whether a phrase fits
// its target in context (plan §7.4).
//
// The matcher has already found the phrase and the guard has already passed
// it; the judge answers only the one question rules cannot: does the
// meaning fit? Two models answer it, cheapest first:
//
//  1. The reranker scores the context (the paragraph and its neighbours,
//     with the anchor marked «like this») against the target's profile.
//     A score of at least Hi accepts, at most Lo rejects.
//  2. Only for the scores in between, the decider answers yes/no questions
//     about the same context and profile. The probability of the weakest
//     answer decides: at least Dec accepts, at most Lo rejects, anything
//     else goes to review.
//
// Either model can be missing: with neither, every candidate is unjudged;
// with only the reranker, the in-between band is reviewed; with only the
// decider, it decides every candidate. A model that declines to answer
// sends its candidate to review, never to accept or reject.
//
// Candidates the matcher derived through the word-order rule (plan §6.1)
// carry more risk, so they must clear Hi and Dec raised by DerivedMargin.
//
// Answers are cached under a key that includes the model id, so a rerun
// over unchanged paragraphs calls no model, and a model upgrade starts
// afresh.
package judge
