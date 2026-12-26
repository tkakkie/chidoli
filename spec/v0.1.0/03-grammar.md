# 3. Grammar

EBNF: `{ x }` is zero or more, `[ x ]` is optional, `|` is choice, literals
are in double quotes. `NL` is the terminator from 2.12. The grammar does not
describe line layout; rules 3.10 and 3.11 add it.

```ebnf
program      = { import_decl NL } { ( [ "pub" ] top_decl | marked_decl ) NL } EOF ;
import_decl  = "import" ident ;            (* section 23 *)
top_decl     = fn_decl | struct_decl | union_decl | distinct_decl
             | resource_decl | extern_decl | global_let ;
marked_decl  = "@noalloc" NL [ "pub" ] ( fn_decl | extern_decl ) ;    (* section 29 *)

fn_decl      = "fn" ident [ type_params ] "(" [ param { "," param } [ "," ] ] ")"
               [ "->" type ] block ;
type_params  = "[" ident { "," ident } "]" ;    (* section 24 *)
param        = ident ":" [ "ref" | "mut" | "move" ] type ;

struct_decl  = "struct" ident [ type_params ] "{" { field NL } "}" ;
field        = ident ":" type ;

union_decl   = "union" ident [ type_params ] "{" { case NL } "}" ;
case         = ident [ "(" type ")" ] ;

distinct_decl = "type" ident "=" "distinct" type ;

resource_decl = "resource" ident ;         (* section 26 *)

extern_decl  = "extern" string_lit "fn" ident
               "(" [ extern_param { "," extern_param } [ "," ] ] ")"
               [ "->" type ] ;
extern_param = param ;                     (* types: 27.1 *)

qual         = ident "." ;                 (* 3.23 *)
type         = [ qual ] ident [ type_args ] | array_type | slice_type | soa_type | list_type
             | option_type | result_type | pool_type | map_type | handle_type ;
type_args    = "[" type { "," type } "]" ;      (* 3.15 *)
array_type   = "[" expr "]" type ;
slice_type   = "[" "]" type ;
soa_type     = "soa" ( array_type | slice_type ) ;    (* 3.22 *)
list_type    = "List" "[" type "]" ;      (* 3.15 *)
option_type  = "Option" "[" type "]" ;
result_type  = "Result" "[" type "," type "]" ;
pool_type    = "Pool" "[" type "]" ;
map_type     = "Map" "[" type "," type "]" ;
handle_type  = "Handle" "[" type "]" ;

block        = "{" { stmt NL } "}" ;
stmt         = let_decl | var_decl | assign | call_stmt
             | if_stmt | for_stmt | arena_stmt | match_stmt
             | defer_stmt | "break" | "continue"
             | "return" [ source ] ;
global_let   = "let" ident [ ":" type ] [ "=" expr ] ;
let_decl     = "let" ident [ ":" type ] [ "=" source ] ;
var_decl     = "var" ident [ ":" type ] [ "=" source ] ;
source       = [ "move" ] expr ;           (* after "move", see 26.2 *)
assign       = expr assign_op expr ;      (* target restricted by 3.7 *)
assign_op    = "=" | "+=" | "-=" | "*=" | "/=" | "%="
             | "&=" | "|=" | "^=" | "<<=" | ">>=" ;
call_stmt    = call ;
if_stmt      = "if" expr block [ "else" ( if_stmt | block ) ] ;
for_stmt     = "for" [ ident "in" expr ".." expr | expr ] block ;

arena_stmt   = "arena" ident "(" expr ")" block ;

match_stmt   = "match" source "{" { arm NL } "}" ;
arm          = pattern block ;
pattern      = [ qual ] ident [ "." ident ] [ "(" ident ")" ] ;
defer_stmt   = "defer" call ;

expr         = or_expr ;
or_expr      = and_expr { "or" and_expr } ;
and_expr     = not_expr { "and" not_expr } ;
not_expr     = "not" not_expr | cmp_expr ;
cmp_expr     = bor_expr [ cmp_op bor_expr ] ;
cmp_op       = "==" | "!=" | "<" | "<=" | ">" | ">=" ;
bor_expr     = bxor_expr { "|" bxor_expr } ;
bxor_expr    = band_expr { "^" band_expr } ;
band_expr    = shift_expr { "&" shift_expr } ;
shift_expr   = add_expr { ( "<<" | ">>" ) add_expr } ;
add_expr     = mul_expr { ( "+" | "-" ) mul_expr } ;
mul_expr     = unary_expr { ( "*" | "/" | "%" ) unary_expr } ;
unary_expr   = ( "-" | "~" ) unary_expr | postfix ;
postfix      = primary { "." ident | "[" expr "]" } [ "?" ] ;
primary      = int_lit | float_lit | string_lit | byte_lit | "true" | "false"
             | call | case_value | struct_lit | array_lit
             | [ qual ] ident
             | "(" expr ")" ;
call         = [ qual ] ident "(" [ arg { "," arg } [ "," ] ] ")" ;
arg          = [ "mut" | "move" ] expr ;  (* see 3.14 and 26.2 *)
case_value   = [ qual ] ident "." ident [ "(" [ expr { "," expr } [ "," ] ] ")" ] ;
                                          (* 3.6 *)
struct_lit   = [ qual ] ident "{" [ field_init { "," field_init } [ "," ] ] "}" ;
field_init   = ident ":" expr ;
array_lit    = "[" [ expr { "," expr } [ "," ] ] "]" ;
```

