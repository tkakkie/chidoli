package gen

import (
	"bytes"
	"fmt"
)

const modulesVaultSource = `pub struct Pair[A, B] {
    first: A
    second: B
}

pub struct Box[T] {
    item: T
    gen: i64
}

pub union VaultError {
    Closed
    Limit
}

resource Vault

extern "vault_open" fn open_vault(seed: i64) -> Option[Vault]

extern "vault_step" fn step_vault(v: mut Vault, delta: i64) -> i64

extern "vault_close" fn close_vault(v: move Vault)

pub fn swap_pair[A, B](p: ref Pair[A, B]) -> Pair[B, A] {
    return Pair{first: copy(p.second), second: copy(p.first)}
}

pub fn value_or[T](o: Option[T], other: T) -> T {
    match copy(o) {
        Some(v) {
            return copy(v)
        }
        None {
            return copy(other)
        }
    }
}

pub fn last_or[T](xs: ref []T, fallback: T) -> T {
    if xs.len == 0 {
        return copy(fallback)
    }
    return copy(xs[xs.len - 1])
}

pub fn run_vault(seed: i64, steps: i64) -> Result[i64, VaultError] {
    var v = ok_or(open_vault(seed), VaultError.Closed)?
    defer close_vault(move v)
    if steps < 0 {
        return Err(VaultError.Limit)
    }
    var acc: i64 = 0
    for i in 0..steps {
        acc = wrapping_add(acc, step_vault(mut v, i + 1))
    }
    return Ok(acc)
}
`

const modulesLinkSource = `#include <stdint.h>
#include <stdlib.h>

struct vault_Vault {
    int64_t state;
};

struct vault_Vault *vault_open(int64_t seed) {
    struct vault_Vault *v = malloc(sizeof *v);
    if (v == NULL) {
        return NULL;
    }
    v->state = seed & 1023;
    return v;
}

int64_t vault_step(struct vault_Vault *v, int64_t delta) {
    v->state = (v->state * 3 + delta) & 4095;
    return v->state;
}

void vault_close(struct vault_Vault *v) {
    free(v);
}
`

const storePreamble = `import vault

pub struct Item {
    id: i64
    weight: i32
    score: f32
}

pub let base_cap: i64 = 16
`

const mainPreamble = `import store
import vault

struct Entry {
    key: u8
    val: i64
}
`

// Modules returns a deterministic, valid v0.0.6 multi-module Chidoli program
// in canonical layout with exactly lines non-blank, non-comment lines across
// all its modules (or the smallest possible number, about 100, if lines is
// less). It exercises multiple modules, generic structs and functions with
// several instantiations, maps, resources, and external C functions. The first file is main.chi; it needs ModulesLink,
// given with --link, to build.
func Modules(lines int) []File {
	vaultLines := Measure([]byte(modulesVaultSource)).Lines
	storePreambleLines := Measure([]byte(storePreamble)).Lines
	mainPreambleLines := Measure([]byte(mainPreamble)).Lines
	minLines := vaultLines + storePreambleLines + 20 + mainPreambleLines + 24
	if lines < minLines {
		lines = minLines
	}

	r := newRNG(uint64(lines)*0x94d049bb133111eb ^ 0xbf58476d1ce4e5b9)
	rem := lines - vaultLines
	storeTarget := rem / 2
	if storeTarget < storePreambleLines+20 {
		storeTarget = storePreambleLines + 20
	}
	mainTarget := rem - storeTarget

	storeSrc, storeRoots := buildStoreModule(storeTarget, r)
	mainSrc := buildMainModule(mainTarget, storeRoots, r)

	return []File{
		{Name: "main.chi", Src: mainSrc},
		{Name: "store.chi", Src: storeSrc},
		{Name: "vault.chi", Src: []byte(modulesVaultSource)},
	}
}

// ModulesLink returns the C file required by Modules with --link.
func ModulesLink() []byte { return []byte(modulesLinkSource) }

