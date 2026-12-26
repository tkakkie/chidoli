# 15. Conformance tests

**15.1** Location: `tests/v0.1.0/<section>/<name>.chi`, where `<section>` is
the two-digit section number of the main rule tested (`06`, `08`, ...) and
`<name>` is lower case words joined by `_`.

A test of several modules is a directory `<name>` in the place of the file: its main module is `main.chi`, with the header, and the
other modules lie beside it and have no header.

**15.2** Each test is one program that begins with header comments, before
any code. Header lines count toward line numbers. Tests are written in the
canonical layout of section 16, except where the point of a test needs other
source text: layout (2.12, 3.10, 3.11), encoding and line endings (2.1),
lexical errors, and limits (12.6). The first and third examples below show
only the header.

```text
// rule: 8.1
// expect: compile-error E5001 line 6 column 5
```

```text
// rule: 6.12, 11.2
// expect: stop R0201 line 9 column 12
// stdout:
// 1
// end
fn main() {
    let a: [2]i32 = [1, 2]
    print(1)
    print(a[2])
}
```

```text
// rule: 7.6
// expect: run
// stdout:
// 0
// 1
// 2
// end
```

- `rule:` lists one or more rule numbers.
- `expect:` is one of `compile-error <code> line <n> column <c>`,
  `stop <code> line <n> column <c>`, `run`. The line and column are the
  anchor of the error (13.3) or the location of the stop (11.2). A test that expects several
  errors (section 17) has one `expect: compile-error` line for each, one after the other, in the order in which they are reported,
  and then a line `more-errors: <n>` if 17.3 asks for the last line. For a place in another module, its file stands before `line`:
  `expect: compile-error E3010 score.chi line 4 column 9`.
- `stdout:` ... `end` gives the exact expected standard output, one line per
  comment line. Each line is written after `// `; an empty output line is
  written as `//` alone. If `stdout:` is absent, standard output must be
  empty. No line of that output is `end`, ends with a space, or contains an ASCII
  control character other than a tab, because a header in the canonical layout
  cannot show it. The compiler and the interpreter each test such output in their
  own tests, the cases that 15.5 lists among it.

**15.3** Every test is built and run with `--virtual-clock`. Pass conditions:

| Expectation | Passes when |
| --- | --- |
| `compile-error` | The compiler exits 1, and standard error without its `help:` lines has exactly one line for each expected error, in order, that starts with `error[<code>] <path>:<line>:<column>:`, and then exactly the line of 17.3 if the test expects it |
| `stop` | Building succeeds, the program exits 101, the first line of standard error starts with `stop[<code>] <path>:<line>:<column>:`, and standard output matches |
| `run` | Building succeeds, the program exits 0, standard error is empty, and standard output matches |

`stop` and `run` tests are also run on the reference interpreter with the same
pass conditions. `compile-error` tests are not run on the interpreter. External functions change how
a `stop` or `run` test is compared, not whether it is. The external functions that such a program declares are all functions of the C library, and each one that it calls returns. The compiler builds and runs it as above, and once more with
`--record` too, with the same pass conditions.

- The compiler and the interpreter each run it with `--replay` of this record, without `--virtual-clock`, with the same pass conditions.
- If the record has no `call` line, the run called no external function, and the interpreter also runs the test as every other.
- If it has one, both also replay the record cut off before its first `call` line, and must stop with R0601 at that call with the same standard output. The interpreter without `--replay` must
  exit with code 2 with exactly this standard output.

**15.4** A `compile-error` test contains exactly one error, except a test
of how 13.3 chooses (by anchor, by code at a shared anchor, or by phase) or of section 17:
it may contain several errors. In every `compile-error` test, with one
error or several, the rules allow only the expected codes and anchors, so
no declaration has two errors in phase 4 or 5 when that is the earliest phase in which it has an
error. `a[0] += 1` after `var a: [2]i32` is such a test (E5001). Coverage
required here or in 15.5 that depends on an unsettled code or anchor is
added once a revision settles it. Every rule that
has an error or stop code has at least one test that triggers it and one that
is accepted ("success" tests catch rules that are too strict).