**3.1** A program that does not match the grammar is error **E2001**, unless a
more specific code below applies. It is reported at the first token after
which no program the grammar (with 3.6) allows can continue as written. When
that token is an inserted `NL` (2.12), it is reported at the first token
after the line break, skipping blank lines and comments, as in 3.11 case 2.
When there is no such token, or the token is the end of the file, it is
reported at the end of the file: the position just after its last byte, so
column 1 of the line after a final line break. So a line `let x = 1 +`
followed by a line with `}` is E2001 at the `}`.

Accepted:

```text
fn add(a: i32, b: i32) -> i32 {
    return a + b
}

fn main() {}
```

Rejected (E2001, at the `:` after the parameters):

```text
fn add(a: i32, b: i32): i32 {
    return a + b
}
```

**3.2** Method syntax. A call written as `x.f(...)` (a field access `.ident`
directly followed by `(`), where `x.` is no `qual` (3.23), is error **E2002**, reported at the `.`, with the help "There is no
method syntax. Write `f(x, ...)`." A `case_value` (3.6), such as
`Shape.Circle(2.0)`, is not such a call. The same error is reported for
`x.f(...)` after `defer`. Calling anything else that is not a name,
such as `f()(1)` or `a[0](1)`, is E2001.

Accepted: `update(p)`, `let n = a.len`.
Rejected: `p.update()` (E2002), `let n = a.len()` (E2002).

**3.3** The only forms are `} else {` and `} else if cond {`, with `}`,
`else` and the `{` or `if` that follows `else` on one line. Each of these is
error **E2003**:

- `else` where a statement would start, whatever comes before it: after
  the `NL` that ends an `if` statement (whatever blank or comment lines
  come between), after any other statement (`print(1)` then `else {}`,
  also when an `if` came earlier), or at the start of a block; reported at
  the `else`. This replaces the E2001 that the grammar alone would give.
- the `{` or `if` after `else` on a later line than the `else`, reported at
  that `{` or `if`.

Accepted: `if true {} else {}`, `if x > 0 {} else if x < 0 {}`.
Rejected (E2003, at `else`, see 2.12):

```text
fn main() {
    if true {}
    else {}
}
```

Rejected (E2003, at the `{` on the later line):

```text
fn main() {
    if true {} else
    {}
}
```

**3.4** The body of a function, `if`, `else`, `for`, `arena` and an arm of `match` must be a block. Where a block is
expected, the parser looks at the next token, and past one `NL` if there is
one: `{` after `NL` is E2006 (3.10); a **statement-start token** (exactly
`let`, `var`, `if`, `for`, `arena`, `match`, `defer`, `break`, `continue`, `return` or an identifier;
not `(`, `[` or a literal, even where the grammar could begin a statement
with one) is error **E2004**, reported at that token; anything else is E2001,
and so is an identifier on the same line as a `?` right before it (3.20).

After `for`, a statement-start token other than an identifier is E2004,
so `for` then `if` is E2004 at `if`, not E2009.

Accepted: `for i in 0..n {`.
Rejected: `if done return` (E2004), `for i in 0..n print(i)` (E2004),
`if find(a)? print(1)` (E2001 at `print`).