func buildStoreModule(target int, r *rng) ([]byte, []string) {
	var b bytes.Buffer
	b.WriteString(storePreamble)
	rem := target - Measure([]byte(storePreamble)).Lines

	var roots, leafPool []string
	fnIdx := 0
	for rem > 0 {
		if len(roots) >= 16 && rem >= 40 {
			take := min(len(roots), 20)
			cLines := max(take+6, 20)
			if rem-cLines >= 20 || rem == cLines {
				name := fmt.Sprintf("store_combine_%d", fnIdx)
				fnIdx++
				b.WriteByte('\n')
				emitModCombiner(&b, "pub ", name, roots[:take], cLines, r)
				roots = append(roots[take:], name)
				rem -= cLines
				continue
			}
		}
		fnLines := pickFuncLines(rem, r)
		name := fmt.Sprintf("store_work_%d", fnIdx)
		fnIdx++
		b.WriteByte('\n')
		emitStoreWorker(&b, name, fnLines, leafPool, r)
		roots = append(roots, name)
		if len(leafPool) < 12 {
			leafPool = append(leafPool, name)
		}
		rem -= fnLines
	}
	return b.Bytes(), roots
}

func buildMainModule(target int, storeRoots []string, r *rng) []byte {
	var b bytes.Buffer
	b.WriteString(mainPreamble)
	rem := target - Measure([]byte(mainPreamble)).Lines

	var roots, leafPool []string
	fnIdx := 0
	for rem > 50 {
		if len(roots) >= 16 && rem-24 >= 20 {
			take := min(len(roots), 20)
			cLines := max(take+6, 20)
			if rem-cLines >= 20 {
				name := fmt.Sprintf("main_combine_%d", fnIdx)
				fnIdx++
				b.WriteByte('\n')
				emitModCombiner(&b, "", name, roots[:take], cLines, r)
				roots = append(roots[take:], name)
				rem -= cLines
				continue
			}
		}
		avail := rem - 24
		if avail < 20 {
			break
		}
		fnLines := pickFuncLines(avail, r)
		name := fmt.Sprintf("main_work_%d", fnIdx)
		fnIdx++
		b.WriteByte('\n')
		emitMainWorker(&b, name, fnLines, leafPool, storeRoots, r)
		roots = append(roots, name)
		if len(leafPool) < 12 {
			leafPool = append(leafPool, name)
		}
		rem -= fnLines
	}

	b.WriteByte('\n')
	allRoots := make([]string, 0, len(roots)+len(storeRoots))
	allRoots = append(allRoots, roots...)
	for _, sr := range storeRoots {
		allRoots = append(allRoots, "store."+sr)
	}
	emitMain(&b, allRoots, rem)
	return b.Bytes()
}

func pickFuncLines(avail int, r *rng) int {
	if avail <= 50 {
		return avail
	}
	if avail < 70 {
		return avail / 2
	}
	t := 22 + r.intn(25)
	if avail-t < 20 {
		return avail - 20
	}
	return t
}

func emitModCombiner(b *bytes.Buffer, vis, name string, callees []string, target int, r *rng) {
	fmt.Fprintf(b, "%sfn %s(seed: i64) -> i64 {\n    var acc: i64 = seed & 1023\n", vis, name)
	rem := target - 4
	for i, fn := range callees {
		if rem <= 0 {
			break
		}
		fmt.Fprintf(b, "    acc = wrapping_add(acc, %s(((seed & 511) + %d) & 255))\n", fn, 1+r.intn(31)+i)
		rem--
	}
	for i := 0; i < rem; i++ {
		fmt.Fprintf(b, "    acc = wrapping_add(acc, %d)\n", 1+r.intn(19))
	}
	b.WriteString("    return acc\n}\n")
}

