package format

import "testing"

func TestNoAllocLayout(t *testing.T) {
	const input = "fn main() {}\n@noalloc //promise \n\n\n// Details.\n\npub extern \"step\" fn step()\n\n@noalloc\n\nfn next() {}"
	const want = "fn main() {}\n\n@noalloc  // promise\n// Details.\n\npub extern \"step\" fn step()\n\n@noalloc\nfn next() {}\n"
	for _, source := range []string{input, want} {
		got, d := Format([]byte(source))
		if d != nil || string(got) != want {
			t.Fatalf("Format = %q, %v, want %q", got, d, want)
		}
	}
}