**3.5** Comparisons do not chain: `a < b < c` is error **E2005**, reported at the second comparison operator. Write
`a < b and b < c`.

Accepted: `if a < b and b < c {`.
Rejected: `if a < b < c {` (E2005), `let same = x == y == z` (E2005).

**3.6** `struct_lit` and `case_value` are only recognized when their first
identifier after a `qual` starts with an upper-case letter (a type name, see 4.1). Such an
identifier followed by `.` always begins a `case_value`, also when it names no
union. In the header of an `if`, `for` or `match` (between the keyword and the
`{` of its body), a struct literal must be inside `( )` or `[ ]`; otherwise the
`{` opens the body.

Accepted: `let s = Shape.Circle(2.0)`, `match Shape.Nothing {`,
`match find(Key{id: 1}) {`. Rejected: `match Key{id: 1} {` (the `{` opens the
body, so E2006 at `id`, 3.10 case 2).

**3.7** An assignment target must be an identifier followed by any number of
`.field` and `[index]`; a `case_value` (3.6) is none. No parenthesis may enclose the identifier or any
prefix of that chain; expressions inside `[ ]` are ordinary expressions, so
`a[(i + 1)] = v` is accepted. Any other target — a call, a literal, an
operator expression such as `a + b`, a `case_value` such as `Shape.Nothing`, a parenthesized expression such as
`(a) = v` or `(a)[0] = v` — is error **E5008**, reported at the first token of
the target; this is a syntax error (13.3). The length `.len` of an array, slice, list or string,
or of the rows of a pool or map (`b.rows.len`, 20.1, 25.2),
cannot be assigned either, nor anything reached through it: a target whose
chain contains `.len` on one of these, anywhere, is E5008 at its first token,
found during checking (it depends on the type), and the rest of the chain,
index expressions included, is not checked (`a.len.x = 1` and
`a.len[0] = 1` are E5008, not E4005 or E4006). The type of a target with
E5008 is unknown (13.3), so `a.len = true` is E5008 only. A struct field named `len` is an ordinary field. A target that is
E5008 is not checked further, so it never also gives E5003 (7.3).

Accepted: `p.items[i].x = 0.0`, `a[(i + 1)] = v`.
Rejected: `(a)[0] = v` (E5008), `f() = 1` (E5008), `a.len = 3` where `a` is
an array `var` (E5008), `b.rows.len = 3` where `b` is a pool `var` (E5008).

**3.8** Precedence, from loosest to tightest: `or`; `and`; `not`;
comparisons; `|`; `^`; `&`; `<<` `>>`; `+` `-`; `*` `/` `%`; unary `-` `~`;
`.field`, `[index]` and `?`. Binary operators of equal precedence associate to the
left. `not a == b` means `not (a == b)`.

**3.9** Parentheses only group. `(e)` has the same type, value and place-ness
(9.2) as `e`. Outside assignment targets (3.7) and `mut` arguments (3.14), `(a)[0]` means `a[0]` and
`((a))` means `a`.

**3.10** Block layout. These rules apply to every `block` (function bodies,
`if`, `else`, `for`, `arena` and arm bodies) and to the bodies of a `struct_decl`, a
`union_decl` and a `match_stmt`, where the cases and the arms take the place of
the fields. An arm ends with the `}` of its block, so case 5 applies after it. They do not
apply to struct literals or array literals, which may be written on one line.
Each violation is error **E2006**, reported at the token named:

1. The opening `{` is on the same line as the token before it. (Reported at
   the `{`.)
2. If the body is not empty, `{` is the last token on its line; the first
   statement or field starts on a later line. (Reported at that first token
   when it is a statement-start token (3.4) in a block or an identifier or
   `,` in any other body; `else` in a block is E2003 (3.3), and any other
   token is E2001, `else` in any other body included. A token of 3.11
   case 1 there in a block, as in `fn main() { -1`, is also E2007; at that
   shared anchor 13.3 reports E2001 (`&` is E1003 already, 2.10).)