**15.5** Required coverage, in addition to 15.4:

- Maximum, minimum and neighboring values of every integer type, for every
  operator, conversion and `wrapping_*`, `checked_*` and `saturating_*` function.
- Shifts of signed and unsigned values, with amounts `0`, `width - 1`,
  `width` and larger.
- NaN, infinities, negative zero and subnormals in arithmetic, comparison,
  printing and conversion; float-to-integer conversion just inside and just
  outside every integer type's range.
- Deferred initialization through branches and loops; compound assignment to
  uninitialized variables and to `let`.
- Copy rules with parentheses, nested arrays and structs, and non-place
  values.
- Forward references and cycles of global constants; the difference between
  compile-time evaluation (6.9) and run-time evaluation.
- `mut` and `ref` arguments of every kind of place and type; arrays, lists and
  literals passed as slices; overlapping and disjoint paths (8.7) in every position of a
  statement; E5001 for a `ref` and a `mut` argument without a value, whole, as a
  field or element, and as an array passed as a slice.
- Views that would leave their arena: as a result, in a variable outside its
  block, in a struct, an array, a list or an array literal without a written type.
- Requests that fill an arena exactly or by one byte too much, with every
  alignment, with counts of 0, -1 and the maximum of `i64`; a full list; the
  arena budget, also after arenas close by `break`, `continue` and `return`.
- `copy_string` and `is_utf8` with the first and last sequence of every row of 5.12,
  and with overlong forms, surrogates, values above 10FFFF, cut-off sequences and lone
  continuation bytes; no bytes at all. `print` of strings with line feeds, zero bytes and
  no bytes. Later changes to the bytes a string was copied from.
- Zero-length arrays; negative indices; `u64` indices at the type's maximum.
- Pools (10.10, 20): which free slot `insert` takes, stale handles and handles of
  another pool, the row moved by `remove` and the moved element's old handle, the
  alignment of the slot table and the rows, literals of pool structs, nested
  loops over rows (8.8), recursive types that hold handles, and R0501, R0503, R0506
  and R0507.
- Deep recursion stopping with R0401 at the same call on both
  implementations; large parameters, results, locals and temporaries; E4019.
- Evaluation order of expressions whose operands print or stop.
- `clock_ns()` under the virtual clock.
- Invalid UTF-8, CRLF and lone CR, files without a final newline, inputs at
  and just over each limit of 12.6 and 5.6, deeply nested syntax.
- Layout: each of the five cases of 3.10 and the three cases of 3.11 (including a multi-line empty list), empty
  blocks in every accepted form, `} else if`, multi-line argument lists,
  parameter lists, struct literals, array literals and the values in the parentheses of a case with and without the
  final `,`, comments at the end of lines that do and do not end a
  statement, and comment-only lines between `}` and `else` (E2003).
- Every trigger in 13.5: the syntax that agents bring from other languages
  must fail with the listed code.
- Naming: E3003 and E3004 for every kind of name in 4.1, including loop
  variables and fields, and a field named like a predeclared name (accepted if it is
  snake_case, such as `copy`; `Arena` is E3003).
- Expression statements (E2008), and `if` and `match` in expression position (E2009).
- Literal typing against other checks, each at its anchor: `a[1.0]` is E4001
  at `1.0`; indexing with a variable of a float type is E4006 at `[`;
  `a[true]` is E4006 at `[`; `x << 1.0` is E4001 at `1.0`.
- A missing final `,` in each kind of multi-line list (arguments,
  parameters, array literal, struct literal, case value) is E2007 at the closing bracket.
- `Option` and `Result` in a type without their brackets are E2001, and as the
  name of a declaration E3002.

- Unions, `Option` and `Result`: every case made, matched, copied, passed, returned, stored in arrays, lists, structs and other payloads, with payloads of
  every size and alignment, and none; `zeroed()` of each; values of every context of 5.16; explicit copies (5.7) at `match`, `?`, `Some` and `ok_or`.