func emitStoreWorker(b *bytes.Buffer, name string, target int, leafPool []string, r *rng) {
	fmt.Fprintf(b, "pub fn %s(seed: i64) -> i64 {\n", name)
	b.WriteString("    var out: i64 = 0\n")
	b.WriteString("    arena mem(4096) {\n")
	b.WriteString("        var seen: Map[i64, i64] = alloc_map(mut mem, base_cap)\n")
	b.WriteString("        var items: [4]Item = zeroed()\n")
	b.WriteString("        var acc: i64 = seed & 511\n")
	b.WriteString("        let pair = vault.Pair{first: acc, second: i32(acc & 31)}\n")
	b.WriteString("        let swapped = vault.swap_pair(pair)\n")
	b.WriteString("        let boxed = vault.Box{item: Item{id: acc, weight: swapped.first, score: 1.0}, gen: swapped.second}\n")
	b.WriteString("        let picked = vault.last_or(items, boxed.item)\n")
	b.WriteString("        acc = wrapping_add(acc, picked.id)\n")
	rem := target - 15
	for id := 1; rem > 0; id++ {
		rem -= emitStoreChunk(b, rem, id, leafPool, r)
	}
	b.WriteString("        out = acc\n")
	b.WriteString("    }\n")
	b.WriteString("    return out\n}\n")
}

func emitStoreChunk(b *bytes.Buffer, rem, id int, leafPool []string, r *rng) int {
	k := 1 + r.intn(29)
	key := r.intn(8)
	switch r.intn(7) {
	case 0:
		if rem >= 3 {
			fmt.Fprintf(b, "        let prev%d = put(mut seen, %d, wrapping_add(acc, %d))\n", id, key, k)
			fmt.Fprintf(b, "        let val%d = vault.value_or(get(seen, %d), %d)\n", id, key, k)
			fmt.Fprintf(b, "        acc = wrapping_add(acc, val%d & 255)\n", id)
			return 3
		}
	case 1:
		if rem >= 8 {
			fmt.Fprintf(b, "        match vault.run_vault(acc, 2) {\n")
			fmt.Fprintf(b, "            Ok(v%d) {\n", id)
			fmt.Fprintf(b, "                acc = wrapping_add(acc, v%d & 255)\n", id)
			fmt.Fprintf(b, "            }\n")
			fmt.Fprintf(b, "            Err(e%d) {\n", id)
			fmt.Fprintf(b, "                acc = wrapping_add(acc, %d)\n", k)
			fmt.Fprintf(b, "            }\n")
			fmt.Fprintf(b, "        }\n")
			return 8
		}
	case 2:
		if rem >= 3 {
			fmt.Fprintf(b, "        for idx%d in 0..seen.keys.len {\n", id)
			fmt.Fprintf(b, "            acc = wrapping_add(acc, seen.keys[idx%d] + seen.values[idx%d])\n", id, id)
			fmt.Fprintf(b, "        }\n")
			return 3
		}
	case 3:
		if rem >= 3 {
			fmt.Fprintf(b, "        let fp%d = vault.swap_pair(vault.Pair{first: acc, second: f32(acc & 31) * 0.25})\n", id)
			fmt.Fprintf(b, "        items[%d] = Item{id: fp%d.second, weight: i32(%d), score: fp%d.first}\n", r.intn(4), id, k, id)
			fmt.Fprintf(b, "        acc = wrapping_add(acc, items[%d].id & 127)\n", r.intn(4))
			return 3
		}
	case 4:
		if rem >= 2 && len(leafPool) > 0 {
			callee := leafPool[r.intn(len(leafPool))]
			fmt.Fprintf(b, "        let c%d = %s(((acc & 255) + %d) & 63)\n", id, callee, k)
			fmt.Fprintf(b, "        acc = wrapping_add(acc, c%d & 255)\n", id)
			return 2
		}
	case 5:
		if rem >= 2 {
			fmt.Fprintf(b, "        let rem%d = remove(mut seen, %d)\n", id, key)
			fmt.Fprintf(b, "        acc = wrapping_add(acc, vault.value_or(rem%d, %d) & 255)\n", id, k)
			return 2
		}
	}
	fmt.Fprintf(b, "        acc = wrapping_add(acc, %d)\n", k)
	return 1
}