3. Each statement, field, case and arm starts on its own line, and none is
   followed by `,`. A statement is complete only when the longest expression
   or assignment the grammar allows has been read, with 3.2 and 3.5 checked
   while reading it: `f() + 1` is one statement (E2008, 3.12). After a
   complete statement, E2006 is reported only if the next token on the same
   line is a statement-start token (3.4); after a complete field or case, only if it
   is an identifier or `,`, reported at that token (the second `print` in
   `print(1) print(2)`). A `}` there is case 4. After a statement that ends
   with the `}` of a block, case 5 applies instead (`if true {} + 1` is
   E2006 at `+`). `return` followed by `if` or `match`
   on the same line is E2009 (3.13), not E2006, and a
   statement-start token after a statement that ends with `?` is E2001 (3.20). Any other token there is
   E2001 (`return 1, 2`, `let r = 0..10`, `a = b = 1`, `print(1) (2)`).
4. If the body is not empty, the closing `}` is the first token on its line.
   (Reported at the `}`.)
5. Nothing follows the closing `}` on the same line, except `else` after the
   body of an `if`. (Reported at the token that follows.)

Case 1 replaces the E2001 that the grammar alone would give: where `{` is
expected and the next tokens are `NL` and `{`, the error is E2006 at that
`{`. The exception is a `{` after `else` on a later line, which is E2003
(3.3).

A comment may follow any token at the end of a line. An empty body is written
`{}`; `{ }` and a `{` and `}` on separate lines with only blank or comment
lines between them are also empty and allowed. A struct must still have a
field (5.2), a union a case (5.13), and a `match` an arm for each case (7.10).

Rejected (E2006): `if x { return }`, `struct P { x: f32 }`, and

```text
fn main() { print(1)
}
```

Accepted:

```text
fn main() {
    if true {
        print(1)
    } else {}
}
```

**3.11** Line continuation. A line break ends a statement, a top-level
declaration, a struct field, a case or an arm where 2.12 inserts `NL` and the grammar (3.1)
lets it end there. An `NL` where the grammar does not allow one is an error
of the rule that covers that place (3.1, 3.4, 3.10, 3.12 or the cases below).
These are error **E2007**:

1. A statement or a top-level declaration starts with an operator token
   (`+ - * / % & | ^ ~ << >> == != < <= > >=`, `and`, `or`) or with `.` or `?`. This happens when an expression is
   broken before an operator instead of after it. This takes precedence over
   3.12 and 3.7, so `-a` alone on a line is E2007, and so is `-a = 1`
   (not E5008). (`&` here is already E1003, 2.10.)
   Reported at that token.
2. `NL` appears inside parentheses, brackets (those of a type included), or
   the braces of a struct literal. This happens when a line inside a list does not end with `,` or
   an operator. Reported at the first token after the line break, skipping
   comments; at the end of the file, at the position just after the last
   character.
3. A list — the arguments of a call or conversion, the values in the
   parentheses of a `case_value`, the parameters of a function, the elements of an array literal, the fields of a struct literal
   — whose closing bracket is on a later line than its opening bracket is
   **multi-line**. In a multi-line list, every element is followed by `,`,
   and the closing bracket is the first token on its line. A list with no
   elements is written on one line. Reported at the closing bracket.

Accepted:

```text
let total = sum(
    a,
    b,
)
let ok = a > 0 and
    b > 0
let d = a -
    -b
```

Rejected (E2007): `sum(` / `a,` / `b` / `)` on four lines (no `,` after `b`,
case 2), `[` / `1,` / `2]` and `[1, 2,` / `3]` (case 3), and a line that
starts with `and b > 0` (case 1).

**3.12** Expression statements. A statement that is an expression but neither
an assignment nor a call (`x`, `a + b`, `x == 1`, `(f(x))`, `f(x)?`,
`Shape.Circle(1.0)`) is error
**E2008**, reported at the first token of the statement. It applies only to a
statement followed by `NL` or the end of the file; otherwise the error at
the token after it is reported (3.10 case 3), so `a[0](1)` is E2001 at `(`
(3.2). There is no implicit return of a last expression: a value leaves a
function only through `return` or `?` (7.11). A call whose result is unused is E4017 (7.4).

Accepted: `print(a + b)`, `return x`.
Rejected: `a + b` (E2008), `(f(x))` (E2008).

**3.13** `if` and `match` are statements. The keyword `if` or `match` where an
expression is expected (`let x = if c {`, and `return match s {` on one line) is
error **E2009**, reported at that keyword. Declare `let x: T` and assign it in
every branch or arm (8.4), or return in each of them; for two values that are
both always evaluated, use `select(c, a, b)` (10.1).

