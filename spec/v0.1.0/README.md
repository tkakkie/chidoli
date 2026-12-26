# Chidoli v0.1.0 specification

Status: Draft. Nothing is implemented from it before it is frozen.

This index and the files listed below are one specification; "this document"
and "this specification" in any of them mean all of them together. A section is a file
of its own so that a task loads only the sections it needs.

The specification states rules only; reasons live in
[`docs/design/`](../../docs/design/). Rules are numbered `<section>.<n>` and
tests refer to them by number. Each rule that can be violated names the error
code a conforming compiler reports. This draft starts with the rules and
numbers of [v0.0.7](../v0.0.7/README.md), revision 4. Until a section is
changed for v0.1.0, it keeps that text, also where it names v0.0.7.

The new syntax is confirmed ([#925](https://github.com/tkakkie/chidoli/pull/925)).
Its design is in
[`docs/design/syntax-v0.1.0.md`](../../docs/design/syntax-v0.1.0.md);
the sections take it up one after the other.

An example without `fn main` is a fragment: its declarations or statements
stand in an otherwise valid program that declares the names it uses as
stated, so the error it names is the one reported. The file with no `main`
in 4.7 is the one exception.

Once this specification is frozen, two implementations are written
independently from it: the **compiler** (`chidoli build` / `chidoli run`) and the **reference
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
| [8. Initialization, flow and borrows](08-initialization-and-flow.md) |
| [9. Copies](09-copies.md) |
| [10. Built-in and external functions](10-built-in-functions.md) |
| [11. Run-time stops](11-run-time-stops.md) |
| [12. Programs, commands and output](12-programs-commands-and-output.md) |
| [13. Diagnostics](13-diagnostics.md) |
| [14. Translation to C](14-translation-to-c.md) |
| [15. Conformance tests](15-conformance-tests.md) |
| [16. Canonical layout](16-canonical-layout.md) |
| [17. Several errors](17-several-errors.md) |
| [18. Recording and replaying a run](18-record-and-replay.md) |
| [19. External functions in C](19-external-functions-in-c.md) |
| [20. Pools](20-pools.md) |
| [21. Structures of arrays](21-structures-of-arrays.md) |
| [22. Floating-point arithmetic and vectors](22-math.md) |
| [23. Modules](23-modules.md) |
| [24. Generic functions and types](24-generic-functions-and-types.md) |
| [25. Maps](25-maps.md) |
| [26. Resources and moves](26-resources-and-moves.md) |
| [27. C functions with pointers and resources](27-c-functions.md) |
| [28. Lanes and masks](28-lanes.md) |
| [29. Functions that take no memory](29-noalloc.md) |
| [30. Checks that are proved needless](30-proved-checks.md) |
| [31. Byte literals](31-byte-literals.md) |
| [Appendix A. Particle sample](appendix-a-particle-sample.md) |
| [Appendix B. Flocking sample](appendix-b-flocking-sample.md) |
| [Appendix C. Room sample](appendix-c-room-sample.md) |
| [Appendix D. Bodies sample](appendix-d-bodies-sample.md) |
| [Appendix E. Columns sample](appendix-e-columns-sample.md) |
| [Appendix F. Level sample](appendix-f-level-sample.md) |
| [Appendix G. Lanes sample](appendix-g-lanes-sample.md) |
| [Appendix H. Game sample: the game](appendix-h-game-sample.md) |
| [Appendix I. Game sample: the screen](appendix-i-game-sample-screen.md) |
