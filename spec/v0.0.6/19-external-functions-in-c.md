# 19. External functions in C

This section continues section 14 and is as binding.

**19.1** Declarations. For an external function with the name `f` in C (4.8), the C declares a function `chdx_f` with the types of
10.9 and 27.2 (`void` for no parameters and for no result) and gives it the symbol of `f` with an `__asm__` label:

```text
extern int32_t chdx_abs(int32_t) __asm__(<symbol of abs>);
```

The symbol is the value of `__USER_LABEL_PREFIX__` followed by the name. So the C has no identifier `f`, and a name that a header of the C
library declares with other types, defines as a macro or that is a keyword causes no error. Clang and GCC both define this.

**19.2** Calls. The arguments are evaluated into temporaries (14.6), which are members of a struct as in 14.7, and a `static` `noinline` C function
made for `f` is called with its address, as a pointer to a `const` struct. It calls `chdx_f` with the members and returns its result. Without parameters there is no struct, and that function takes `void`. So the frame of a Chidoli function holds no
arguments of a C call, whose size the C calling convention sets. There is no check of the
stack budget, and the C of `--link` is not part of the check of frames (14.7). The functions made here are: each may have at most 16 KiB, which 127 parameters (12.6) never
need, and none gets the mark of 14.7 against optimization. Only one of them runs at a time, on the 1 MiB that 10.9 leaves of the 8 MiB of 14.7.

**19.3** Every declared external function is looked for, called or not (10.9): a `static` object marked `__attribute__((used))` holds the address of each, so
the C compiler cannot drop any. This finds out only whether the symbol exists; that it is a function with the right types is for the C code to keep (10.9).

**19.4** Files of `--link` (12.8) are handed to the C compiler by a path that begins with `/` or `./`, so that none is taken as an option. A C source among them is compiled on
its own, not as a part of the generated file.

**19.5** Recording and replaying (section 18). With `--record` the C contains the hash, and writes each part of a line
with the `write` system call, as 14.8 does for `print`, without holding it back; a failure calls `_Exit(103)`. With `--replay` the C
declares no external function and has none of 19.3. It reads the copy of the record (18.1) as the calls need it, never the whole at once, and a call compares its arguments as 18.4 says. If the
copy cannot be read, it calls `_Exit(103)`.
`run` passes the path of the record, or of its copy, as the only argument when it starts the program, so the C does not depend on it; with `--record` and `--replay`, `main` of 14.7 is therefore `int main(int argc, char **argv)`.

The examples of 10.9 and 18.5 apply to this translation.
