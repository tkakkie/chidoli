package main

import (
	"bytes"
	"debug/elf"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestComputeStatsFourPlaces(t *testing.T) {
	byPlace := [numPlaces][]int64{
		{100, 100, 1000}, // median 100
		{100, 100, 100},  // median 100
		{200, 200, 200},  // median 200
		{500, 500, 500},  // median 500
	}
	// Mean of 4 medians = (100 + 100 + 200 + 500) / 4 = 225.
	// Overall median over all 12 frames = 200 (different from 225).
	// Overall mean over all 12 frames = 300 (different from 225).
	// First place only = 100 (different from 225).
	// Leaving any single place out gives 266.67, 233.33, or 133.33 (all != 225).
	got := computeStats(byPlace, 4096)

	wantMedians := [numPlaces]float64{100, 100, 200, 500}
	if got.placeMedians != wantMedians {
		t.Fatalf("placeMedians = %v, want %v", got.placeMedians, wantMedians)
	}
	if got.figure != 225 {
		t.Fatalf("figure = %v, want 225 (mean of 4 medians)", got.figure)
	}
	if got.median != 200 {
		t.Fatalf("median = %v, want 200 (overall median)", got.median)
	}
	if got.mean != 300 {
		t.Fatalf("mean = %v, want 300", got.mean)
	}
	if got.max != 1000 {
		t.Fatalf("max = %v, want 1000", got.max)
	}
	if got.peakRSS != 4096 {
		t.Fatalf("peakRSS = %d, want 4096", got.peakRSS)
	}

	// Distinct P95, P99, and P99.9 over 4001 samples (0..4000).
	var big [numPlaces][]int64
	for i := int64(0); i <= 4000; i++ {
		big[i%numPlaces] = append(big[i%numPlaces], i)
	}
	pct := computeStats(big, 0)
	if pct.p95 != 3800 || pct.p99 != 3960 || pct.p999 != 3996 || pct.max != 4000 {
		t.Fatalf("percentiles = (p95=%v, p99=%v, p999=%v, max=%v), want (3800, 3960, 3996, 4000)",
			pct.p95, pct.p99, pct.p999, pct.max)
	}
}

func TestMeasureWorkloadUsesAllFourPlaces(t *testing.T) {
	dir := t.TempDir()
	// Per-version, per-place medians and place-0 outlier so that figure,
	// overall mean, and overall median are all distinct for every version:
	//   chi:       medians [100, 100, 200, 500], p0 outlier 1300 -> figure 225, mean 325, median 200
	//   checked:   medians [ 80,  80, 160, 480], p0 outlier 1040 -> figure 200, mean 280, median 160
	//   unchecked: medians [ 50,  50, 120, 380], p0 outlier  650 -> figure 150, mean 200, median 120
	times := [3][numPlaces]int64{
		{100, 100, 200, 500},
		{80, 80, 160, 480},
		{50, 50, 120, 380},
	}
	outliers := [3]int64{1300, 1040, 650}
	var bins [3][numPlaces]string
	for v := 0; v < 3; v++ {
		for p := 0; p < numPlaces; p++ {
			bin := filepath.Join(dir, fmt.Sprintf("v%d_p%d", v, p))
			third := times[v][p]
			if p == 0 {
				third = outliers[v]
			}
			script := fmt.Sprintf("#!/bin/sh\necho %d\necho %d\necho %d\necho 99\n",
				times[v][p], times[v][p], third)
			if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			bins[v][p] = bin
		}
	}

	w := workloadSpec{name: "synthetic", measured: 3}
	res, err := measureWorkload(bins, w, 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	wantFigures := [3]float64{225, 200, 150}
	wantMeans := [3]float64{325, 280, 200}
	wantMedians := [3]float64{200, 160, 120}
	for v := 0; v < 3; v++ {
		if res.stats[v].figure != wantFigures[v] {
			t.Fatalf("version %d figure = %v, want %v", v, res.stats[v].figure, wantFigures[v])
		}
		if res.stats[v].mean != wantMeans[v] {
			t.Fatalf("version %d mean = %v, want %v", v, res.stats[v].mean, wantMeans[v])
		}
		if res.stats[v].median != wantMedians[v] {
			t.Fatalf("version %d median = %v, want %v", v, res.stats[v].median, wantMedians[v])
		}
		for p := 0; p < numPlaces; p++ {
			if res.stats[v].placeMedians[p] != float64(times[v][p]) {
				t.Fatalf("version %d place %d median = %v, want %d",
					v, p, res.stats[v].placeMedians[p], times[v][p])
			}
		}
	}
	ratios, err := extractRatios([]workloadResult{res})
	if err != nil {
		t.Fatal(err)
	}
	if len(ratios.Workloads) != 1 {
		t.Fatalf("got %d ratio rows, want 1", len(ratios.Workloads))
	}
	got := ratios.Workloads[0]
	if math.Abs(got.Checked-225.0/200.0) > 1e-12 {
		t.Fatalf("checked ratio = %v, want %v", got.Checked, 225.0/200.0)
	}
	if math.Abs(got.Unchecked-225.0/150.0) > 1e-12 {
		t.Fatalf("unchecked ratio = %v, want %v", got.Unchecked, 225.0/150.0)
	}
}

func TestMeasureWorkloadCombinesRepetitions(t *testing.T) {
	dir := t.TempDir()
	// Each program prints 2 frames on start 1 (base+10, base+20) and 2 frames
	// on start 2 (base+40, base+90). Across 2 repetitions there are 4 frames
	// (even count) whose middle values (base+20, base+40) differ, so the
	// combined median is base+30. Keeping only the last repetition gives
	// base+65, keeping only the first base+15, and the mean of the two
	// repetitions' medians base+40.
	bases := [3][numPlaces]int64{
		{100, 200, 300, 400},
		{150, 250, 350, 450},
		{50, 150, 250, 350},
	}
	var bins [3][numPlaces]string
	for v := 0; v < 3; v++ {
		for p := 0; p < numPlaces; p++ {
			bin := filepath.Join(dir, fmt.Sprintf("rep_v%d_p%d", v, p))
			state := filepath.Join(dir, fmt.Sprintf("state_v%d_p%d", v, p))
			b := bases[v][p]
			script := fmt.Sprintf(`#!/bin/sh
if [ ! -f %s ]; then
    : > %s
    echo %d
    echo %d
else
    echo %d
    echo %d
fi
echo 77
`, shQuote(state), shQuote(state), b+10, b+20, b+40, b+90)
			if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			bins[v][p] = bin
		}
	}

	w := workloadSpec{name: "reps", measured: 2}
	res, err := measureWorkload(bins, w, 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	for v := 0; v < 3; v++ {
		var figSum float64
		for p := 0; p < numPlaces; p++ {
			want := float64(bases[v][p] + 30)
			if res.stats[v].placeMedians[p] != want {
				t.Fatalf("version %d place %d median = %v, want %v", v, p, res.stats[v].placeMedians[p], want)
			}
			figSum += want
		}
		if wantFig := figSum / float64(numPlaces); res.stats[v].figure != wantFig {
			t.Fatalf("version %d figure = %v, want %v", v, res.stats[v].figure, wantFig)
		}
	}
}

func TestMeasureWorkloadChecksumMismatch(t *testing.T) {
	makeBins := func(t *testing.T, sums [3][numPlaces]string) [3][numPlaces]string {
		t.Helper()
		dir := t.TempDir()
		var bins [3][numPlaces]string
		for v := 0; v < 3; v++ {
			for p := 0; p < numPlaces; p++ {
				bin := filepath.Join(dir, fmt.Sprintf("cs_v%d_p%d", v, p))
				script := fmt.Sprintf("#!/bin/sh\necho 100\necho %s\n", sums[v][p])
				if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
					t.Fatal(err)
				}
				bins[v][p] = bin
			}
		}
		return bins
	}
	w := workloadSpec{name: "cs", measured: 1}

	t.Run("one version differs at a later place", func(t *testing.T) {
		sums := [3][numPlaces]string{
			{"99", "99", "99", "99"},
			{"99", "99", "99", "100"},
			{"99", "99", "99", "99"},
		}
		err := func() error {
			_, err := measureWorkload(makeBins(t, sums), w, 1, 0)
			return err
		}()
		if err == nil {
			t.Fatal("measureWorkload succeeded when one version differed at +48")
		}
		if !strings.Contains(err.Error(), "checksum mismatch") {
			t.Fatalf("error = %q, want checksum mismatch", err.Error())
		}
	})

	t.Run("all versions agree at a later place but differ from earlier places", func(t *testing.T) {
		sums := [3][numPlaces]string{
			{"99", "99", "100", "100"},
			{"99", "99", "100", "100"},
			{"99", "99", "100", "100"},
		}
		_, err := measureWorkload(makeBins(t, sums), w, 1, 0)
		if err == nil {
			t.Fatal("measureWorkload succeeded when later places agreed with each other but differed from earlier places")
		}
		if !strings.Contains(err.Error(), "checksum mismatch") {
			t.Fatalf("error = %q, want checksum mismatch", err.Error())
		}
	})
}

func TestExtractRatiosUsesFigure(t *testing.T) {
	// Every version has distinct mean, overall median, and figure, so using
	// mean or median for any single version or all versions changes a ratio.
	res := workloadResult{
		spec: workloadSpec{name: "distinct"},
		stats: [3]versionStats{
			{mean: 325, median: 200, figure: 225, placeMedians: [numPlaces]float64{100, 100, 200, 500}},
			{mean: 280, median: 160, figure: 200, placeMedians: [numPlaces]float64{80, 80, 160, 480}},
			{mean: 200, median: 120, figure: 150, placeMedians: [numPlaces]float64{50, 50, 120, 380}},
		},
	}
	ratios, err := extractRatios([]workloadResult{res})
	if err != nil {
		t.Fatal(err)
	}
	got := ratios.Workloads[0]
	if math.Abs(got.Checked-225.0/200.0) > 1e-12 {
		t.Fatalf("Checked = %v, want %v", got.Checked, 225.0/200.0)
	}
	if math.Abs(got.Unchecked-225.0/150.0) > 1e-12 {
		t.Fatalf("Unchecked = %v, want %v", got.Unchecked, 225.0/150.0)
	}
}

func TestPrintReport(t *testing.T) {
	results := []workloadResult{
		{
			spec: workloadSpec{
				name:            "synthetic",
				count:           64,
				warmup:          2,
				measured:        5,
				targetChecked:   1.05,
				targetUnchecked: 1.50,
			},
			checksum: "42",
			stats: [3]versionStats{
				{
					mean:         325,
					median:       200,
					figure:       225,
					placeMedians: [numPlaces]float64{100, 100, 200, 500},
					p95:          500,
					p99:          700,
					p999:         900,
					max:          1300,
					peakRSS:      1024 * 1024,
				},
				{
					mean:         280,
					median:       160,
					figure:       200,
					placeMedians: [numPlaces]float64{80, 80, 160, 480},
					p95:          480,
					p99:          680,
					p999:         880,
					max:          1040,
					peakRSS:      1024 * 1024,
				},
				{
					mean:         200,
					median:       120,
					figure:       150,
					placeMedians: [numPlaces]float64{50, 50, 120, 380},
					p95:          380,
					p99:          580,
					p999:         780,
					max:          650,
					peakRSS:      1024 * 1024,
				},
			},
		},
	}

	var buf bytes.Buffer
	if err := printReport(&buf, "cc", defaultRuns, results); err != nil {
		t.Fatalf("printReport unexpected error: %v", err)
	}
	out := buf.String()

	for _, want := range []string{
		"Repetitions per place: 1 (4 code places: +0, +16, +32, +48 bytes; 4 runs per version",
		"| Workload | Version | Mean | Median | Mean of 4 medians | P95 | P99 | P99.9 | Max | Peak RSS |",
		"| synthetic | Chidoli | 325ns | 200ns | 225ns | 500ns | 700ns | 900ns | 1.3µs | 1.0 MiB |",
		"| synthetic | checked C | 280ns | 160ns | 200ns | 480ns | 680ns | 880ns | 1.0µs | 1.0 MiB |",
		"| synthetic | unchecked C | 200ns | 120ns | 150ns | 380ns | 580ns | 780ns | 650ns | 1.0 MiB |",
		"| synthetic | Chidoli | 100ns | 100ns | 200ns | 500ns | 5.000x |",
		"| synthetic | checked C | 80ns | 80ns | 160ns | 480ns | 6.000x |",
		"| synthetic | unchecked C | 50ns | 50ns | 120ns | 380ns | 7.600x |",
		"| synthetic | 1.125x | 1.05x | missed | 1.500x | 1.50x | met |",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("report missing %q\nfull report:\n%s", want, out)
		}
	}

	wantErr := errors.New("disk full")
	if err := printReport(failingWriter{err: wantErr}, "cc", defaultRuns, results); !errors.Is(err, wantErr) {
		t.Fatalf("printReport write error = %v, want %v", err, wantErr)
	}
}

func TestCheckShiftAddrs(t *testing.T) {
	valid := []struct {
		name  string
		addrs [numPlaces]uint64
	}{
		{"aligned 0", [numPlaces]uint64{0x1000, 0x1010, 0x1020, 0x1030}},
		{"offset mod 16", [numPlaces]uint64{0x100c, 0x101c, 0x102c, 0x103c}},
		{"wrap mod 64", [numPlaces]uint64{0x1020, 0x1030, 0x1040, 0x1050}},
		{"permuted", [numPlaces]uint64{0x1034, 0x1004, 0x1024, 0x1014}},
	}
	for _, tc := range valid {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			if err := checkShiftAddrs(tc.addrs); err != nil {
				t.Fatalf("checkShiftAddrs(%v) unexpected error: %v", tc.addrs, err)
			}
		})
	}

	invalid := []struct {
		name  string
		addrs [numPlaces]uint64
	}{
		{"same mod 64", [numPlaces]uint64{0x1000, 0x1040, 0x1020, 0x1030}},
		{"all identical", [numPlaces]uint64{0x1000, 0x1000, 0x1000, 0x1000}},
		{"wrong mod 16", [numPlaces]uint64{0x1000, 0x1014, 0x1020, 0x1030}},
		{"4 bytes apart", [numPlaces]uint64{0x1000, 0x1004, 0x1008, 0x100c}},
	}
	for _, tc := range invalid {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			if err := checkShiftAddrs(tc.addrs); err == nil {
				t.Fatalf("checkShiftAddrs(%v) succeeded, want error", tc.addrs)
			}
		})
	}
}

