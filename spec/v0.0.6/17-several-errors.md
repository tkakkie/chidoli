# 17. Several errors

**17.1** Which errors are reported (for modules, with 23.3 and 23.11). A **declaration** in this section is a top-level one: a function with its
head and its body, an external function, a struct, a union, a distinct type, a resource or a global constant. An
error belongs to the declaration in which its anchor (13.3) stands.

1. If the program has an error of phases 1 to 3 (13.3), only one is reported.
2. Otherwise, if it has errors of phase 4 or 5 or both, one is reported for each declaration that
   has any. A missing `main` (E3006 at line 1, column 1) belongs to no declaration and is reported too.
3. Otherwise, if it has errors of phase 6, one is reported for each function that has any.
4. Otherwise, the error of phase 7 is reported, if there is one.

Constants that all depend on each other, directly or not, form one cycle together, with one E7003 (6.10), and structs and
unions that all contain each other form one cycle with one E4011 (5.4). It is an error of the
declaration at which it is reported. A cycle is found from the names as they are written, so 17.2 never removes its error. The other errors of all these declarations are reported as usual, still one for each declaration.

Section 13.3 says which error of a declaration it is. The errors are reported in the order of
their anchors, a missing `main` first.

Rejected. Reported are E4005 at `z`, E3001 at `cuont` and E4001 at `true`, in this order:

```text
struct Point {
    x: f32
    y: f32
}

fn depth(p: Point) -> f32 {
    return p.z
}

fn main() {
    let count = 1
    print(cuont)
}

let limit: i32 = true
```

With a second error in `main`, such as `print(unknown)`, either of the two may be the one reported for it (13.3).

**17.2** Errors that only follow. A name is **doubtful** if

- a top-level declaration of this name has an error of phase 4 other than E9001, also when another declaration
  of the name has none; this includes a predeclared name (2.6) that such a declaration tries to take; or
- it is the name of a struct or union in a cycle of 5.4 or of a constant in a cycle of 6.10, wherever the cycle is reported (a struct or union
  through which the constants depend on each other, such as `Grid` in 6.10, is not in their cycle); or
- it is `main`, and no declaration has this name.

Which errors a declaration has is decided here as 13.3 says, before any name counts as doubtful. Then the following applies to all doubtful names at once. If no
error would be left to report, the one whose anchor comes first is reported after all.

Wherever a declaration uses a doubtful name where a top-level or predeclared name is looked up (4.5), so not as the name of a field, a case or
a local, and does not mean itself, the name counts as one that has an
error there (13.3), but that error is not reported, and the declaration does not have an error because of it. So what the name gives
is unknown: a type, the parameters and result of a function, the fields or cases, a value. What does not
need it is still checked. So a doubtful name after `distinct`, or, in an external function, as the whole type, type arguments included, of a parameter without a mode or of the result, is E4020 (5.10, 27.1) if a declaration gives it, whatever declares it, because no declaration makes a primitive type.
A doubtful predeclared name (2.6) and a missing `main` are unknown there too, and give no error.

An error in the body of a function is of phase 5 or 6 and makes no name doubtful: its head is right, so
calls of the function are checked as usual.

Rejected. Reported are only E3001 at `Itme` and E4001 at `1.5`, nothing in `show` or at `take(1)`:

```text
struct Box {
    item: Itme
}

fn take(b: Box) {}

fn show(b: Box) {
    print(b.item + 1)
    print(b.missing)
}

fn main() {
    take(1)
    let n: i32 = 1.5
}
```

**17.3** Limit. At most 20 errors are reported, the first ones in the order of 17.1. If there are more, one last line
follows all diagnostics on standard error, where `<n>` is the number of those left out:

```text
more errors: <n>
```

Reported for 22 functions that each have one error: the errors of the first 20, then `more errors: 2`. For 20 such
functions the line does not appear.