- `match`: arms in any order, each error of 7.10, `let`s assigned and values returned in arms, `break` and `continue` in an arm inside a loop.
- `?` and `defer`: every way out of nested blocks, loops, arms and arenas, with zero, one and several registered calls in each, and their order seen by what they
  print; `?` inside arguments, conditions and indices; a stop in a registered call and before one; what a registered call reads after it has changed.
- Distinct types of every base type with every operator, conversion and `print`, and mixed with each other and with the base type.
- `checked_*` and `saturating_*` at, just inside and just outside every limit of every integer type, zero divisors and -1 included.
- External functions of the C library with different types, and the errors of 4.8.
- Several errors (section 17): each way in which a name becomes doubtful, with a use in another declaration that
  gives no error and an independent error next to it that is reported; 20 and 21 errors; errors of phases 4, 5
  and 6 in one program.
- Structures of arrays (21): column arrays and column slices of structs with one field and with many, fields of every
  size and alignment, and fields that are structs, vectors, unions and arrays; vectors as element types; length 0; element
  types that are E4020 (not a struct, a pool struct) and column arrays that are E4012 at the `[` (too large, too deep). Writes
  to `ps[i].f` seen not to change another column; `ps[i] = ps[i]`, `ps[i] = copy(ps[j])` and the other forms of 21.3, with a
  stop at the index before any write. E5012 for every way of naming an element as a `ref` or `mut` argument that 3.14 lets
  stand (parentheses for `ref`), next to the field borrows that are accepted and an element that is not in a place (21.4);
  8.7 between two columns and within one; each escape of 21.4 (E4020, E4022, E5003, E6003); every argument of 21.5,
  accepted and rejected, with its code; `alloc_zeroed` and `alloc_filled` that fill an arena exactly or by one byte too
  much, at every alignment, with counts of 0 (also in a full arena), -1 and the maximum of `i64`, and an allocation of more than
  16 MiB, which 5.6 does not limit (21.6), next to the column array of that size, which is E4012.
- Columns as arguments (21.10): of column arrays and column slices, for fields of every kind of type, for `ref` and `mut`, to functions, generic functions, built-ins
  and C, inside structs and nested column arrays, of length 0; what is written through one column seen in `ps[i].f` and in no other column; 8.7 against
  every place that overlaps and one of each kind that does not; every use that is E4005, E4001, E4021, E5001 or E5003; a field `len`, also after `mut` (E5008); a column in a constant expression (E7002).
- The mark `@noalloc` (29): each of the things that take memory, directly, over one and over several calls, through other modules, generic functions, circles, `defer`, conditions, literals
  and arguments; the walk that ends at a mark; marked and unmarked external functions; several errors in one function and in several; everything that 29.2 allows; and that a program gives the same
  output, and without `--record` and `--replay` the same C, if empty lines take the place of all its marks.
- Byte literals (31): each byte that has one, by its value; each escape; each E1009, and its place among other lexical errors; `;`, `//`, `/*`, `"`, brackets and `&` inside of one, and a `'` in
  a string and in a comment; a line that ends with one; each context of 6.2 with one, also beside a number and where another type is expected; global constants, array lengths, generic functions,
  distinct types, and the ranges of 30.
- Checks that are left out (30): each row of 30.1 and each line of 30.2 at the two values next to its limit, in every integer type, with the smallest and the largest value of the type; ranges
  through names, loops, `select` and conversions; and each expression that has only the range of its type.
- Floating point (22.1), for `f32` and for `f64`, at run time and, where 6.9 allows the operation, in constant expressions:
  ties where an operation, conversion or literal can have them; `sqrt` at run time, and E7002 for it in a constant
  expression; `a * b + c` and regrouped sums giving the results of rounding each step; `x / s` where it differs from
  `x * (1.0 / s)`, for scalars of both types and for vectors, whose divisor is an `f32`; `x + 0.0`, `x * 0.0` and `x - x`; the sign of zero of every operation,
  conversion and folded literal; results just at and just above the largest finite value; subnormal operands and results;
  NaN and infinities in every operator and comparison.
