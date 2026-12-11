// Package draft is the Optimizer's text work (plan §6.2 D and E): the prompts
// that ask a model for anchor paraphrases and for the smallest possible edit
// to a paragraph, the parsers that read the answers, and the code checks every
// drafted edit must pass before a person sees it.
//
// The model writes; code decides. A paraphrase only says what to look for:
// the matcher must still find it word for word in the text, so the drafter
// never chooses where a link goes. A priority-2 edit is kept only when Check
// finds that it is a single insertion into the untouched paragraph, carries
// the anchor exactly once, stays short, does not copy a sentence the engine
// wrote elsewhere, and is in the page's language. Pick then takes the best of
// the candidates that pass.
//
// Everything here is pure: no I/O, no clock, no environment. The one outside
// call, embedding similarity, is a function the caller passes in.
package draft
