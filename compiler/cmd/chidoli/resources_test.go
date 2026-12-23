package main

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"
)

// 26.6, 26.7 and 27.1–27.5. Reuse the very same pointer after a
// deferred close, with a failed open in between.
func TestResourceCalls(t *testing.T) {
	bin := testCLI(t)
	linkDir(t)
	const src = `resource File

extern "acquire" fn acquire(path: ref str) -> Option[File]

extern "peek" fn peek(file: ref File) -> i64

extern "read_bytes" fn read_bytes(file: mut File, bytes: mut []u8) -> i64

extern "release" fn release(file: move File)

fn try_read(path: ref str) -> Result[i64, i64] {
    var file = ok_or(acquire(path), 42)?
    defer release(move file)
    var bytes: [4]u8 = zeroed()
    print(peek(file))
    print(read_bytes(mut file, mut bytes))
    print(bytes[1])
    return Ok(peek(file))
}

fn run(path: ref str) {
    match try_read(path) {
        Ok(n) {
            print(n)
        }
        Err(e) {
            print(e)
        }
    }
}

fn main() {
    run("abc")
    run("")
    run("x")
}
`
	testFile(t, "file.c", `#include <stdint.h>
struct File { int64_t x; };
static struct File f;
struct File *acquire(const uint8_t *p, int64_t n) {if (!n) return 0; f.x = *p; return &f;}
int64_t peek(const struct File *p) {return p->x;}
int64_t read_bytes(struct File *p, uint8_t *b, int64_t n) {b[1] = 255; p->x++;return n;}
void release(struct File *p) {p->x=0;}
`, 0600)
	const want = "97\n4\n255\n98\n42\n120\n4\n255\n121\n"
	const lines = `call acquire x616263 = #1
call peek #1 = 97
call read_bytes #1 x00000000 = 4 x00ff0000
call peek #1 = 98
call release #1 =
call acquire x = none
call acquire x78 = #2
call peek #2 = 120
call read_bytes #2 x00000000 = 4 x00ff0000
call peek #2 = 121
call release #2 =
`
	runProgram(t, src, want, "", "--link", "file.c", "--sanitize")
	recordRun(t, bin, src, 0, want, "", "--link", "file.c", "--record", "r")
	requireFileContents(t, "r", header(src)+lines)
	recordRun(t, bin, src, 0, want, "", "--replay", "r")
	for _, tc := range []struct{ from, to, printed string }{
		{"= #1", "= #2", ""},
		{"peek #1", "peek #2", ""},
		{"= 4 x00ff0000", "= 4 x00ff00", "97\n"},
		{"= 4 x00ff0000", "= 4 x00ff000000", "97\n"},
		{"= 4 x00ff0000", "= 4 #1 x00ff0000", "97\n"},
		{"= #2", "= #1", "97\n4\n255\n98\n42\n"},
	} {
		testFile(t, "bad", header(src)+strings.Replace(lines, tc.from, tc.to, 1), 0600)
		recordRun(t, bin, src, 101, tc.printed, "stop[R0601]", "--replay", "bad")
	}
}

// 26.7 and 27.4. Grow the live pointer table, move an owner through
// Result and return the same address from C as a new owner.
func TestResourceRecordMoves(t *testing.T) {
	bin := testCLI(t)
	linkDir(t)
	testFile(t, "items.c", `struct Item { int n; };
static struct Item items[41];
static int next;
static struct Item *recycled;
struct Item *take(void) {
    if (!recycled) return &items[next++];
    struct Item *p = recycled;
    recycled = 0;
    return p;
}
struct Item *replace(struct Item *p) { return p; }
void discard(struct Item *p) { recycled = p; }
`, 0600)
	var src, lines strings.Builder
	src.WriteString(`extern "take" fn take() -> Option[Item]

resource Item

extern "replace" fn replace(x: move Item) -> Option[Item]

extern "discard" fn discard(x: move Item)

fn wrap(x: move Item) -> Result[Item, i64] {
    return Ok(move x)
}

fn work() -> Option[i64] {
`)
	for i := 1; i <= 41; i++ {
		// Reuse #20 before the next growth. Rehashing reverses the
		// bucket, so a stale entry would hide #21 at deferred discard.
		if i == 20 {
			src.WriteString("    let early = take()?\n    discard(move early)\n")
			lines.WriteString("call take = #20\ncall discard #20 =\n")
			continue
		}
		fmt.Fprintf(&src, "    let a%d = take()?\n    defer discard(move a%d)\n", i, i)
		fmt.Fprintf(&lines, "call take = #%d\n", i)
	}
	src.WriteString(`    let extra = take()?
    match wrap(move extra) {
        Ok(x) {
            match replace(move x) {
                Some(y) {
                    discard(move y)
                }
                None {}
            }
        }
        Err(e) {}
    }
    return Some(1)
}

fn main() {
    match work() {
        Some(n) {
            print(n)
        }
        None {}
    }
}
`)
	lines.WriteString("call take = #42\ncall replace #42 = #43\ncall discard #43 =\n")
	for i := 41; i > 0; i-- {
		if i == 20 {
			continue
		}
		fmt.Fprintf(&lines, "call discard #%d =\n", i)
	}
	source := src.String()
	recordRun(t, bin, source, 0, "1\n", "", "--link", "items.c", "--record", "r")
	requireFileContents(t, "r", header(source)+lines.String())
	recordRun(t, bin, source, 0, "1\n", "", "--replay", "r")
}

