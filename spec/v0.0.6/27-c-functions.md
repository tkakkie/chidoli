# 27. C functions with pointers and resources

This section goes on from 3.21, 10.9, 18 and 19.

**27.1** Types. A **C value** is a value of a numeric primitive type, of `Vec2`, `Vec3` or `Vec4`, of a distinct type with a numeric base type, of an array type with a length of at
least 1 whose elements are C values, or of a struct that is not generic and has at least one field, all fields C values. A **C value with `bool`** may
also have `bool` and distinct types with the base type `bool` in these places. Arrays and slices are here never those by column (21): they are no C values, at any
depth. The types of an external function are:

| Position | Types allowed |
| --- | --- |
| Parameter without a mode | Primitive types |
| Parameter with `ref` | A C value with `bool`, `[]T` for such a `T`, `str`, a resource |
| Parameter with `mut` | A C value, `[]T` for such a `T`, a resource |
| Parameter with `move` | A resource |
| Result | Primitive types, `Option[R]` for a resource `R` |

Any other type there is error **E4020**, at its first token. A type with a resource type in brackets in which 26.1 allows none has no such error: `ref []File` is E4020 at `File`, by 26.1 alone. An external function has no type parameters (24.1).

An external function that has a parameter with `move`, or a result `Option[R]`, stands in the module that declares the resource; otherwise error **E4035**, at the first token of the type. So one
file shows how its resources come and go. With `ref` and `mut` it may stand in any module that can name the resource.

Accepted: `extern "level_open" fn open_file(path: ref str) -> Option[File]`, `extern "level_read" fn read_file(file: mut File, out: mut []u8) -> i64`,
`extern "draw" fn draw(bodies: ref []Body, camera: ref Camera)`, `extern "seed" fn seed(state: mut [4]u32)`.
Rejected (E4020): `mut bool`, `mut str`, `ref Option[i64]`, `ref Handle[Body]`, `ref soa []Body`, `ref List[i64]`, `move Option[File]`, `Body` without a mode, and the results `Body`, `File`
and `Option[i64]`. Rejected (E4035): `extern "level_close" fn close(file: move level.File)`.

**27.2** Calls. The arguments follow the same rules as for a function of the program (6.19 to 6.21, 8.7, 8.8, 21.4, 26); an array literal for `ref []T` too. C gets:

| Parameter | C type | Value |
| --- | --- | --- |
| `ref T`, `mut T` | `const T *`, `T *` | The address of the place, or for `ref` of a temporary with the value |
| `ref []T`, `mut []T` | `const T *`, `T *`, and an `int64_t` after it | The address of element 0 and the number of elements |
| `ref str` | `const uint8_t *` and an `int64_t` after it | The address of the first byte and the number of bytes. No byte 0 is added after the last byte |
| `ref R` | `const struct R *` | The pointer that C gave |
| `mut R`, `move R` | `struct R *` | The pointer that C gave |

With 0 elements or bytes the address may be a null pointer, and C reads and writes nothing there. In C, a number has the type of 10.9, `VecN` is a struct of its `float` fields in order, a distinct type is its base type, an array is an array of the same length, and
a struct is one with the fields in the same order, and with the tag and the names of 27.6; their layout is that of 5.5. A result `Option[R]` is a `struct R *`: a null pointer is `None`, any other one `Some`.

**27.3** What C promises. The guarantees also hold only as long as (10.9):

- of the memory of the program, a C function reads only the values, elements and bytes to which it was given pointers in this call, and writes only those of `mut` parameters;
- it has ended all this on every thread, so that the caller sees it, before it returns, and does not use these pointers later. This is about all pointers but those of resources;
- each resource that it returns is a new one: its pointer differs from those of all resources that the program has at that time, and it shares nothing that can be changed or ended with another resource that the program has, and lies in no memory of the program. It stays valid until it is given to C
  with `move`, whatever is lent to C before: C does not end a resource with `ref` or `mut`, and with `ref` does not change it. After a `move` it is C's own.

With its own memory, that of resources included, C does otherwise what it likes.

What C writes is a value, whatever the bytes are, since each pattern is one of a number. But C writes it so that C11 (6.5) lets it be read with the types of 27.2: by assigning numbers of these types, by
copying the bytes of objects of these types, or by setting bytes as `memset` and `fread` do. The memory of an arena has no declared type, so bytes that are copied there from a `float` or from an array of `char` could not be read as a `uint32_t`.

**27.4** Records. In a `call` line (18.2) stands one word for each parameter, then `=`, then the result, if there is one, then one word for each parameter `mut T` and `mut []T`, but none for `mut R`, in
their order, with what it holds after the call:

| Value | Written as |
| --- | --- |
| Parameter without a mode, result of a primitive type | As in 18.2 |
| `ref T`, `mut T`, `ref []T`, `mut []T`, `ref str` | `x`, followed by the bytes of the value, of all elements in order or of the string, each byte as two lower-case hexadecimal digits; so `x` alone for a length of 0 |
| A resource, with any mode, and a result `Some` | `#` and its number, in decimal |
| A result `None` | `none` |

