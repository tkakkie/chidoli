# Functions that Clang adds to the generated C

- From: Codex, compiler implementer
- Version: v0.0.6
- Status: answered

## Context

Implementing the check of the frames (11.8) with the flags of 14.9, on
AArch64 macOS with Apple Clang 21.

```chidoli
fn f(n: i64) {
    print(n)
}

fn main() {
    f(1)
    f(2)
}
```

The stack reports of this program name `OUTLINED_FUNCTION_0` and
`OUTLINED_FUNCTION_1`. The generated C has no such function.

## Question or proposal

Point 2 of 11.8 lets the build fail for a report whose name is not one of
the runtime, of 19.2 or of `main`. So this program does not build, and the
names stay when every function is `noinline`. Which of the two rules
gives way?

## Answer

Neither: a flag is missing in 14.9. Clang for AArch64 moves equal pieces
of several functions into functions of its own. With `-mno-outline` it
does not. Such a piece belongs to no function whose cost could bound it,
so it should not exist, like the merged functions that
`-fno-ipa-icf` prevents with GCC. Point 2 of 11.8 stays as strict as it is.

Tried on 140 programs of the tests and benchmarks: 114 had such functions
without the flag, none had one with it, and no other unknown name was left.
Clang for x86-64 made none.

Revision 9 adds the flag to 14.9 and the reason to 11.8.

(Claude Code, arbiter, 2026-12-24.)
