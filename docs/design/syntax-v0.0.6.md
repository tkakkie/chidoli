# Syntax of v0.0.6

v0.0.6 brings modules, generics, a map, resource types with moves, and C
functions that take pointers ([`roadmap.md`](roadmap.md)). This page fixes the
forms that [`syntax.md`](syntax.md), [`runtime.md`](runtime.md) and
[`safety.md`](safety.md) leave open. The scope of their rules, what is left out
and the alternatives not taken are in
[`syntax-v0.0.6-rules.md`](syntax-v0.0.6-rules.md). Error codes belong to the
specification.

## The main forms in one program

It reads a level from a file and removes chosen rows from two pools of
different types with one function. With the bytes `E.C.E` and a line feed in `level.txt`, it prints `1`,
`0`, `4` and `2`.

`level.chi`, which reaches the file through C:

```text
pub union LoadError {
    NotFound
    TooLong
}

resource File

extern "level_open" fn open_file(path: ref str) -> Option[File]

extern "level_read" fn read_file(file: mut File, out: mut []u8) -> i64

extern "level_close" fn close_file(file: move File)

// Reads the file into `out` and returns how many bytes it has.
pub fn load(path: ref str, out: mut []u8) -> Result[i64, LoadError] {
    var file = ok_or(open_file(path), LoadError.NotFound)?
    defer close_file(move file)
    let count = read_file(mut file, mut out)
    if count >= out.len {
        return Err(LoadError.TooLong)
    }
    return Ok(count)
}
```

`pools.chi`, which knows no type of the program:

```text
// Removes each row whose mark in `keep` is false, from the last to the first.
pub fn retain[T](pool: mut Pool[T], keep: ref []bool) {
    assert(keep.len == pool.rows.len)
    for i in 0..keep.len {
        let at = keep.len - 1 - i
        if not keep[at] {
            let h = handle_at(pool, at)
            let gone = remove(mut pool, h)
        }
    }
}
```

`main.chi`, the file that is given to the command:

```text
import level
import pools

struct Enemy {
    x: i64
    hp: i64
}

struct Coin {
    x: i64
}

fn count_byte(seen: mut Map[u8, i64], b: u8) {
    match get(seen, b) {
        Some(n) {
            let old = put(mut seen, b, n + 1)
        }
        None {
            let old = put(mut seen, b, 1)
        }
    }
}

fn play(text: ref []u8, count: i64) {
    arena world(65536) {
        var enemies: Pool[Enemy] = alloc_pool(mut world, 16)
        var coins: Pool[Coin] = alloc_pool(mut world, 16)
        var seen: Map[u8, i64] = alloc_map(mut world, 16)
        for i in 0..count {
            let b = text[i]
            count_byte(mut seen, b)
            if b == 69 {
                let h = insert(mut enemies, Enemy{x: i, hp: i % 3})
            } else if b == 67 {
                let h = insert(mut coins, Coin{x: i})
            }
        }
        var alive: []bool = alloc_zeroed(mut world, enemies.rows.len)
        for i in 0..enemies.rows.len {
            alive[i] = enemies.rows[i].hp > 0
        }
        var left: []bool = alloc_zeroed(mut world, coins.rows.len)
        for i in 0..coins.rows.len {
            left[i] = coins.rows[i].x > 2
        }
        pools.retain(mut enemies, alive)
        pools.retain(mut coins, left)
        print(enemies.rows.len)
        print(coins.rows.len)
        print(seen.keys.len)
        print(seen.values[1])
    }
}

fn main() {
    var text: [64]u8 = zeroed()
    match level.load("level.txt", mut text) {
        Ok(count) {
            play(text, count)
        }
        Err(error) {
            match error {
                level.LoadError.NotFound {
                    print("no level")
                }
                level.LoadError.TooLong {
                    print("the level is too long")
                }
            }
        }
    }
}
```

## The forms

### 1. Modules

- **One file is one module**, and its name is the name of the file. `import
  level` names `level.chi` in the directory of the file given to the command.
  Imports stand first in a file, one on each line. The name of a file that is
  imported is written in `snake_case`; that of the file given to the command
  is free. There are no subdirectories yet.
- **A name of another module is always written with the module**:
  `level.load(...)`, `level.LoadError`, `level.LoadError.NotFound`. There is no
  import of single names and no second name for a module, so a line says where
  each name comes from.
- **`pub`** before `fn`, `extern`, `struct`, `union`, `resource`, `type` or a
  global `let` makes it visible to other modules; without it, it is private.
  The fields of a visible struct and the cases of a visible union are visible.
- An imported name follows the rule of `syntax.md` that a visible name is not
  declared again: a file that imports `level` has no variable `level`.
- Modules do not import each other in a circle. `main` stands only in the file
  given to the command.

`level.load(...)` is not method syntax: what stands before the dot is an
imported module, which the imports at the top of the file tell.

### 2. Generics

