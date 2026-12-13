# chidoli

chidoli is an experimental programming language for **reproducible real-time
processing**: systems that run on a fixed tick or once per input, keep their
state in memory, and gain value from producing the same result for the same
input. Games and simulations are the first targets.

> **Status:** design phase. Nothing runs yet. Everything here may change.

## What it aims for

- **Memory safety without lifetime annotations and without a GC.** Borrows are
  argument modes (`ref`, `mut`) that end with the call. Temporary data lives in
  arenas. Long-lived relationships are generational handles into pools.
- **Determinism.** No undefined behavior, fixed evaluation order, defined
  integer overflow (it stops the program), restricted floating-point
  optimizations, no global mutable state.
- **Whole-state snapshots.** Data contains no pointers, only values and
  handles, so state can be copied, saved and restored as bytes.
- **Stable frame times.** No GC, fixed capacities, no reallocation while
  running.
- **One way to write it.** No synonyms in the syntax, enforced naming, and
  error messages that say how to fix the code.

The compiler is written in Go and emits C, which is built with Clang.

```text
struct Particle {
    x: f32
    y: f32
    vx: f32
    vy: f32
}

fn main() {
    var particles: [1000]Particle = zeroed()
    let dt: f32 = 0.016

    for i in 0..particles.len {
        particles[i].x += particles[i].vx * dt
        particles[i].y += particles[i].vy * dt
    }

    print(particles[0].x)
}
```

(Pseudocode. Keywords are not final until the v0.0.1 specification.)

## An AI-built language

This project is also an experiment: **how far can AI coding agents take a
language implementation with minimal human involvement?**

- Specifications are written by Claude Code.
- Conformance tests and a reference interpreter are written by Antigravity.
- The compiler is written by Codex.
- Pass/fail is decided by tests and CI, not by any AI.
- A human only fixes the syntax, accepts each version as complete, and
  approves or rejects changes to recorded decisions. Every human
  intervention is logged in [`log/interventions.md`](log/interventions.md).

See [`docs/workflow.md`](docs/workflow.md) for how this works.

## Documents

- [Design overview](docs/design/overview.md) — goals and rationale
- [Safety model](docs/design/safety.md)
- [Errors, handles and data layout](docs/design/runtime.md)
- [Syntax and style](docs/design/syntax.md)
- [Roadmap and verification plan](docs/design/roadmap.md)
- [Decisions](docs/decisions.md) — the fixed design decisions
- [Workflow](docs/workflow.md) — roles and the per-version loop

## Contributing

Issues with ideas, questions and bug reports are welcome. Pull requests from
people are not accepted, because the experiment is to see what the agents can
do on their own. See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE)