- Vectors (22.2 to 22.6): every operator for each vector type, the scalar on either side, compound assignments, whose place is
  read once; every rejected operator and typing case of 22.3 and 22.4 at its anchor; `dot`, `cross`, and `sqrt` of `0.0`,
  `-0.0`, an infinity, a subnormal and a negative number, and each error of 22.5 (arguments of other types, a distinct type,
  a wrong count, an unused result, a call in a constant expression); swizzles of every length with repeated letters, as
  targets and `mut` arguments (E5008), as `ref` arguments, beside a `mut` argument (8.7), before the vector has a value
  (E5001), with a name that is no swizzle and on a struct of the program (E4005), in a constant expression (E7002), and
  on a receiver whose evaluation prints, seen once.
- Lanes and masks (28), for both widths: every operator, `op=` and built-in, with a different number in each lane of an operand, and with masks that show the order of the lanes; NaN, infinities, signed zeros and
  subnormals in single lanes, next to the same computation on single `f32`; every rejected operator and typing case at its anchor; both forms of `select`,
  also nested, with a `bool` that comes from `zeroed()`; loads and stores of every index near both ends, with every integer type, on slices shorter than a
  load, empty, of arrays, lists, rows and columns, at addresses that are no multiple of 16, and in the compiler's own tests, a store that stops seen to have written nothing; lanes and
  masks in every position of a value type, copied and passed, and in unions, `Option` and columns of a `soa`; each index of a lane, and
  E5008 for each way of changing one; constant expressions; the lines of `--checks`.
- `check --layout` (12.11): structs, also with padding inside a field's struct, unions with and without payloads, column
  arrays of length 0 and more, one column array type written twice, `soa [N]Vec2` in a program that declares no struct, a struct that holds pools, the lines next to those of
  `--checks` and of copies, and a program that declares no struct and no union and names no column array type, which has none of
  these lines.

- Modules (23): each rule from the main module and from another one; a module reached by two ways, in chains, and alone in having an
  error; the order of 23.3 in diagnostics, in the lists of `check` and in limits; the same name in two modules, private and visible, for
  every kind of declaration; pairs in every position of the grammar (types, calls, literals, cases, patterns, constants, array
  lengths, `defer`, targets and `mut` arguments); each kind of type in each place of 23.6; circles of one, two and more modules;
  a stop in another module; a record of a program of several files, after a change to each; the outputs of 23.14 that are refused.
- Resources (26), the accepted programs in the tests of 15.7 with a C file of `--link` that counts what is open: each position of `move` and each place without it; each kind of owner; every way out of a block, with and
  without `defer`, through several blocks; states that meet after `if`, `else if`, `match` and every kind of `for`; a `defer` in an inner block for an owner outside it; several
  resources in one statement; `Option` and `Result` of a resource through functions and modules.
- C functions (27), in the tests of 15.7 and 15.8, with C files of `--link` that give back what they got: each type and mode, slices and strings of length 0, structs with padding, nested structs and arrays,
  every bit pattern of a small type written by C; records with every form of 27.4 and each part of them wrong; the header, also compiled together with the C file.
  Arrays (14.16) in structs, arrays, slices, lists, pools, maps, columns and payloads, copied each way, also onto themselves, and passed from each of these places; with length 0 too. Structs, fields and resources named like keywords, functions,
  types and macros of C, of its headers and of the system, such as `errno`, `st_mtime`, `NULL` and `FILE`, and a struct of a module `chdu`. Parameters `atomic: ref str` and `atomic_len` together. The C files that include the header, compiled at `-O0`, `-O2` and `-O3` by both compilers. That a C compiler
  itself finds the types of both sides compatible: it compiles the header and, after it in the same file, the C of `--emit-c` with each `chdx_f` named `f`, as C23, which allows a type to be defined twice only if both are the same. The names `f` are here ones that C can declare and that this C does not use otherwise.
  So are the programs of Appendix F, of Appendices H and I together and of the quick reference tested with their C files, and every other C file that comes with a program of this specification.