Accepted: `let x = select(c, 1, 2)`.
Rejected: `let x = if c {`, `return if c {` and `let x = match s {` (E2009).

**3.14** Argument modes. `ref` or `mut` stands before the type of a parameter, and
`mut` before an argument of a call; neither stands anywhere else. An
argument for a `ref` parameter has no mark. Where E2001 would be reported at
a token `ref` or `mut`, the error is **E2010** instead, at the same token. The third mode, `move`, is in 26.2.

What follows `mut` in a call has the shape of an assignment target (3.7), so it is no `case_value`: an
identifier followed by any number of `.field` and `[index]`, with no
parentheses around the identifier or any prefix of the chain. Any other
expression is error **E5008**, reported at the first token after `mut`; this is a syntax
error (13.3). It is about the whole expression after `mut`, the longest the
grammar allows, so `f(mut a + b)` is E5008 at `a`. Where there is no
expression the grammar allows, or it has a syntax error in it, only that error
is reported: `f(mut)` is E2001 at `)`, and `f(mut (1 + ))` at the first `)`. A chain with the `.len` of an array, slice, list or string, or
of the rows of a pool or map, is E5008 as in 3.7: `f(mut b.rows.len)` is E5008 at `b`.

Accepted:

```text
fn heal(p: mut Player, amount: i32) {
    p.health += amount
}

fn heal_first(players: mut []Player) {
    heal(mut players[0], 10)
}
```

Rejected: `f(ref x)`, `let mut x = 0`, `fn f(mut p: Player) {}` and
`fn f() -> ref Player {` (E2010); `f(mut (x))`, `f(mut 1)` and `f(mut g(x))`
(E5008).

**3.15** Types with brackets. `[N]T` is an array, `[]T` a slice, `List[T]`
a list, `Option[T]` an option, `Result[T, E]` a result, `Pool[T]` a pool, `Map[K, V]` a map and
`Handle[T]` a handle. Where the grammar reads a `type`, the identifiers
`List`, `Option`, `Pool` and `Handle` are always
followed by `[`, one type and `]`, and `Result` and `Map` by `[`, two types with a `,`
between them and `]`. Any other identifier may be followed by `[`, one or more types with a `,` between them, and `]`: the type
arguments of a generic struct or union (24.2). There is no `,` before the `]`. The length in `[N]T` is an ordinary
expression: `[sizes[0]]i32` matches the grammar. The grammar lets
these types stand wherever a type can; where each may be used is in
section 5.

Accepted: `fn total(scores: ref []i32) -> i32 {`,
`fn find_near(near: mut List[i64]) {`,
`fn plan(bodies: ref Pool[Body], target: Handle[Body]) {`.
Rejected: `fn f(near: mut List) {` (E2001 at `)`),
`fn f(bodies: mut Pool) {` (E2001 at `)`),
`fn f(near: mut List<i64>) {` (E2001 at `<`), `fn f(p: Pair[]) {` (E2001
at `]`), `fn f() -> Result[i32] {` (E2001 at `]`).

**3.16** `arena` is a statement: a name, the capacity in bytes in parentheses,
and a block. It has no value and cannot stand outside a function.

Accepted:

```text
fn main() {
    arena frame(65536) {
        print(1)
    }
}
```

Rejected: `arena frame {` (E2001 at `{`), `let a = arena frame(64) {}` (E2001
at `arena`).

**3.17** Declarations of types. A `union` lists its cases, each on its own
line, without `,`: a name, and the type of its payload in parentheses if it has
one. A `type` declaration gives a name to a distinct type; `distinct` is never
left out, so `type Meters = f32` is E2001 at `f32`. Both stand only outside
functions, as a `struct` does.

Accepted:

```text
union Shape {
    Circle(f32)
    Nothing
}

type Meters = distinct f32

fn main() {}
```

Rejected: `Circle(f32),` as a case (E2006 at the `,`), `Box(f32, f32)` as a case
(E2001 at the `,`), and `type Meters = distinct f32` in a function (E2001 at
`type`).

