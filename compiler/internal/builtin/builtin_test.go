package builtin

import "testing"

func TestEveryBuiltinDeclaresWhetherItTakesMemory(t *testing.T) {
	for name, fn := range functions {
		if fn.Allocation != NoAllocation && fn.Allocation != TakesMemory {
			t.Errorf("%s has no allocation classification", name)
		}
	}
}
