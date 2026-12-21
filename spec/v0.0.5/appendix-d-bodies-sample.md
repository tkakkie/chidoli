# Appendix D. Bodies sample

The v0.0.4 sample. It must compile and run, and `chidoli fmt --check` must
accept it. Bodies are spawned and removed through a command buffer, and a body
whose parent is gone is removed too. It prints `0`, `0`, `1`, `1`, `1`, `0`,
`2` and `the ship is gone`.

```text
struct Body {
    x: i64
    life: i64
    parent: Option[Handle[Body]]
}

union Command {
    Spawn(Body)
    Remove(Handle[Body])
}

let capacity: i64 = 64

fn age_all(rows: mut []Body) {
    for i in 0..rows.len {
        rows[i].life -= 1
    }
}

fn is_root(body: Body) -> bool {
    match body.parent {
        Some(p) {
            return false
        }
        None {
            return true
        }
    }
}

fn parent_gone(bodies: ref Pool[Body], body: Body) -> bool {
    match body.parent {
        Some(p) {
            match get(bodies, p) {
                Some(parent) {
                    return false
                }
                None {
                    return true
                }
            }
        }
        None {
            return false
        }
    }
}

// Queues the removal of each body whose life ran out or whose parent is
// gone. A root body sheds a piece when its life reaches 4.
fn plan(bodies: ref Pool[Body], commands: mut List[Command]) {
    for i in 0..bodies.rows.len {
        let body = bodies.rows[i]
        if body.life <= 0 or parent_gone(bodies, body) {
            append(mut commands, Command.Remove(handle_at(bodies, i)))
        } else if body.life == 4 and is_root(body) {
            append(mut commands, Command.Spawn(Body{x: body.x, life: 2, parent: None}))
        }
    }
}

// Applies the commands at the end of a frame; returns how many bodies went.
fn apply(bodies: mut Pool[Body], commands: ref List[Command]) -> i64 {
    var removed: i64 = 0
    for i in 0..commands.len {
        match commands[i] {
            Command.Spawn(body) {
                let piece = insert(mut bodies, body)
            }
            Command.Remove(h) {
                match remove(mut bodies, h) {
                    Some(body) {
                        removed += 1
                    }
                    None {}
                }
            }
        }
    }
    return removed
}

fn main() {
    arena world(65536) {
        var bodies: Pool[Body] = alloc_pool(mut world, capacity)
        let ship = insert(mut bodies, Body{x: 0, life: 3, parent: None})
        let gun = insert(mut bodies, Body{x: 1, life: 9, parent: Some(ship)})
        let sight = insert(mut bodies, Body{x: 2, life: 9, parent: Some(gun)})
        let rock = insert(mut bodies, Body{x: 5, life: 9, parent: None})
        for frame in 0..6 {
            arena memory(8192) {
                var commands: List[Command] = alloc_list(mut memory, capacity)
                age_all(mut bodies.rows)
                plan(bodies, mut commands)
                print(apply(mut bodies, commands))
            }
        }
        print(bodies.rows.len)
        match get(bodies, ship) {
            Some(body) {
                print(body.life)
            }
            None {
                print("the ship is gone")
            }
        }
    }
}
```