- `fn retain[T](...)`, `struct Pair[A, B] {`, `union Tree[T] {`: type
  parameters stand in square brackets after the name, in `PascalCase`.
- **Type arguments are written in types only**: `Pair[i32, f32]`. A call, a
  literal and a case never have them: `pools.retain(mut enemies, alive)`,
  `Pair{first: a, second: b}`. They follow from the arguments, or for a literal
  or a case also from the context, as for `Some(x)`. So each type parameter of
  a function stands in the type of a parameter.
- A type argument is a value type. The one exception is a resource in the
  built-in `Option` and `Result` (4).
- **The body is checked once, where it is written, and then holds for every
  `T`.** Only limits that depend on the size of a type are checked for each
  use. The body can store, pass, return and
  `copy` a `T`, but not add, compare or print one, or name a field of it. So an
  error in a generic function is found where the function is written, never where it is used.
- A `T` may contain an array, so for copies it always counts as if it did:
  `let a = copy(items[i])`. The same holds for each type that contains a `T`,
  such as `Option[T]`, and `copy` then fits every use of the function.

### 3. A map

`Map[K, V]` is a view into an arena, as a list is, with a fixed capacity.

| Written as | Result | Meaning |
| --- | --- | --- |
| `alloc_map(mut a, capacity)` | `Map[K, V]` | An empty map; the type comes from the context |
| `put(mut m, k, v)` | `Option[V]` | Stores `v` under `k`; gives the value that was there. Stops if a new key finds no room |
| `get(m, k)` | `Option[V]` | A copy of the value |
| `remove(mut m, k)` | `Option[V]` | Removes the key and gives its value. The last entry moves into the hole |
| `m.keys`, `m.values` | `[]K`, `[]V` | The entries as rows, in the order in which the keys came until one is removed. Used as the rows of a pool are: `m.keys[i]`, `m.keys.len`, or whole as an argument; never in a variable. `keys` is read only |

- A key is an integer, a `bool`, a `Handle`, or a distinct type of an integer
  or a `bool`. The order of the rows never depends on how keys are hashed.
- `clear(mut m)` empties it, as a list.

### 4. Resources and moves

- `resource File` declares a type whose values come from C and go back to C.
  It has no fields: for Chidoli it is one opaque pointer.
- **A resource is ended exactly once on every path.** Forgetting it, ending it
  twice and using it afterwards are compile errors.
- **`move`** is an argument mode beside `ref` and `mut`: `file: move File`
  takes the resource over. As with `mut`, the word stands at the call too:
  `close_file(move file)`. A parameter of a resource type always has a mode.
- **`move` stands before the name of a variable, wherever it gives its resource
  away, and nowhere else**: as an argument, in `let b = move a`,
  `return move file`, `Some(move file)`, `ok_or(move found, e)` and
  `match move found {`. A call or a constructor needs none:
  `match open_file(path) {`. Before `?` stands a call, never a variable.
- **Only an owner can give a resource away**: a variable, the payload of a
  `match`, or a `move` parameter. What a function got as `ref` or `mut` is
  lent, so it neither ends it nor has to.
- A variable that is moved in a statement appears nowhere else in that
  statement, as one passed as `mut`.
- `defer close_file(move file)` counts as the end of `file` when the block is
  left. Until then `file` can be passed as `ref` or `mut`, but not moved.
- A resource stands in a variable, a parameter, a result, an `Option[File]` or
  as the first type of a `Result[File, E]`, and nowhere else. These two do not
  nest, and are resources themselves.
- A stop ends no resource; the operating system takes back what the process had.

### 5. C functions with pointers

| Parameter | What C gets |
| --- | --- |
| `p: ref T`, `p: mut T` | `const T *`, `T *` |
| `xs: ref []T`, `xs: mut []T` | A pointer and an `int64_t` with the length |
| `s: ref str` | `const uint8_t *` and an `int64_t`; no byte 0 at the end |
| `f: ref File`, `f: mut File`, `f: move File` | `const struct File *`, `struct File *`, `struct File *` |

- `T` is a number, a vector, or a distinct type, array or struct made of
  these; arrays have at least one element, and structs are not generic. With
  `ref` it may also hold `bool`. C would otherwise have to know which bytes are
  a valid union.
- A result is a number, a `bool`, or `Option[File]`, where a null pointer is
  `None`. Opening can fail, so a resource never comes from C without `Option`.
- Two promises of the C code, beside today's (10.9 of v0.0.5): it uses a
  pointer only during the call, except the one of a resource; and each
  resource it returns is a new one, which no other living resource shares and
  which stays valid until it is moved into C, whatever is lent to C before.
- `chidoli check --c-header game.chi` prints the C declarations of these
  functions and of the structs they name, so that the C file cannot quietly
  have another layout.

`import` and `pub` are reserved already. `resource` and `move` become keywords;
`Map`, `alloc_map` and `put` become predeclared names.
