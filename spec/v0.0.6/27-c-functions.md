# 27. C functions with pointers and resources

This section goes on from 3.21, 10.9, 18 and 19.

**27.1** Types. A **C value** is a value of a numeric primitive type, of `Vec2`, `Vec3` or `Vec4`, of a distinct type with a numeric base type, of an array type with a length of at
least 1 whose elements are C values, or of a struct that is not generic and has at least one field, all fields C values. A **C value with `bool`** may
also have `bool` and distinct types with the base type `bool` in these places. The types of an external function are:

| Position | Types allowed |
| --- | --- |
| Parameter without a mode | Primitive types |
| Parameter with `ref` | A C value with `bool`, `[]T` for such a `T`, `str`, a resource |
| Parameter with `mut` | A C value, `[]T` for such a `T`, a resource |
| Parameter with `move` | A resource |
| Result | Primitive types, `Option[R]` for a resource `R` |

Any other type there is error **E4020**, at its first token. An external function has no type parameters (24.1).

An external function that has a parameter with `move`, or a result `Option[R]`, stands in the module that declares the resource; otherwise error **E4035**, at the first token of the type. So one
file shows how its resources come and go. With `ref` and `mut` it may stand in any module that can name the resource.

Accepted: `extern "level_open" fn open_file(path: ref str) -> Option[File]`, `extern "level_read" fn read_file(file: mut File, out: mut []u8) -> i64`,
`extern "draw" fn draw(bodies: ref []Body, camera: ref Camera)`, `extern "seed" fn seed(state: mut [4]u32)`.
Rejected (E4020): `mut bool`, `mut str`, `ref Option[i64]`, `ref Handle[Body]`, `ref soa []Body`, `ref List[i64]`, `move Option[File]`, `Body` without a mode, and the results `Body`, `File`
and `Option[i64]`. Rejected (E4035): `extern "level_close" fn close(file: move level.File)`.

**27.2** Calls. The arguments follow the same rules as for a function of the program (6.19 to 6.21, 8.7, 8.8, 21.4, 26). C gets:

| Parameter | C type | Value |
| --- | --- | --- |
| `ref T`, `mut T` | `const T *`, `T *` | The address of the place, or for `ref` of a temporary with the value |
| `ref []T`, `mut []T` | `const T *`, `T *`, and an `int64_t` after it | The address of element 0 and the number of elements |
| `ref str` | `const uint8_t *` and an `int64_t` after it | The address of the first byte and the number of bytes. No byte 0 follows |
| `ref R` | `const struct R *` | The pointer that C gave |
| `mut R`, `move R` | `struct R *` | The pointer that C gave |

With 0 elements or bytes the address may be a null pointer. In C, a number has the type of 10.9, `VecN` is a struct of its `float` fields in order, a distinct type is its base type, an array of a length `N` an array, and
a struct a struct with the fields in the same order; their layout is that of 5.5. A result `Option[R]` is a `struct R *`: a null pointer is `None`, any other one `Some`.

**27.3** What C promises. The guarantees also hold only as long as (10.9):

- a C function writes only through a pointer of a `mut` parameter, and only into the one value or the elements that it was given, and reads nothing beyond these;
- it uses such a pointer only until it returns, on any thread;
- each resource that it returns is a new one: its pointer is that of no other resource that a program still has, and it stays valid until it is given to C with `move`, whatever is lent to
  C before.

What C writes is a value, whatever the bytes are, since each pattern is one of a number.

**27.4** Records. In a `call` line (18.2) stands one word for each parameter, then `=`, then the result, if there is one, then one word for each parameter `mut T` and `mut []T` in
their order, with what it holds after the call:

| Value | Written as |
| --- | --- |
| Parameter without a mode, result of a primitive type | As in 18.2 |
| `ref T`, `mut T`, `ref []T`, `mut []T`, `ref str` | `x`, followed by the bytes of the value or of all elements in order, each byte as two lower-case hexadecimal digits |
| A resource, with any mode, and a result `Some` | `#` and its number, in decimal |
| A result `None` | `none` |

The **bytes of a value** are here those of its numbers and `bool`s alone, in the order of fields and elements, without padding: a number from its lowest byte to its highest, `bool` as `00` or `01`, and every NaN as `7fc00000` or
`7ff8000000000000`, lowest byte first. The resources of a run are numbered from 1 in the order in which C gives them; a number is not used again.