func TestCCWrapperScript(t *testing.T) {
	base := t.TempDir()
	ccDir := filepath.Join(base, "cc dir with space")
	padDir := filepath.Join(base, "pad dir with space")
	scriptDir := filepath.Join(base, "script dir with space")
	for _, d := range []string{ccDir, padDir, scriptDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	fakeCC := filepath.Join(ccDir, "my cc")
	fakeCCBody := `#!/bin/sh
for a in "$@"; do
    printf 'ARG:%s\n' "$a"
done
exit "${FAKE_EXIT:-0}"
`
	if err := os.WriteFile(fakeCC, []byte(fakeCCBody), 0o755); err != nil {
		t.Fatal(err)
	}
	padHdr := filepath.Join(padDir, "pad 16.h")
	if err := os.WriteFile(padHdr, []byte("/* pad */\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	wrapper, err := writeCCWrapper(scriptDir, fakeCC, padHdr, 16)
	if err != nil {
		t.Fatal(err)
	}

	runWrapper := func(exitCode string, args ...string) ([]string, int) {
		t.Helper()
		cmd := exec.Command(wrapper, args...)
		cmd.Env = withEnv(os.Environ(), "FAKE_EXIT", exitCode)
		out, err := cmd.CombinedOutput()
		code := 0
		if err != nil {
			var ee *exec.ExitError
			if !errors.As(err, &ee) {
				t.Fatalf("run wrapper: %v", err)
			}
			code = ee.ExitCode()
		}
		raw := strings.TrimSuffix(string(out), "\n")
		if raw == "" {
			return nil, code
		}
		return strings.Split(raw, "\n"), code
	}

	t.Run("c source preserves spaces", func(t *testing.T) {
		got, code := runWrapper("0", "-O2", "-DMSG=hello world", "/tmp/my file.c")
		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
		want := []string{
			"ARG:-include",
			"ARG:" + padHdr,
			"ARG:-O2",
			"ARG:-DMSG=hello world",
			"ARG:/tmp/my file.c",
		}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("args:\n got %q\nwant %q", got, want)
		}
	})

	t.Run("stdin c source adds include", func(t *testing.T) {
		got, code := runWrapper("0", "-x", "c", "-o", "/tmp/out file", "-")
		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
		want := []string{
			"ARG:-include",
			"ARG:" + padHdr,
			"ARG:-x",
			"ARG:c",
			"ARG:-o",
			"ARG:/tmp/out file",
			"ARG:-",
		}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("args:\n got %q\nwant %q", got, want)
		}
	})

	t.Run("non-c invocation unchanged", func(t *testing.T) {
		got, code := runWrapper("0", "--version", "file with space.o")
		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
		want := []string{
			"ARG:--version",
			"ARG:file with space.o",
		}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("args:\n got %q\nwant %q", got, want)
		}
	})

	t.Run("preserves non-zero exit status with c source", func(t *testing.T) {
		_, code := runWrapper("7", "foo.c")
		if code != 7 {
			t.Fatalf("exit code = %d, want 7", code)
		}
	})

	t.Run("preserves non-zero exit status without c source", func(t *testing.T) {
		_, code := runWrapper("13", "--version")
		if code != 13 {
			t.Fatalf("exit code = %d, want 13", code)
		}
	})

	t.Run("skips linked c files and shifts program c", func(t *testing.T) {
		linkA := filepath.Join(base, "link dir with space", "helper a.c")
		linkB := filepath.Join(base, "link dir with space", "draw[1].c")
		linkWrapper, err := writeCCWrapper(scriptDir, fakeCC, padHdr, 32, linkA, linkB)
		if err != nil {
			t.Fatal(err)
		}
		runLinkWrapper := func(args ...string) ([]string, int) {
			t.Helper()
			cmd := exec.Command(linkWrapper, args...)
			cmd.Env = withEnv(os.Environ(), "FAKE_EXIT", "0")
			out, err := cmd.CombinedOutput()
			code := 0
			if err != nil {
				var ee *exec.ExitError
				if !errors.As(err, &ee) {
					t.Fatalf("run link wrapper: %v", err)
				}
				code = ee.ExitCode()
			}
			raw := strings.TrimSuffix(string(out), "\n")
			if raw == "" {
				return nil, code
			}
			return strings.Split(raw, "\n"), code
		}

		// Linked C file with spaces is built without -include padHdr.
		got, code := runLinkWrapper("-std=c11", "-O2", "-c", linkA, "-o", filepath.Join(base, "0.o"))
		if code != 0 {
			t.Fatalf("linkA exit code = %d, want 0", code)
		}
		want := []string{"ARG:-std=c11", "ARG:-O2", "ARG:-c", "ARG:" + linkA, "ARG:-o", "ARG:" + filepath.Join(base, "0.o")}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("linkA args:\n got %q\nwant %q", got, want)
		}

		// Linked C file with glob metacharacters in name is matched literally.
		got, code = runLinkWrapper("-c", linkB, "-o", filepath.Join(base, "1.o"))
		if code != 0 {
			t.Fatalf("linkB exit code = %d, want 0", code)
		}
		want = []string{"ARG:-c", "ARG:" + linkB, "ARG:-o", "ARG:" + filepath.Join(base, "1.o")}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("linkB args:\n got %q\nwant %q", got, want)
		}

		// Program C file still receives -include padHdr.
		progC := filepath.Join(base, "program.c")
		got, code = runLinkWrapper("-std=c11", "-O2", "-c", progC, "-o", filepath.Join(base, "generated.o"))
		if code != 0 {
			t.Fatalf("progC exit code = %d, want 0", code)
		}
		want = []string{"ARG:-include", "ARG:" + padHdr, "ARG:-std=c11", "ARG:-O2", "ARG:-c", "ARG:" + progC, "ARG:-o", "ARG:" + filepath.Join(base, "generated.o")}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("progC args:\n got %q\nwant %q", got, want)
		}

		// Final link step with .o files is unchanged.
		genO := filepath.Join(base, "generated.o")
		linkO := filepath.Join(base, "0.o")
		got, code = runLinkWrapper(genO, linkO, "-o", filepath.Join(base, "prog"))
		if code != 0 {
			t.Fatalf("link exit code = %d, want 0", code)
		}
		want = []string{"ARG:" + genO, "ARG:" + linkO, "ARG:-o", "ARG:" + filepath.Join(base, "prog")}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("link args:\n got %q\nwant %q", got, want)
		}
	})
}

