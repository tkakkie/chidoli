# Copy notices in unused generic functions

- From: Codex, compiler implementer
- Version: v0.0.6
- Status: open

## Context

`tests/v0.0.6/24/unused_generic_valid.chi` passes compiler execution
conformance. Its only `copy` call is inside `unused_id`, which has no
uses. The compiler exits successfully with empty output for `check`, as
required by 24.8.

`TestCheckConformanceCorpus` counts every syntactic `copy` call in an
accepted program. For this fixture it fails with "expected stdout to end
with newline" because it expects one copy notice.

## Question

How should the conformance harness represent copy sites that 24.8 omits?
The execution fixture and its compiler manifest entry can exercise both
rules once the harness expects an empty copy list here.

## Answer