Up to the `=`, the line is in the file before the call, the rest before the program goes on (18.3). In a replay (18.4), the line fits the call only if also the
words after the `=` are as many as this call has, each of the form for its type and, after an `x`, with as many bytes as the parameter has, and if a resource has the next number. The program then writes these bytes into the places
of the `mut` parameters, and has the resource with this number.

In the check of a record before the build, these words are values too: `x` and an even number of lower-case hexadecimal digits, or none; `#` and a decimal number from 1 to 2^63 - 1 without a `0` at the start; and `none`.
After `=` may stand any number of values.

Accepted; with the C functions of 26.6, `open_file("a")`, then `read_file(mut file, mut out)` with `out` a `var` of the type `[2]u8` that is zero, then `close_file(move file)` can give the record

```text
call level_open x61 = #1
call level_read #1 x0000 = 2 x4543
call level_close #1 =
```

A byte below 0x20 in the path of `--record` or `--replay` is a usage error (12.3), for the compiler and the interpreter, before a file is opened.

**27.5** Translation to C. The function `chdx_f` of 19.1 is declared with the types of 27.2, where the pointers are those of the types of 14.3. In the C, a resource type is a pointer to a struct that is
not defined. The function of 19.2 passes the pointers and makes the `Option`. With `--record` and `--replay`, how the program finds the number of a resource is left to the compiler. In the C of
a parameter with a mode everything of 14.14 holds, so a constant can be passed for `ref`: C does not write it.

**27.6** The header. `chidoli check --c-header <file.chi>` writes the C declarations of all external functions of the program to standard output, instead of the lists of 12; with `--checks` or
`--layout`, that is a usage error. If the program has an error, only that is written. The text is, with each line ended by LF:

1. the lines `#ifndef CHIDOLI_HEADER`, `#define CHIDOLI_HEADER`, `#include <stdbool.h>` and `#include <stdint.h>`;
2. the structs and resources that the functions name, each once. The functions are gone through in the order of the program (23.3), a name in C that comes again is skipped, in each function the parameters and then the result; before a
   struct come those that its fields name, in their order. A resource is `struct File;`. A struct is `struct Body {`, one line for each field with four spaces before it, and `};`;
3. the functions in the same order, each on one line;
4. the line `#endif`.

A type is written as in 27.2, with `struct` before the names of structs; a type of a module `m` other than the main one is `m_Name`. One space separates words; a `*` has a space before it and none after it. An array puts its lengths, as decimal
numbers, after the name, and a pointer to one has parentheses: `float cells[3][4];`, `const float (*rows)[3]`. The number of elements or bytes has the name of the parameter with `_len_` after it. Without parameters stands `void`, as for no result.

A field or a parameter whose name is one of these has a `_` after it, since C uses the name:

```text
alignas alignof asm auto bool char constexpr double float inline int linux long nullptr register restrict short signed sizeof
static_assert thread_local typedef typeof typeof_unqual unix unsigned void volatile
```

No other name of a program ends with `_`, so all names stay different. A C file that includes this text and defines the functions has the types and the layout that the program expects.

Accepted, `chidoli check --c-header a.chi` with this program

```text
resource Font

struct Mark {
    at: Vec2
    long: [2]u8
}

extern "font_open" fn open_font(path: ref str) -> Option[Font]

extern "font_draw" fn draw(font: ref Font, marks: ref []Mark, scale: f32)

extern "font_close" fn close_font(font: move Font)

fn main() {}
```

writes

```text
#ifndef CHIDOLI_HEADER
#define CHIDOLI_HEADER
#include <stdbool.h>
#include <stdint.h>
struct Font;
struct Vec2 {
    float x;
    float y;
};
struct Mark {
    struct Vec2 at;
    uint8_t long_[2];
};
struct Font *font_open(const uint8_t *path, int64_t path_len_);
void font_draw(const struct Font *font, const struct Mark *marks, int64_t marks_len_, float scale);
void font_close(struct Font *font);
#endif
```

**27.7** Codes and help texts, beside 13.4 and 13.5:

| Code | Rule | Meaning |
| --- | --- | --- |
| E4035 | 27.1 | A resource given or taken by C outside the module that declares it |

| Trigger | Code | Help |
| --- | --- | --- |
| A result `R` of an external function | E4020 | Opening can fail: write `Option[R]`. A null pointer of C is `None`. |
| `bool`, a union, `Option` or a handle in a `mut` parameter of an external function | E4020 | C could write bytes that are no value. Pass numbers and convert them. |
| A struct without a mode | E4020 | Pass it with `ref`: C gets a pointer. |
