package main

import "testing"

// Rules 31.1–31.3 exercise the same u8 paths as a typed variable.
func TestByteLiteralsBuildAndRun(t *testing.T) {
	const source = `type Key = distinct u8
let wall = '#'
let after_z: u8 = 'z' + 1

fn value_or[T](option: Option[T], other: T) -> T {
    match copy(option) {
        None {
            return copy(other)
        }
        Some(value) {
            return copy(value)
        }
    }
}

fn comma() -> u8 {
    return ','
}

fn main() {
    let b: u8 = 57
    print(b - '0')
    print('0' + 9)
    print(i64(b - '0'))
    print(i64('0'))
    print(~'a')
    print(u8(Key('w')))
    var last = ' '
    for c in 'a'..'z' {
        last = c
    }
    print(last)
    var a: [128]u8 = zeroed()
    a['A'] = 'A'
    print(a['A'])
    print('A')
    print(value_or(Some(1), 'A'))
    print(wall)
    print(after_z)
    var seen: ['~' + 1]bool = zeroed()
    print(seen.len)
    let quote = '\''
    if quote == '\'' {
        let separator = ';'  // The semicolon is the byte value.
        print(separator)
    }
    print(select(true, '"', 0))
    print(comma())
    print('\n')
    print('\t')
    print('\\')
    arena storage(128) {
        var m: Map[u8, u8] = alloc_map(mut storage, 1)
        let inserted = put(mut m, 'k', 'v')
        print(value_or(get(m, 'k'), '?'))
    }
}
`
	const output = "9\n57\n9\n48\n158\n119\n121\n65\n65\n1\n35\n123\n127\n59\n34\n44\n10\n9\n92\n118\n"
	runProgram(t, source, output, "", "--sanitize")
}

func TestByteLiteralOverflowCheck(t *testing.T) {
	const source = "fn main() {\n    print('z' + 134)\n}\n"
	if got, want := listedChecks(t, source), "a.chi:2:15: overflow check\n"; got != want {
		t.Fatalf("check --checks gave %q, want %q", got, want)
	}
	runProgram(t, source, "", "R0101", "--sanitize")
}
