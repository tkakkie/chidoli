package main

import (
	"bytes"
	"fmt"
	"testing"
)

func TestColumnArenaRequestBeyondArrayTypeLimit(t *testing.T) {
	const source = `struct Tile {
    kind: u8
    height: f32
    links: [2]u16
}

fn main() {
    arena a(%d) {
        let prefix: []u8 = alloc_zeroed(mut a, 1)
        var tiles: soa []Tile = alloc_zeroed(mut a, %d)
        tiles[tiles.len - 1].links[1] = 17
        print(tiles[tiles.len - 1].links[1])
        let empty: soa []Tile = alloc_zeroed(mut a, 0)
        print(empty.len)
    }
}
`
	// 1 byte plus alignment to 4, then 1,864,136 elements in 16,777,224 bytes.
	runProgram(t, fmt.Sprintf(source, 16_777_228, 1_864_136), "17\n0\n", "", "--sanitize")
	runProgram(t, fmt.Sprintf(source, 16_777_227, 1_864_136), "", "R0503", "--sanitize")
	runProgram(t, fmt.Sprintf(source, 64, int64(1<<63-1)), "", "R0503", "--sanitize")
}

func TestColumnBorrowAndValueCodegen(t *testing.T) {
	runProgram(t, `struct Tile {
    kind: u8
    links: [2]u16
}

fn pick(mark: i64) -> i64 {
    print(mark)
    return 0
}

fn set_link(link: mut u16, kind: ref u8) {
    link = u16(kind)
}

fn update(tiles: mut soa []Tile) {
    set_link(mut tiles[pick(1)].links[pick(2)], tiles[1].kind)
    tiles[pick(3)] = copy(tiles[pick(4)])
    print(tiles[0].links[0])
}

fn make() -> soa [2]Vec3 {
    return filled(Vec3{x: 1.0, y: 2.0, z: 3.0})
}

fn inspect(v: ref Vec3) {
    print(v.z)
}

fn main() {
    var tiles: soa [2]Tile = filled(Tile{kind: 9, links: [0, 0]})
    update(mut tiles)
    print(tiles[0].links[0])
    print(make()[0].x)
    print(make()[0].yx.x)
    inspect((make()[1]))
}
`, "1\n2\n3\n4\n9\n9\n1\n2\n3\n", "", "--sanitize")
}

func TestColumnCheckNotices(t *testing.T) {
	const source = `struct Tile {
    kind: u8
    height: f32
    links: [2]u16
}

fn main() {
    var tiles: soa [3]Tile = zeroed()
    let dup: soa [1 + 2]Tile = copy(tiles)
    let empty: soa [0]Tile = zeroed()
    let vectors: soa [2]Vec2 = zeroed()
    print(dup[clock_ns()].kind)
    print(dup[0].kind)
}
`
	const want = `a.chi:1:8: struct Tile: size 12, alignment 4, padding 3
a.chi:2:5:   field kind: offset 0, size 1
a.chi:3:5:   field height: offset 4, size 4
a.chi:4:5:   field links: offset 8, size 4
a.chi:8:16: soa [3]Tile: size 28, alignment 4, padding 1
a.chi:8:16:   column kind: offset 0, size 3
a.chi:8:16:   column height: offset 4, size 12
a.chi:8:16:   column links: offset 16, size 12
a.chi:9:32: copy of 28 bytes
a.chi:10:16: soa [0]Tile: size 3, alignment 1, padding 0
a.chi:10:16:   column kind: offset 0, size 1
a.chi:10:16:   column height: offset 1, size 1
a.chi:10:16:   column links: offset 2, size 1
a.chi:11:18: soa [2]Vec2: size 16, alignment 4, padding 0
a.chi:11:18:   column x: offset 0, size 8
a.chi:11:18:   column y: offset 8, size 8
a.chi:12:14: bounds check
`
	opts, err := parseOptions([]string{"check", "--layout", "--checks", "a.chi"})
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := checkSource(opts, []byte(source), &stdout, &stderr); code != 0 || stdout.String() != want || stderr.Len() != 0 {
		t.Fatalf("exit %d, stderr %q, stdout:\n%s\nwant:\n%s", code, &stderr, &stdout, want)
	}
}
