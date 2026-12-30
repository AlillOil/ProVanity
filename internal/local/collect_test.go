package local

import (
	"testing"

	"github.com/woomai/provanity/internal/cuda"
)

func TestClassifyTronMultiSuffix(t *testing.T) {
	const prefix = "T" + "1111111111111111111111111" // 26 chars; suffix follows
	tests := []struct {
		suffix string
		mask   byte
		want   int
	}{
		{"12888888", cuda.TronMultiClassMaskAll, cuda.TronMultiClassRun6},
		{"18888888", cuda.TronMultiClassMaskAll, cuda.TronMultiClassRun7},
		{"88888888", cuda.TronMultiClassMaskAll, cuda.TronMultiClassRun8},
		{"ABABABAB", cuda.TronMultiClassMaskAll, cuda.TronMultiClassABAB8},
		{"AAAA8888", cuda.TronMultiClassMaskAll, cuda.TronMultiClassAAAA4BBBB4},
		{"12345678", cuda.TronMultiClassMaskAll, 0},
		{"77777778", cuda.TronMultiClassMaskAll, 0},
		// All-equal digits are a run, never a pattern class.
		{"AAAAAAAA", cuda.TronMultiClassMaskAll, cuda.TronMultiClassRun8},
		// Masked-off rarer run falls back to the enabled shorter run.
		{"88888888", 1 << (cuda.TronMultiClassRun6 - 1), cuda.TronMultiClassRun6},
		{"18888888", 1 << (cuda.TronMultiClassRun6 - 1), cuda.TronMultiClassRun6},
		// No enabled applicable class.
		{"12888888", 1 << (cuda.TronMultiClassRun7 - 1), 0},
		{"ABABABAB", 1 << (cuda.TronMultiClassRun6 - 1), 0},
		{"AAAA8888", 0, 0},
	}
	for _, tc := range tests {
		address := prefix + tc.suffix
		if got := classifyTronMultiSuffix(address, tc.mask); got != tc.want {
			t.Errorf("classifyTronMultiSuffix(%q, %#x) = %d, want %d", address, tc.mask, got, tc.want)
		}
	}
	if got := classifyTronMultiSuffix("T888", cuda.TronMultiClassMaskAll); got != 0 {
		t.Errorf("short address classified %d, want 0", got)
	}
}

func TestCollectCaps(t *testing.T) {
	defaults := CollectOptions{}
	if got := defaults.capFor(cuda.TronMultiClassRun6); got != 20 {
		t.Errorf("default run6 cap = %d, want 20", got)
	}
	for _, code := range []int{cuda.TronMultiClassAAAA4BBBB4, cuda.TronMultiClassABAB8, cuda.TronMultiClassRun7, cuda.TronMultiClassRun8} {
		if got := defaults.capFor(code); got != 5 {
			t.Errorf("default cap for class %d = %d, want 5", code, got)
		}
	}
	custom := CollectOptions{MaxRun6: 3, MaxPerClass: 2}
	if got := custom.capFor(cuda.TronMultiClassRun6); got != 3 {
		t.Errorf("custom run6 cap = %d, want 3", got)
	}
	if got := custom.capFor(cuda.TronMultiClassRun8); got != 2 {
		t.Errorf("custom run8 cap = %d, want 2", got)
	}
}