The **bytes of a value** are here those of its numbers and `bool`s alone, in the order of fields and elements, without padding: a number from its lowest byte to its highest, `bool` as `00` or `01`, and every NaN of an `f32` as `0000c07f` and of an
`f64` as `000000000000f87f`. A struct with the fields `tag: u8` and `n: u32` has 5 bytes here, not 8. The resources of a run are numbered from 1 in the order in which C gives them: each result `Some` takes the next number,
`none` takes none, and no number is used again, also if a pointer comes again. A resource keeps its number wherever it is moved.

Up to the `=`, the line is in the file before the call, the rest before the program goes on (18.3). In a replay (18.4), the line fits the call only if also the
words after the `=` are as many as this call has, each of the form for its type, a number also within the range of that type, and, after an `x`, with exactly as many bytes as the parameter has, counted as above,
and each NaN in it as above. A resource in a result has the next number. The program then writes each number of these bytes into its place
in what the `mut` parameters were given, and has the resource with this number. A replay has no pointers of resources and needs none.

The memory that the check, the copy and the comparison of a record take does not grow with the length of a line or of a word (12.6). An incomplete line can end in the middle of a word; what it holds is not checked, as always (18.4).

In the check of a record before the build, these words are values too: `x` and an even number of lower-case hexadecimal digits, or none; `#` and a decimal number from 1 to 2^63 - 1 without a `0` at the start; and `none`.
After `=` may stand any number of values.

Accepted; with the C functions of 26.6, `open_file("a")`, then `read_file(mut file, mut out)` with `out` a `var` of the type `[2]u8` that is zero, then `close_file(move file)` can give the record

```text
call level_open x61 = #1
call level_read #1 x0000 = 2 x4543
call level_close #1 =
```

A byte below 0x20 in the path of `--record` or `--replay` is a usage error (12.3), for the compiler and the interpreter, before a file is opened.

**27.5** Translation to C. C11 (6.2.7) defines a call only if both sides have compatible types, and what C finds through a pointer only if this holds for the types there too. For two structs, that takes the same
tag and the same fields: their names, types and order. So the C of the program has the types of the header (27.6), and a call relies on nothing beside 14.1:

- **Structs and resources.** Each one that the header writes, and `Vec2`, `Vec3` and `Vec4` always, is in the C of the program what it is in the header, with the same tag and the same names of fields, wherever the program uses it.
  There is no second type for it. A resource type is a pointer to its struct, which is not defined. All other types, and all other names, keep the prefix of 14.2, and every other tag in this C has two `_` in a row (14.3), which no tag of the
  header has, so that a struct `S` of a module `chdu` does not meet a struct `S` of the main one. With `--replay` this holds too, but no `chdx_f` is declared (19.5), and the program may have a number for a resource (27.4).
- **Arrays.** By 14.16, an array to which a pointer leads, or which lies in a struct or an array, is one of C at every depth, as in the header. So `mut [4]u32` is `uint32_t (*)[4]`, and the address in a `ref [][3]f32` is a `const float (*)[3]`.
- **Functions.** `chdx_f` of 19.1 is declared with the types of the header. The function of 19.2 passes the addresses of the values themselves, with a `const` added for `ref`, and makes the `Option`. Nothing is copied or converted for the call.
- **Memory.** The C of the program writes a value to an arena with the C type of the value, by setting its bytes to 0 as `memset` does, or by copying the bytes of such a value, never those of an array of characters; so what C reads there has the type that it expects (C11 6.5).
- **Names.** No tag or field of the header is a name that C11 reserves (27.6). In the C of the program, they stand only where no header but `<stdbool.h>` and `<stdint.h>` has been included, as in the header, so they do not meet the macros that a system adds
  to its headers either. In this part, a compiler may use, for a function or macro of another header that these rules name, such as `trunc`, `sqrtf`, `memset` or `offsetof`, the `__builtin_` one that does the same, or a function of the runtime, declared before this
  part and defined after the other headers. What 11.8 and 14.7 say of Chidoli functions does not change. The runtime includes no header that declares a tag that 27.6 can write, and not `<tgmath.h>`.
  Functions and variables of C have a name space of their own, so a tag or a field may have the name of one.

A `_Static_assert` for each struct that a function names compares its size and the place of each field with 5.5. With `--record` and `--replay`, how the program finds the number of a resource is left to the compiler. In the C of
a parameter with a mode everything of 14.14 holds, so a constant can be passed for `ref`: C does not write it.

For the example of 27.6, the C of the program has `struct Mark { struct Vec2 at; uint8_t long_[2]; };` and declares, with the label of 19.1, `extern void chdx_font_draw(const struct Font *, const struct Mark *, int64_t, float)`.