// Loading an unrelated module must preserve the legacy external diagnostic.
func TestResourceFreeExternal(t *testing.T) {
	const src = "import a\n\nextern \"read\" fn read(n: ref i32)\n\nfn main() {}\n"
	path := writeModules(t, map[string]string{"a": "pub let number = 1\n"})
	_, d, err := loadProgram(path, []byte(src), nil)
	if err != nil || d == nil || d.Code != "E2010" || d.Line != 3 || d.Column != 26 {
		t.Fatalf("diagnostic %v, error %v", d, err)
	}
}

// 23.5, 26.7, 27.5. Module chdu's resource must not meet the
// ordinary struct File in the main module.
func TestResourceModuleTag(t *testing.T) {
	const src = `import chdu

struct File {
    n: i64
}

extern "inspect" fn inspect(file: ref chdu.File)

fn finish(file: move chdu.File) {
    inspect(file)
    chdu.close_file(move file)
}

fn main() {
    match chdu.open_file() {
        Some(file) {
            finish(move file)
        }
        None {}
    }
}
`
	path := writeModules(t, map[string]string{"main": src, "chdu": `pub resource File

pub extern "open_file" fn open_file() -> Option[File]

pub extern "close_file" fn close_file(file: move File)
`})
	var c bytes.Buffer
	_, d, err := sourceToC(options{source: path}, []byte(src), func() (io.Writer, error) { return &c, nil })
	if d != nil || err != nil {
		t.Fatalf("%v %v", d, err)
	}
	for _, want := range []string{"typedef struct chdu_File chd_resource__chdu_chdu__File;", "typedef struct chdu__File {", "const chd_resource__chdu_chdu__File *", "chdu_chdu__File chdu_file;", "chdu_chdu__File e1;"} {
		if !strings.Contains(c.String(), want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(c.String(), "struct chdu_File {") || strings.Contains(c.String(), "chdu_chdu__File * chdu_file;") {
		t.Fatal("defined opaque tag or used a double pointer")
	}
}

// 27.4. Mutated words follow the return value. Exercise buffer
// boundaries, byte order, canonical NaNs, and the empty slice.
func TestResourceByteWords(t *testing.T) {
	bin := testCLI(t)
	linkDir(t)
	const src = `resource Node

extern "make_node" fn make_node(x: mut i32) -> Option[Node]

extern "use_node" fn use_node(n: move Node, xs: mut []f32, empty: ref []u8)

fn main() {
    var x: i32 = 1
    match make_node(mut x) {
        Some(n) {
            var data: [3000]f32 = zeroed()
            let empty: [0]u8 = []
            use_node(move n, mut data, empty)
            print(x)
            print(data[2999])
        }
        None {}
    }
}
`
	testFile(t, "n.c", `#include <stdint.h>
#include <math.h>
struct Node { int n; };
struct Node *make_node(int32_t *x) {
    static struct Node n;
    *x = -2;
    return &n;
}
void use_node(struct Node *n, float *p, int64_t len, const uint8_t *e, int64_t count) {
    p[0] = -NAN;
    p[len - 1] = 1.5f;
}
`, 0600)
	recordRun(t, bin, src, 0, "-2\n1.5\n", "", "--link", "n.c", "--record", "r")
	want := header(src) + "call make_node x01000000 = #1 xfeffffff\ncall use_node #1 x" + strings.Repeat("00000000", 3000) + " x = x0000c07f" + strings.Repeat("00000000", 2998) + "0000c03f\n"
	requireFileContents(t, "r", want)
	recordRun(t, bin, src, 0, "-2\n1.5\n", "", "--replay", "r")
	testFile(t, "bad", strings.Replace(want, "0000c07f", "0100c07f", 1), 0600)
	recordRun(t, bin, src, 101, "", "stop[R0601]", "--replay", "bad")
}