func elfFuncSym(name string, sect elf.SectionIndex, addr uint64) elf.Symbol {
	return elf.Symbol{
		Name:    name,
		Info:    elf.ST_INFO(elf.STB_GLOBAL, elf.STT_FUNC),
		Section: sect,
		Value:   addr,
	}
}

func elfLabelSym(name string, sect elf.SectionIndex, addr uint64) elf.Symbol {
	return elf.Symbol{
		Name:    name,
		Info:    elf.ST_INFO(elf.STB_GLOBAL, elf.STT_NOTYPE),
		Section: sect,
		Value:   addr,
	}
}

func TestCheckELFShiftSyms(t *testing.T) {
	const textSect elf.SectionIndex = 14
	const otherSect elf.SectionIndex = 15

	t.Run("accepts fixed main when first function after pad shifts", func(t *testing.T) {
		var places [numPlaces][]elf.Symbol
		for p, shift := range placeShifts {
			padEnd := uint64(0x1080 + shift)
			places[p] = []elf.Symbol{
				// C runtime start function before the pad must be ignored.
				elfFuncSym("_start", textSect, 0x1000),
				// Pad labels (even if marked STT_FUNC) must not be chosen.
				elfFuncSym(padStartSymbol, textSect, 0x1040),
				elfFuncSym(padEndSymbol, textSect, padEnd),
				// Non-function label at pad end must be ignored.
				elfLabelSym("label_at_pad_end", textSect, padEnd),
				// Function in another section must be ignored.
				elfFuncSym("other_sect_fn", otherSect, padEnd),
				// First function after pad shifts by +0, +16, +32, +48.
				elfFuncSym("axpy", textSect, padEnd),
				// Main stays at the same address mod 64 (e.g. after GCC .p2align 6).
				elfFuncSym("bench_main", textSect, 0x1400),
			}
		}
		if err := checkELFShiftSyms(places, "bench_main"); err != nil {
			t.Fatalf("checkELFShiftSyms unexpected error: %v", err)
		}
	})

	t.Run("accepts main as first function after pad", func(t *testing.T) {
		var places [numPlaces][]elf.Symbol
		for p, shift := range placeShifts {
			padEnd := uint64(0x1080 + shift)
			places[p] = []elf.Symbol{
				elfFuncSym("_start", textSect, 0x1000),
				elfLabelSym(padStartSymbol, textSect, 0x1040),
				elfLabelSym(padEndSymbol, textSect, padEnd),
				elfFuncSym("chdu_main", textSect, padEnd),
			}
		}
		if err := checkELFShiftSyms(places, "chdu_main"); err != nil {
			t.Fatalf("checkELFShiftSyms unexpected error: %v", err)
		}
	})

	t.Run("fails when first function after pad does not move", func(t *testing.T) {
		var places [numPlaces][]elf.Symbol
		for p, shift := range placeShifts {
			padEnd := uint64(0x1080 + shift)
			places[p] = []elf.Symbol{
				elfFuncSym("_start", textSect, 0x1000),
				elfLabelSym(padStartSymbol, textSect, 0x1040),
				elfLabelSym(padEndSymbol, textSect, padEnd),
				// First function aligned to 64 bytes in all four builds.
				elfFuncSym("axpy", textSect, 0x1100),
				elfFuncSym("bench_main", textSect, uint64(0x1400+shift)),
			}
		}
		err := checkELFShiftSyms(places, "bench_main")
		if err == nil {
			t.Fatal("checkELFShiftSyms succeeded, want error when first function does not move")
		}
		if !strings.Contains(err.Error(), "axpy") {
			t.Fatalf("error = %q, want mention of first function axpy", err.Error())
		}
	})

	t.Run("fails when main lies before pad", func(t *testing.T) {
		var places [numPlaces][]elf.Symbol
		for p, shift := range placeShifts {
			padEnd := uint64(0x1080 + shift)
			places[p] = []elf.Symbol{
				elfFuncSym("bench_main", textSect, 0x1020),
				elfLabelSym(padStartSymbol, textSect, 0x1040),
				elfLabelSym(padEndSymbol, textSect, padEnd),
				elfFuncSym("axpy", textSect, padEnd),
			}
		}
		err := checkELFShiftSyms(places, "bench_main")
		if err == nil {
			t.Fatal("checkELFShiftSyms succeeded, want error when main lies before pad")
		}
		if !strings.Contains(err.Error(), "lies before pad end") {
			t.Fatalf("error = %q, want mention of main lying before pad end", err.Error())
		}
	})

	t.Run("fails when main is missing", func(t *testing.T) {
		var places [numPlaces][]elf.Symbol
		for p, shift := range placeShifts {
			padEnd := uint64(0x1080 + shift)
			places[p] = []elf.Symbol{
				elfLabelSym(padStartSymbol, textSect, 0x1040),
				elfLabelSym(padEndSymbol, textSect, padEnd),
				elfFuncSym("axpy", textSect, padEnd),
			}
		}
		err := checkELFShiftSyms(places, "bench_main")
		if err == nil {
			t.Fatal("checkELFShiftSyms succeeded, want error when main is missing")
		}
		if !strings.Contains(err.Error(), "not found") {
			t.Fatalf("error = %q, want mention of missing main symbol", err.Error())
		}
	})

	t.Run("fails when main is in a different section", func(t *testing.T) {
		var places [numPlaces][]elf.Symbol
		for p, shift := range placeShifts {
			padEnd := uint64(0x1080 + shift)
			places[p] = []elf.Symbol{
				elfLabelSym(padStartSymbol, textSect, 0x1040),
				elfLabelSym(padEndSymbol, textSect, padEnd),
				elfFuncSym("axpy", textSect, padEnd),
				elfFuncSym("bench_main", otherSect, 0x2000),
			}
		}
		err := checkELFShiftSyms(places, "bench_main")
		if err == nil {
			t.Fatal("checkELFShiftSyms succeeded, want error when main is in another section")
		}
		if !strings.Contains(err.Error(), "section") {
			t.Fatalf("error = %q, want mention of section mismatch", err.Error())
		}
	})

	t.Run("fails when pad end symbol is missing", func(t *testing.T) {
		var places [numPlaces][]elf.Symbol
		for p, shift := range placeShifts {
			places[p] = []elf.Symbol{
				elfLabelSym(padStartSymbol, textSect, 0x1040),
				elfFuncSym("bench_main", textSect, uint64(0x1080+shift)),
			}
		}
		err := checkELFShiftSyms(places, "bench_main")
		if err == nil {
			t.Fatal("checkELFShiftSyms succeeded, want error when pad end symbol is missing")
		}
		if !strings.Contains(err.Error(), padEndSymbol) {
			t.Fatalf("error = %q, want mention of %q", err.Error(), padEndSymbol)
		}
	})

	t.Run("fails when first function after pad differs across builds", func(t *testing.T) {
		var places [numPlaces][]elf.Symbol
		for p, shift := range placeShifts {
			padEnd := uint64(0x1080 + shift)
			firstName := "axpy"
			if p == 1 {
				firstName = "smooth3"
			}
			places[p] = []elf.Symbol{
				elfLabelSym(padStartSymbol, textSect, 0x1040),
				elfLabelSym(padEndSymbol, textSect, padEnd),
				elfFuncSym(firstName, textSect, padEnd),
				elfFuncSym("bench_main", textSect, 0x1400),
			}
		}
		err := checkELFShiftSyms(places, "bench_main")
		if err == nil {
			t.Fatal("checkELFShiftSyms succeeded, want error when first function name differs across builds")
		}
		if !strings.Contains(err.Error(), "axpy") || !strings.Contains(err.Error(), "smooth3") {
			t.Fatalf("error = %q, want mention of axpy and smooth3", err.Error())
		}
	})
}
