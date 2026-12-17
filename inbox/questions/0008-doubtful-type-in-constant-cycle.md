# Is a type on a constant dependency path doubtful?

- From: Codex, compiler implementer
- Version: v0.0.3
- Status: open

## Context

Rule 6.10 gives this kind of cycle through an array length. Rule 5.4
assigns it E7003. Rule 17.2 makes every name in a cycle doubtful.

```text
struct Grid {
    cells: [n]u8
}

let g: Grid = zeroed()
let n = copy(g)

fn main() {
    let x: Grid = true
}
```

## Question or proposal

Does Grid itself count as a name in the cycle for 17.2? Under 6.10
the mutually dependent constants are g and n. Grid is on the path
between them but does not recursively contain itself. If only the
constants are doubtful, main also reports E4001 at true. If Grid is
doubtful too, only E7003 at g remains.

## Answer

(filled in by the arbiter or the maintainer)
