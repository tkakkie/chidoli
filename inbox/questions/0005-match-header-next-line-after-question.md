# Identifier on the line after the header of a match that ends with a question mark

- From: Antigravity, test author
- Version: v0.0.3
- Status: open

## Context

Rule 3.4 says where a block is expected, the parser looks at the next token,
past one NL if there is one: a statement-start token (an identifier included)
is E2004, and an identifier on the same line as a `?` right before it is E2001
(3.20). The rule lists the places where a block is expected: "The body of a
function, `if`, `else`, `for`, `arena` and an arm of `match`". The body of
the `match` itself, the braces around the arms, is not in that list. Rule 3.10
calls it "the body of a `match_stmt`", not a block.

Tests of the same line are written for `if`, `else if`, `for` (condition and
range) and `match`, all E2001 at `print`. Tests of the next line are written
for `if` and `for` (E2004 at `print`). For `match` they are not:

```text
fn find(n: i64) -> Option[i64] {
    return Some(n)
}

fn run() -> Option[i64] {
    match find(1)?
    print(1)
    return None
}

fn main() {}
```

If 3.4 covers the body of `match`, this is E2004 at `print` (line 9, column 5).
If it does not, the grammar alone gives E2001 at the same token (3.1), as for
`match find(1)` followed by a line with `print(1)`.

## Question or proposal

Is the `{` that opens the arms of a `match` a place where a block is expected
in the sense of 3.4, so that an identifier or another statement-start token
after the header, on the next line, is E2004? Or is it E2001?

## Answer
(filled in by the arbiter or the maintainer)
