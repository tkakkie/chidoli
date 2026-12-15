# chidoli v0.0.2 specification

Status: Draft. Nothing is implemented from it before it is frozen.

This index and the files listed below are one specification; "this document"
and "this specification" in any of them mean all of them together. A section is a file
of its own so that a task loads only the sections it needs.

The specification states rules only; reasons live in
[`docs/design/`](../../docs/design/). Rules are numbered `<section>.<n>` and
tests refer to them by number. Each rule that can be violated names the error
code a conforming compiler reports. This draft starts with the rules and
numbers of [v0.0.1](../v0.0.1.md), revision 17: until a section is changed for
v0.0.2, its text is the one of v0.0.1 and names that version. Changed so far:
sections 1 to 3; argument modes, arenas, slices and lists in sections 4 to 11, and
their translation to C in section 14;
and what sections 12 and 13 say about the tokens and errors of these. Still to
come: the exclusivity of `mut` arguments and the initialization of what is
passed (section 8), strings with their translation to C, the commands and the
layout of the new forms (section 16).

The syntax is confirmed (decision D27 in [`docs/decisions.md`](../../docs/decisions.md)); its forms are in
[`docs/design/syntax-v0.0.2.md`](../../docs/design/syntax-v0.0.2.md).

An example without `fn main` is a fragment: its declarations or statements
stand in an otherwise valid program that declares the names it uses as
stated, so the error it names is the one reported. The file with no `main`
in 4.7 is the one exception.

There are two implementations, written independently from this specification:
the **compiler** (`chidoli build` / `chidoli run`) and the **reference
interpreter**. Section 12.5 states what
each must do and where they must agree.

| Section |
| --- |
| [1. Scope](01-scope.md) |
| [2. Source text and tokens](02-source-text-and-tokens.md) |
| [3. Grammar](03-grammar.md) |
| [4. Names and scopes](04-names-and-scopes.md) |
| [5. Types](05-types.md) |
| [6. Expressions](06-expressions.md) |
| [7. Statements](07-statements.md) |
| [8. Initialization and flow](08-initialization-and-flow.md) |
| [9. Copies](09-copies.md) |
| [10. Built-in functions](10-built-in-functions.md) |
| [11. Run-time stops](11-run-time-stops.md) |
| [12. Programs, commands and output](12-programs-commands-and-output.md) |
| [13. Diagnostics](13-diagnostics.md) |
| [14. Translation to C](14-translation-to-c.md) |
| [15. Conformance tests](15-conformance-tests.md) |
| [16. Canonical layout](16-canonical-layout.md) |
| [Appendix A. Particle sample](appendix-a-particle-sample.md) |
