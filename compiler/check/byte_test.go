package check

import "testing"

// Rules 31.2 and 31.3.
func TestByteLiteralTyping(t *testing.T) {
	const declarations = `type Key = distinct u8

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

`
	for _, tc := range []struct {
		code, source string
		global       bool
	}{
		{"", `let x = b - '0'`, false},
		{"", `let x: u8 = '0' + 9`, false},
		{"", `let x = i64(b - '0')`, false},
		{"", `let x = i64('0')`, false},
		{"", `let x = ~'a'`, false},
		{"", `let x = Key('w')`, false},
		{"", `for c in 'a'..'z' {}`, false},
		{"", `let x = a['A']`, false},
		{"", `print('A')`, false},
		{"", `let x: u8 = value_or(Some(1), 'A')`, false},
		{"", `let wall = '#'`, true},
		{"", `let after_z: u8 = 'z' + 1`, true},
		{"", `var seen: ['~' + 1]bool = zeroed()`, false},
		{"E4001", `let n: i64 = @'0'`, false},
		{"E4001", `let k: Key = @'w'`, false},
		{"E4004", `let x = '0' + @300`, false},
		{"E4002", `let x = @-'a'`, false},
		{"E4014", `let x = @u8('0')`, false},
		{"E4001", `let x = b == @"#"`, false},
		{"E7001", `let sum = 'z' @+ 134`, true},
	} {
		t.Run(tc.source, func(t *testing.T) {
			source := declarations + "fn main() {\n    let b: u8 = 60\n    var a: [128]u8 = zeroed()\n    " + tc.source + "\n}\n"
			if tc.global {
				source = declarations + tc.source + "\n\nfn main() {}\n"
			}
			if tc.code == "" {
				if d := Check(parse(t, source)); d != nil {
					t.Fatal(d.Format("byte.chi"))
				}
				return
			}
			source, at := marked(t, source)
			if d := Check(parse(t, source)); d == nil || d.Code != tc.code || d.Position != at {
				t.Fatalf("got %+v, want %s at %+v", d, tc.code, at)
			}
		})
	}
}