**27.6** The header. `chidoli check --c-header <file.chi>` writes the C declarations of all external functions of the program to standard output, instead of the lists of 12; with `--checks` or
`--layout`, that is a usage error. If the program has an error, only that is written. The text is, with each line ended by LF:

1. the lines `#ifndef CHIDOLI_HEADER`, `#define CHIDOLI_HEADER`, `#include <stdbool.h>` and `#include <stdint.h>`;
2. the structs and resources that the functions name, each once. The functions are gone through in the order of the program (23.3), a name in C that comes again is skipped, in each function the parameters and then the result, each through the elements of arrays and slices and
   the `R` of an `Option[R]`; before a struct come those that its fields name in the same way, in their order. A resource is `struct File;`. A struct is `struct Body {`, one line for each field with four spaces before it, and `};`;
3. the functions in the same order, each name in C once as in 2, each on one line with that name: the result, the name, `(`, the parameters with `, ` between them, and `);`. No other is left out.
4. the line `#endif`.

A type is written as in 27.2, with `struct` before the names of structs; a struct or resource declared in a module `m` other than the main one is `m_Name`. There are no empty lines. One space separates words; a `*` has a space before it and none after it. An array puts its lengths, as decimal
numbers, after the name, and a pointer to one has parentheses: `float cells[3][4];`, `const float (*rows)[3]`, which is also what a slice `ref [][3]f32` gives. The number of elements or bytes is a parameter of its own, whose name is that in the program with `_len_` after it, whatever that name is. Without parameters stands `void`, as for no result.

A field or a parameter whose name begins with `atomic_` has `__` after it, and one whose name otherwise ends with `_t` or is one of these has a `_`, since C or a header of C11 uses the name:

```text
alignas alignof and_eq asm assert auto bitand bitor bool break case char compl complex const constexpr continue default do double else enum errno extern false float for fpclassify goto if imaginary inline int
isfinite isgreater isgreaterequal isinf isless islessequal islessgreater isnan isnormal isunordered kill_dependency linux long math_errhandling noreturn not_eq nullptr offsetof or_eq register restrict return
setjmp short signbit signed sizeof static static_assert stderr stdin stdout struct switch thread_local true typedef typeof typeof_unqual union unix unsigned va_arg va_copy va_end va_start void volatile while xor xor_eq
```

The tag of a struct or resource of the main module has `struct_` before it, as in `struct struct_NULL`, if its name is `BUFSIZ`, `EOF`, `I`, `INFINITY`, `NAN`, `NULL` or `WEOF`, or begins with `E` and a digit or an upper-case letter, with `SIG` and an upper-case letter, or with `PRI` or `SCN` and `X` or a lower-case letter:
macros of C11 have such names, or a later C can add them, but none has one like `m_Name`. No module is named `struct` (2.4). The names of `<tgmath.h>`, such as `sin`, are left as they are.

No name in a program ends with `_`, and none of those that get one `_` ends with `_len`, so all names of fields and parameters stay different: `atomic: ref str, atomic_len: i64` gives
`const uint8_t *atomic, int64_t atomic_len_, int64_t atomic_len__`. A C file that includes this text, before other headers, and defines the functions has the types and the layout that the program expects.
It may also declare the same itself, with the same tags and names (27.5). Where a header that it includes later defines the name of a field as a macro, as a system may do with `st_mtime` or `<tgmath.h>` with `sin`, it cannot use the field after that; choose another name then.

A function has its own name in this text whatever it is (4.8). A C compiler can refuse the text, with an error, if that is a name that C, the two headers or the compiler itself use in another way, such as a keyword, `int64_t`, `va_start` or a macro of the
platform. A C file that includes the text cannot define a function by such a name, so choose another one; the program itself is accepted, since the function can come from elsewhere.

With `extern "send" fn send(long: ref [][3]f32, int: ref str)`, the line is `void send(const float (*long_)[3], int64_t long_len_, const uint8_t *int_, int64_t int_len_);`.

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

**27.7** Codes and help texts, beside 13.4 and 13.5. A row of the second table goes before those of 13.5.

| Code | Rule | Meaning |
| --- | --- | --- |
| E4035 | 27.1 | A resource given or taken by C outside the module that declares it |

| Trigger | Code | Help |
| --- | --- | --- |
| A resource `R` alone as the result of an external function | E4020 | Opening can fail: write `Option[R]`. A null pointer of C is `None`. |
| A `mut` parameter of an external function whose type is `bool`, a distinct type of `bool`, a union, `Option`, `Result` or a handle, or has one of these at any depth, reached only through elements of arrays and slices and fields of structs | E4020 | C could write bytes that are no value. Pass numbers and convert them. |
| A list, a map, a pool or an arena in an external function, as a parameter with any mode or none, or as the result | E4020 | C cannot use it. Let the C function take a slice, `ref []T` or `mut []T`. |
| A struct without a mode | E4020 | Pass it with `ref`: C gets a pointer. |
