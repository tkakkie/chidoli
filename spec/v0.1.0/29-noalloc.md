# 29. Functions that take no memory

**29.1** The mark. `@noalloc` stands on a line of its own before `fn`, `pub fn`, `extern` or `pub extern`, and begins that top-level declaration; in 3.23, `pub` stands after it. It is one token: the bytes `@noalloc`,
not followed by one of `A`-`Z`, `a`-`z`, `0`-`9` and `_`. Any other `@` outside a comment, a string literal and a byte literal is E1003 (2.10), so `@ noalloc` and `@noallocs` are too, and `print('@')` is accepted. `noalloc` alone is an ordinary name.

The line ends after the mark (2.12), and only a comment may follow it there. Blank lines and lines with only a comment may stand between the mark and the `pub`, `fn` or `extern`; 16.2 removes blank lines directly after the mark.
A mark anywhere else, a second mark before the same declaration, and a mark with another token after it on its line do not match the grammar: E2001, or the more specific code of 3.10, 3.11, 3.14 or 26.2 where one applies,
such as E2006 for a mark after the `}` of a function on the same line and E2010 for a `ref` after the mark. A mark at the end of the file is E2001 there (3.1), and an operator on the line after the mark is E2001, since it starts no declaration.

Accepted: `main` below, and a marked `main`. Rejected (E2001): `@noalloc fn f() {}` at `fn`, `@noalloc` twice at the second one, and `@noalloc` on the line before `struct Dot {` at `struct`.

```text
@noalloc
fn half(n: i64) -> i64 {
    return n / 2
}

fn main() {
    print(half(8))
}
```

**29.2** What takes memory. In the body of a function, these are the **sources** of memory:

- an `arena` statement;
- a call of `alloc_zeroed`, `alloc_filled`, `alloc_list`, `alloc_pool`, `alloc_map` or `copy_string`;
- a call of an external function whose declaration has no mark.

A function **reaches** a source if its body has one, or has a call of a function without a mark that reaches one. Every call that is written in the body counts, in whatever expression or statement it stands, the call of a `defer` included,
and whether or not it can ever run. Each call names one declaration, in its module (23); a generic function is one declaration, whatever its uses are. For functions that call each other in a circle, this is the smallest set for which the sentence holds, so a circle reaches a source only if a function in it has one, or calls one outside the circle that reaches one.

Everything else is allowed: so are `append`, `insert`, `put`, `set`, `remove` and `clear`, which work in memory that is there already; `print`; a call that can stop (11); recursion; and an `Arena` as a parameter that is only passed on
to functions that reach no source.

**29.3** The check. In a function with a mark, each of these is error **E5018**:

- a source in its body, at the word `arena` or at the name of the function in the call;
- a call of a function without a mark that reaches a source, at the name of the function in the call.

A call of a function with a mark has no error here, whatever that one does: it is checked by itself. So one source gives an error in the nearest marked functions only. E5018 is an error of phase 6 (13.3), also in a generic function that has no uses,
and belongs to the marked function; section 17 holds for it. The mark is not required anywhere, and a function without one has no error here.

Accepted:

```text
@noalloc
fn fill(xs: mut List[i64], n: i64) {
    for i in 0..n {
        append(mut xs, twice(i))
    }
}

fn twice(n: i64) -> i64 {
    return n * 2
}

fn main() {
    arena storage(256) {
        var xs: List[i64] = alloc_list(mut storage, 4)
        fill(mut xs, 4)
        print(xs[3])
    }
}
```

It prints `6`. Rejected (E5018, at `spawn`, and nothing else):

```text
@noalloc
fn update(a: mut Arena) {
    spawn(mut a)
}

fn spawn(a: mut Arena) {
    grow(mut a)
}

fn grow(a: mut Arena) {
    let xs: List[i64] = alloc_list(mut a, 4)
    print(xs.len)
}

fn main() {
    arena storage(256) {
        update(mut storage)
    }
}
```

With a mark on `grow` too, `update` has no error, and the error is in `grow`, at `alloc_list`. In a marked function with the body `if false { arena a(64) {} }`, written on lines as 3.10 asks, it is at `arena`.

**29.4** External functions. The mark on an external function is a promise about C, which the compiler cannot check: during a call, the C function takes no memory from the system, itself or through what it calls. It may use memory that it has already, give memory back, and
create a resource if that takes no new memory. The stack is not meant. If the promise is broken, only what 29.5 says of the callers is lost, and no other guarantee.

Two declarations with the same name in C (23.10) may differ in the mark; each call looks at the declaration that it names.

Accepted, with a C function `mix_audio` that keeps the promise. Without the mark before `extern`, it is E5018 at `mix` in `mix_all`:

```text
@noalloc
extern "mix_audio" fn mix(out: mut []f32)

@noalloc
fn mix_all(out: mut []f32) {
    mix(mut out)
}

fn main() {
    var out: [64]f32 = zeroed()
    mix_all(mut out)
}
```

**29.5** What it means. While a function with the mark runs, neither it nor anything that runs through its calls takes memory from the system or from an arena. What linked C code does on its own at that time, on another thread, is not meant. Not counted are the stack, which has its own limits (11.3, 11.5), and what the runtime, the C library and the operating system need themselves
for `print`, `clock_ns`, a stop, `--record` and `--replay`.

The mark changes nothing else: neither a value, a stop or the output, nor the C (14), the header (27.6), a record (18) or a list of `check`. The only exception is the hash of the source (23.14), which changes with every byte of a file, wherever it
stands: in a record, in the C that `--record` and `--replay` make (19.5), and in what the message of a replay that stops says about the source (18.4). Lines are counted as always, so for this, an empty line has to take the place of the mark. Taking the mark away from a function that is no external one never causes an error in
that function or a change in what the program does; a marked caller then has an error if the function reaches a source.

**29.6** Codes and help texts, beside 13.4 and 13.5. A row of the second table goes before those of 13.5.

| Code | Rule | Meaning |
| --- | --- | --- |
| E5018 | 29.3 | A function marked `@noalloc` reaches something that takes memory |

| Trigger | Code | Help |
| --- | --- | --- |
| A source in the body of the marked function: an `arena` or a built-in | E5018 | A function marked `@noalloc` takes no memory. Make the storage in a caller and pass it, as `mut List[T]` or `mut []T`, or remove the mark. |
| The call of an external function without the mark | E5018 | Mark its declaration with `@noalloc` if the C function takes no memory from the system. |
| A call of a function that reaches a source | E5018 | One way to a source, by the names of the functions in their order: `spawn` calls `grow`, which calls `alloc_list`. The way ends with the built-in, the external function or the word `arena`; a function of another module than the marked one has its module before it, `work.grow`. If more than 8 functions are on it, those in the middle may be left out. |
| An `@` that does not begin the mark | E1003 | The only word after `@` is `noalloc`, without a space. |
| E2001 at a token after the mark on its line | E2001 | `@noalloc` stands on a line of its own, before the function. |