- Maps (25): each key type with its smallest and largest values, and handles that differ in one part; many keys, removed and put again; the order of
  the rows after each way to change it; a full map with a new and with a known key; a capacity of 0; arenas that fit exactly and by one byte not, with each alignment;
  the forms of `keys` and `values`; loops that hold the rows.
- Generic declarations (24): every kind of use of a value whose type is a type parameter, with its error; the same body for types
  with and without arrays; each step of 24.4 with several arguments, open and not, in each order; literals and cases with and without an
  expected type; uses through several modules; limits that only one use exceeds; chains that grow (24.7) through functions, through types, and through functions whose growing arguments have generic types; the
  lists of `check` with no use, one and several.

For 15.7, `fmt` runs on each file of such a test by itself, and only an error of phases 1 to 3 that this file has alone is expected:
neither one in another module nor one of the totals and limits of 23.3.

**15.6** Beyond the conformance suite, the compiler is fuzzed with Go's native
fuzzing on random and mutated source files, checking 12.3: it always exits 0,
1 or 2, never 3, never crashes and never exceeds the limits of 12.6.

**15.7** The commands are tested with the same programs. `chidoli check` gives, for a
`compile-error` test, the lines that 15.3 expects and exit code 1, and for a
`stop` or `run` test exit code 0. What `check` lists is tested with several copies on
one line, in global constants and in functions that are never called, of
different sizes, and with none, and with `--checks` (12.10) with each check that is left out, next to one that just is not. The list is
compared with the stops in the C of `--emit-c`, for a generic function with each of its uses and, without any, with none (24.8), and random programs run the same with the checks of 30 left out and with all of them. A second
build (12.9) is tested to give the same as one with `--no-cache`. Without a change it is seen to use the stored result, also with another build at
the same time; after a change to each thing that a result depends on, and after damage to the stored result, it is seen not to. Times of builds and programs are measured with `--no-cache`,
except to measure the reuse itself. `chidoli fmt --check` gives, for every test whose expected error is of phases 1
to 3 of 13.3, that error and exit code 1, whatever its layout, and for every
other test written in the canonical layout (15.2) exit code 0. What `fmt` writes is tested with
pairs of files in `tests/v0.1.0/16/`: formatting `<name>.in` gives
`<name>.out`, and formatting that changes nothing. These files are copied to a name that
ends in `.chi` first.

The compiler's own tests cover what these programs cannot, above all the calls of C functions (10.9, 19), which no comparison with the interpreter sees. External functions in C files of the
tests check every argument that they get and return values that the program checks, at the limits of each type, with Clang, with GCC and with `--sanitize`: every type as a parameter and as a
result, mixed types in one call, no parameters and 127, no result, and names that the runtime uses itself; a missing one, called and not called; each end of a `--link` file; and every
usage error and C compiler failure of section 12, with exit code 2.

**15.8** Recording and replaying (section 18) is tested with functions of the C library. For an argument or a result that no single function of the C library can take or give on all
platforms of 1.3 within the guarantees of 10.9, the tests use a function in a C file of their own, given with `--link`. The compiler makes the record; the compiler and
the interpreter replay it, without the `--virtual-clock` of 15.3. The run and both replays agree, for a normal end and for a stop; and NaN, negative zero and the limits of every type come back unchanged,
each as an argument and as a result.

Records that do not fit are made by changing one that the compiler wrote, and are compared as strictly, on the compiler and the interpreter: no line left at a call; lines left at the end of `main`; another kind of line, another name, another argument, another number
of arguments, a result of another type, missing or not wanted; an incomplete last line; and a stop of the program with lines left,
which stays the stop that is reported. For each, the test states the standard output, exit code, stop code and place that 11.2 and 18.4 ask for, and both must give exactly these. A record that 18.4 refuses gives exit code 2 and no standard
output on both. A function that ends the process is tested on its own: the record ends in an incomplete line, and both replays stop with R0601 at that call.
