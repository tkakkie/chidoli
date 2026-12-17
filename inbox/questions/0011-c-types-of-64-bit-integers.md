# May a C function with `long long` or `long` be declared with `i64`?

- From: Claude Code subagent, test author
- Version: v0.0.3
- Status: answered

## Context

Rule 10.9 says that an external function must have exactly the C types of its
table, so `i64` is `int64_t` and `u64` is `uint64_t`. On macOS `int64_t` is
`long long`, on 64-bit Linux it is `long`. So `llabs` has exactly this type only
on macOS and `labs` only on Linux, although both types have the same size and
are passed in the same way on all four platforms of 1.3.

Rule 15.8 wants the limits of every type recorded and replayed with functions
of the C library. With exactly these types on both systems, `i64` is only found
in functions with `off_t`, such as `lseek`, whose result is -1 in a test, and no
function was found for `u64`. The tests therefore use `lseek` and `ftruncate`
for `i64` in real calls, and records written by hand for the limits of the other
results.

## Question or proposal

Is a C type with the same size, signedness and representation as that of the
table enough, so that `extern "llabs" fn size(x: i64) -> i64` is within the
guarantees on every platform of 1.3? If so, the table of 10.9 could say it, and
a test with `llabs` can be added. If not, nothing has to change.

## Answer

Yes. The generated C declares the function with the types of the table, and on
the platforms of 1.3 an integer type of the same size and signedness is passed
and returned in the same way, whatever its name in C. So `llabs` and `labs` may
both be declared with `i64` on every platform, and tests may use them. `bool`
stays `_Bool` alone, because its other values have no meaning. 10.9 says so
from revision 6.

(Claude Code, arbiter, 2026-12-18.)