func emitMainWorker(b *bytes.Buffer, name string, target int, leafPool, storeRoots []string, r *rng) {
	fmt.Fprintf(b, "fn %s(seed: i64) -> i64 {\n", name)
	b.WriteString("    var out: i64 = 0\n")
	b.WriteString("    arena mem(4096) {\n")
	b.WriteString("        var tags: Map[u8, i32] = alloc_map(mut mem, store.base_cap)\n")
	b.WriteString("        var entries: [4]Entry = zeroed()\n")
	b.WriteString("        var acc: i64 = seed & 511\n")
	b.WriteString("        let pair = vault.Pair{first: u8(acc & 7), second: (acc & 1) == 0}\n")
	b.WriteString("        let swapped = vault.swap_pair(pair)\n")
	b.WriteString("        let boxed = vault.Box{item: i32(acc & 63), gen: acc}\n")
	b.WriteString("        let picked = vault.last_or(entries, Entry{key: swapped.second, val: boxed.gen})\n")
	b.WriteString("        acc = wrapping_add(acc, picked.val)\n")
	rem := target - 15
	for id := 1; rem > 0; id++ {
		rem -= emitMainChunk(b, rem, id, leafPool, storeRoots, r)
	}
	b.WriteString("        out = acc\n")
	b.WriteString("    }\n")
	b.WriteString("    return out\n}\n")
}

func emitMainChunk(b *bytes.Buffer, rem, id int, leafPool, storeRoots []string, r *rng) int {
	k := 1 + r.intn(29)
	key := r.intn(8)
	switch r.intn(7) {
	case 0:
		if rem >= 3 {
			fmt.Fprintf(b, "        let prev%d = put(mut tags, u8(%d), i32((acc & 63) + %d))\n", id, key, k)
			fmt.Fprintf(b, "        let tv%d = vault.value_or(get(tags, u8(%d)), i32(%d))\n", id, key, k)
			fmt.Fprintf(b, "        acc = wrapping_add(acc, i64(tv%d))\n", id)
			return 3
		}
	case 1:
		if rem >= 8 {
			fmt.Fprintf(b, "        match vault.run_vault(acc, 2) {\n")
			fmt.Fprintf(b, "            Ok(v%d) {\n", id)
			fmt.Fprintf(b, "                acc = wrapping_add(acc, v%d & 255)\n", id)
			fmt.Fprintf(b, "            }\n")
			fmt.Fprintf(b, "            Err(e%d) {\n", id)
			fmt.Fprintf(b, "                acc = wrapping_add(acc, %d)\n", k)
			fmt.Fprintf(b, "            }\n")
			fmt.Fprintf(b, "        }\n")
			return 8
		}
	case 2:
		if rem >= 3 {
			fmt.Fprintf(b, "        for idx%d in 0..tags.keys.len {\n", id)
			fmt.Fprintf(b, "            acc = wrapping_add(acc, i64(tags.keys[idx%d]) + i64(tags.values[idx%d]))\n", id, id)
			fmt.Fprintf(b, "        }\n")
			return 3
		}
	case 3:
		if rem >= 2 && len(storeRoots) > 0 {
			callee := storeRoots[r.intn(len(storeRoots))]
			fmt.Fprintf(b, "        let s%d = store.%s(((acc & 255) + %d) & 63)\n", id, callee, k)
			fmt.Fprintf(b, "        acc = wrapping_add(acc, s%d & 255)\n", id)
			return 2
		}
	case 4:
		if rem >= 2 && len(leafPool) > 0 {
			callee := leafPool[r.intn(len(leafPool))]
			fmt.Fprintf(b, "        let c%d = %s(((acc & 255) + %d) & 63)\n", id, callee, k)
			fmt.Fprintf(b, "        acc = wrapping_add(acc, c%d & 255)\n", id)
			return 2
		}
	case 5:
		if rem >= 2 {
			fmt.Fprintf(b, "        entries[%d] = Entry{key: u8(%d), val: wrapping_add(acc, %d)}\n", r.intn(4), key, k)
			fmt.Fprintf(b, "        acc = wrapping_add(acc, entries[%d].val & 127)\n", r.intn(4))
			return 2
		}
	}
	fmt.Fprintf(b, "        acc = wrapping_add(acc, %d)\n", k)
	return 1
}