**3.18** `match` is a statement: an expression, or `move` and a variable (26.2), and a body with arms. An arm is
a pattern and a block. A pattern has the shape of the value it matches: a name
with or without the name of its union before it, and a new name in parentheses
for the payload. Nothing else stands in a pattern, so a pattern inside another
one, a literal, a condition and `else` are errors. Which patterns are right is
in 7.10.

Accepted:

```text
match shape {
    Shape.Circle(r) {
        print(r)
    }
    Shape.Nothing {}
}
```

Rejected, as arms: `Some(Shape.Circle(r)) {` (E2001 at the `.`), `1 {` and `else {` (E2001),
`Some(x) if x > 0 {` (E2004 at `if`, 3.4), `Some() {` (E2001 at the `)`).

**3.19** `defer` stands before one call. `defer {` and `defer x = 1` are E2001, at the `{` and the
`=`.

Accepted: `defer print("done")`. Rejected: `defer ok_or(a, b)?` (E2001 at the
`?`), `defer file.close()` (E2002, 3.2).

**3.20** `?` stands after a complete operand and ends it: only one may follow,
and neither `.field` nor `[index]` stands after it. A value that is used further is
given a name or stands in parentheses.

Accepted: `let tile = read_tile(text, at)?`, `let n = a + b?` (which is
`a + (b?)`), `let n = (find(a)?).count`.
Rejected: `let n = find(a)?[0]` (E2001 at the `[`), `let n = find(a)?.count`
(E1003, 2.10), `let n = c ? 1 : 2` (E2001 at the `1`) and `let n = c ? a : b`
(E2001 at the `a`, 3.10 case 3).

**3.21** An external function is declared outside functions by `extern`, its
name in C as a string literal, and the head of a function without a body. Which
modes and types its parameters may have is in 27.1.

Accepted: `extern "InitWindow" fn init_window(width: i32, height: i32)`.
Rejected: `extern fn init_window()` (E2001 at `fn`), and a `{` after the head
(E2001 at the `{`).

**3.22** `soa` stands directly before an array type or a slice type, and nowhere
else. It belongs to that one `[N]` or `[]`: in `soa [4][8]Tile` the element type
is `[8]Tile`, and in `[4]soa [8]Tile` it is `soa [8]Tile`. Which element types
are right is in 21.1. After `ref` or `mut`, `soa` begins the type of the
parameter: `mut soa []Tile`.

Accepted: `var tiles: soa [64]Tile = zeroed()`,
`fn step(tiles: mut soa []Tile) {`.
Rejected (E2001): `soa struct Tile {` (at `soa`), `var t: soa Tile` (at `Tile`),
`var t: soa List[Tile]` and `var t: soa Pool[Tile]` (at the name),
`var t: soa soa [4]Tile` (at the second `soa`), `let t = soa [a, b]` (at `soa`).
Rejected: `fn step(tiles: soa mut []Tile) {` (E2010 at `mut`, 3.14).

**3.23** Module names in the grammar. `qual` is read exactly where an identifier that is a module name of the file (23.4) is
followed by `.`, and only at the start of a `type`, a `pattern`, or an operand; after `defer` and `mut` too. So `score.total(1)` with
`import score` is a call, `score.total(1).x` is a field of its result, and `p.score.total(1)` is E2002 at the second `.`. The imports stand
before everything else, so a file alone settles how it is read. An `import` and its name stand on one line; a name on a later line is
error **E2006**, at the name.

`List`, `Option`, `Result`, `Pool`, `Map` and `Handle` have their own forms (3.15) only where no `qual` stands before them. So
`score.List` and `score.List[i32]` both name a declaration `List` of `score`, which cannot exist (E3001).

Where 3.7 and 3.14 speak of the identifier at the start of a target, a `qual` may stand before it. Every other rule about targets
holds unchanged: a global constant of another module is a root that cannot be changed, as one of this file is.

`pub` stands directly before a top-level declaration other than an import, once.

Accepted: `pub fn total() -> i64 {`, `pub let limit = 3`, `match level.Shape.Nothing {`.
Rejected: `pub import score` (E2001 at `import`), `pub pub fn f() {}` (E2001 at the second `pub`), `pub let x = 1` in a function (E2001
at `pub`), `score.limit = 3` with `pub let limit = 1` in `score` (E5003 at `score`), `score.values.len = 0` with an array `values` there (E5008 at
`score`), and `import` with `score` on the next line (E2006 at `score`).
