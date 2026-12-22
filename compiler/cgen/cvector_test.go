package cgen

import (
	"regexp"
	"strings"
	"testing"
)

// 22.8 and 6.18. Check the order and identity of operand and result
// temporaries without depending on their assigned numbers.
func TestVectorCOperators(t *testing.T) {
	code := translateConstantData(t, `fn pick() -> i64 {
    return 0
}

fn factor() -> f32 {
    return 2.0
}

fn main() {
    var items: [1]Vec2 = zeroed()
    let v = 2.0 * items[0]
    items[pick()] /= factor()
    print(v.x)
}
`)
	const tmp = `(chdt_[0-9a-z]+)`
	match := func(pattern string) []string {
		t.Helper()
		m := regexp.MustCompile(pattern).FindStringSubmatch(code)
		if m == nil {
			t.Fatalf("generated C does not match %s:\n%s", pattern, code)
		}
		return m
	}
	mul := match(`float ` + tmp + ` = 0x1p\+01f;.*?chd_vec2 ` + tmp +
		` = chdu_items\.e\[[^\]]+\]; chd_vec2 ` + tmp + `; ` +
		tmp + `\.x = ` + tmp + ` \* ` + tmp + `\.x; ` +
		tmp + `\.y = ` + tmp + ` \* ` + tmp + `\.y;`)
	if mul[3] != mul[4] || mul[3] != mul[7] || mul[1] != mul[5] || mul[1] != mul[8] ||
		mul[2] != mul[6] || mul[2] != mul[9] {
		t.Fatal("multiplication does not use the same operand and result temporaries for both components")
	}
	div := match(`int64_t ` + tmp + ` = chdu_pick\(\);.*?float ` + tmp + ` = chdu_factor\(\);.*?chd_vec2 ` +
		tmp + ` = chdu_items\.e\[` + tmp + `\]; chd_vec2 ` + tmp + `; ` +
		tmp + `\.x = ` + tmp + `\.x / ` + tmp + `; ` +
		tmp + `\.y = ` + tmp + `\.y / ` + tmp + `; chdu_items\.e\[` + tmp + `\] = ` + tmp + `;`)
	if div[1] != div[4] || div[1] != div[12] || div[2] != div[8] || div[2] != div[11] ||
		div[3] != div[7] || div[3] != div[10] || div[5] != div[6] || div[5] != div[9] || div[5] != div[13] {
		t.Fatal("compound assignment does not reuse its evaluated place, operands and result")
	}
	for _, fn := range []string{"pick", "factor"} {
		if n := strings.Count(code, " = chdu_"+fn+"();"); n != 1 {
			t.Errorf("%s evaluated %d times", fn, n)
		}
	}
}

func TestVectorCBuiltinsAndSwizzles(t *testing.T) {
	code := translateConstantData(t, `fn make_vec() -> Vec3 {
    return zeroed()
}

fn main() {
    let a = make_vec()
    let b = make_vec().zyx
    let d = dot(a, b)
    let c = cross(a, b)
    print(sqrt(d))
    print(sqrt(2.0))
    print(c.x)
}
`)
	const tmp = `chdt_[0-9a-z]+`
	for _, pattern := range []string{
		`chd_vec3 ` + tmp + ` = chdu_make_vec\(\);.*?chd_vec3 ` + tmp + `; ` +
			tmp + `\.x = ` + tmp + `\.z; ` + tmp + `\.y = ` + tmp + `\.y; ` + tmp + `\.z = ` + tmp + `\.x;`,
		`float ` + tmp + ` = \(\(` + tmp + `\.x \* ` + tmp + `\.x \+ ` +
			tmp + `\.y \* ` + tmp + `\.y\) \+ ` + tmp + `\.z \* ` + tmp + `\.z\);`,
		`\.x = ` + tmp + `\.y \* ` + tmp + `\.z - ` + tmp + `\.z \* ` + tmp + `\.y;`,
		`\.y = ` + tmp + `\.z \* ` + tmp + `\.x - ` + tmp + `\.x \* ` + tmp + `\.z;`,
		`\.z = ` + tmp + `\.x \* ` + tmp + `\.y - ` + tmp + `\.y \* ` + tmp + `\.x;`,
		`float ` + tmp + ` = sqrtf\(` + tmp + `\);`,
		`double ` + tmp + ` = sqrt\(` + tmp + `\);`,
	} {
		if !regexp.MustCompile(pattern).MatchString(code) {
			t.Errorf("generated C does not match %s", pattern)
		}
	}
	if n := strings.Count(code, " = chdu_make_vec();"); n != 2 {
		t.Errorf("make_vec evaluated %d times, want 2", n)
	}
}

func TestVectorCConstants(t *testing.T) {
	code := translateConstantData(t, `let a: Vec2 = Vec2{x: 1.000000059604644775390626, y: -0.0}
let zeros = a - a

fn main() {
    let x: f32 = 1.000000059604644775390626
    print(x)
    print(zeros.x)
}
`)
	for _, want := range []string{
		"static const chd_vec2 chdu_a = {.x = 0x1.000002p+00f, .y = -0x0p+00f, };",
		"static chd_vec2 chdu_zeros;",
		" = 0x1.000002p+00f;",
	} {
		if !strings.Contains(code, want) {
			t.Errorf("missing generated C %q", want)
		}
	}
	if strings.Contains(code, "(&chdu_zeros)") {
		t.Error("zero vector has a startup initializer")
	}
}
