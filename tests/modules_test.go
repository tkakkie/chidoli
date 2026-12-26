package tests

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"testing"
)

// moduleNameRe matches valid snake_case module names (4.1, 23.4).
var moduleNameRe = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)

// unusableModuleNames lists names that cannot be imported as a module by 23.4:
// keywords (2.4), reserved words (2.5), predeclared names (2.6), and "main" (23.7).
var unusableModuleNames = map[string]bool{
	// 2.4 Keywords
	"fn": true, "struct": true, "let": true, "var": true, "if": true, "else": true,
	"for": true, "in": true, "break": true, "continue": true, "return": true,
	"and": true, "or": true, "not": true, "true": true, "false": true,
	"ref": true, "mut": true, "arena": true, "match": true, "type": true,
	"distinct": true, "defer": true, "union": true, "extern": true, "soa": true,
	"resource": true, "move": true, "import": true, "pub": true,
	// 2.5 Reserved words
	"enum": true, "module": true,
	"while": true, "loop": true, "do": true, "switch": true, "case": true,
	"null": true, "nil": true, "self": true, "impl": true, "trait": true,
	"const": true, "static": true,
	// 2.6 Predeclared names
	"i8": true, "i16": true, "i32": true, "i64": true,
	"u8": true, "u16": true, "u32": true, "u64": true,
	"f32": true, "f64": true, "bool": true, "str": true,
	"Arena": true, "List": true, "Option": true, "Result": true,
	"Some": true, "None": true, "Ok": true, "Err": true, "ok_or": true,
	"Pool": true, "Handle": true, "Vec2": true, "Vec3": true, "Vec4": true,
	"print": true, "assert": true, "select": true, "copy": true,
	"zeroed": true, "filled": true, "clock_ns": true,
	"wrapping_add": true, "wrapping_sub": true, "wrapping_mul": true,
	"wrapping_neg": true, "wrapping_shl": true,
	"checked_add": true, "checked_sub": true, "checked_mul": true,
	"checked_div": true, "checked_rem": true,
	"saturating_add": true, "saturating_sub": true, "saturating_mul": true,
	"alloc_zeroed": true, "alloc_filled": true, "alloc_list": true,
	"append": true, "clear": true, "copy_string": true, "is_utf8": true,
	"alloc_pool": true, "insert": true, "get": true, "set": true,
	"remove": true, "handle_at": true,
	"Map": true, "alloc_map": true, "put": true,
	"dot": true, "cross": true, "sqrt": true,
	"f32x4": true, "f32x8": true, "boolx4": true, "boolx8": true,
	"load4": true, "load8": true, "store4": true, "store8": true,
	"any_of": true, "all_of": true, "count_of": true,
	// 23.7 The main module cannot be imported.
	"main": true,
}

// isReachableModuleFile reports whether name is "<mod>.chi" where <mod> is a
// module name that an import can reach under 23.2 and 23.4 (not main.chi).
func isReachableModuleFile(name string) bool {
	stem, ok := strings.CutSuffix(name, ".chi")
	if !ok || stem == "" || len(stem) > maxIdentLimit {
		return false
	}
	if !moduleNameRe.MatchString(stem) {
		return false
	}
	return !unusableModuleNames[stem]
}

// unreachedModuleExceptions lists non-main module files (relative to their
// version directory, e.g. "23/foo/unused.chi") that are deliberately not
// reached from main.chi (23.1). Every entry must exist and be unreached.
var unreachedModuleExceptions = map[string]bool{}

// versionRelPath returns the path relative to its version directory (e.g.
// "23/game/score.chi"), handling both "v0.0.7/..." and absolute temp paths.
func versionRelPath(p string) string {
	slash := filepath.ToSlash(p)
	if v := versionOf(slash); v != "" {
		if _, rest, ok := strings.Cut(slash, v+"/"); ok {
			return rest
		}
	}
	return versionRelativePath(slash)
}

// validateMultiModuleDir checks that testDir is a valid multi-module test
// directory under 15.1, 23.1, and 23.2: properly named (and not two digits),
// non-empty, containing main.chi, no deeper directories, no non-.chi files,
// and every other .chi file reached from main.chi (unless allowed by 23.2
// letter-case mismatch for a missing import, or listed in
// unreachedModuleExceptions).
func validateMultiModuleDir(testDir string) error {
	return validateMultiModuleDirWithExceptions(testDir, unreachedModuleExceptions)
}

func validateMultiModuleDirWithExceptions(testDir string, exceptions map[string]bool) error {
	disp := filepath.ToSlash(testDir)
	dirName := filepath.Base(testDir)
	if !fmtPairNameRe.MatchString(dirName) || sectionDirRe.MatchString(dirName) {
		return fmt.Errorf("%s: directory name %q must be lower case words joined by '_' and not two digits (15.1)", disp, dirName)
	}
	entries, err := os.ReadDir(testDir)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return fmt.Errorf("%s: empty test directory (15.1)", disp)
	}
	hasMain := false
	exactFiles := make(map[string]bool, len(entries))
	var otherChi []string
	for _, e := range entries {
		name := e.Name()
		isDir := e.IsDir()
		if !isDir && e.Type()&os.ModeSymlink != 0 {
			if info, statErr := os.Stat(filepath.Join(testDir, name)); statErr == nil && info.IsDir() {
				isDir = true
			}
		}
		if isDir {
			return fmt.Errorf("%s/%s: deeper directory not allowed in multi-module test (15.1)", disp, name)
		}
		exactFiles[name] = true
		if name == "main.chi" {
			hasMain = true
			continue
		}
		if filepath.Ext(name) != ".chi" {
			return fmt.Errorf("%s/%s: unexpected non-.chi file in multi-module test directory (15.1)", disp, name)
		}
		otherChi = append(otherChi, name)
	}
	if !hasMain {
		return fmt.Errorf("%s: multi-module test directory is missing main.chi (15.1)", disp)
	}
	mainPath := filepath.Join(testDir, "main.chi")
	mainRaw, err := os.ReadFile(mainPath)
	if err != nil {
		return fmt.Errorf("reading %s/main.chi: %w", disp, err)
	}
	modules, err := loadProgramModules(mainPath, mainRaw)
	if err != nil {
		return err
	}
	reached := make(map[string]bool, len(modules))
	missingImports := make(map[string]bool)
	for _, m := range modules {
		reached[m.file] = true
		for _, imp := range parseImports(m.src) {
			if !exactFiles[imp+".chi"] {
				missingImports[imp] = true
			}
		}
	}
	for _, name := range otherChi {
		if reached[name] {
			continue
		}
		if !isReachableModuleFile(name) {
			stem := strings.TrimSuffix(name, ".chi")
			if missingImports[strings.ToLower(stem)] {
				continue
			}
			return fmt.Errorf("%s/%s: module file cannot be reached by any import (23.2, 23.4)", disp, name)
		}
		if exceptions[versionRelPath(filepath.Join(testDir, name))] {
			continue
		}
		return fmt.Errorf("%s/%s: module file is not reached from main.chi (23.1)", disp, name)
	}
	return nil
}

// validateUnreachedModuleExceptions checks that every entry in exceptions
// names an existing, unreached module file of a multi-module test in roots.
func validateUnreachedModuleExceptions(exceptions map[string]bool, roots []string) error {
	for rel := range exceptions {
		found := false
		for _, root := range roots {
			full := filepath.Join(root, filepath.FromSlash(rel))
			info, err := os.Stat(full)
			if err != nil || info.IsDir() {
				continue
			}
			found = true
			dir := filepath.Dir(full)
			name := filepath.Base(full)
			if !isReachableModuleFile(name) {
				return fmt.Errorf("unreachedModuleExceptions entry %q is not a reachable module filename", rel)
			}
			mainPath := filepath.Join(dir, "main.chi")
			mainRaw, err := os.ReadFile(mainPath)
			if err != nil {
				return fmt.Errorf("unreachedModuleExceptions entry %q is not in a multi-module test directory: %w", rel, err)
			}
			modules, err := loadProgramModules(mainPath, mainRaw)
			if err != nil {
				return err
			}
			for _, m := range modules {
				if m.file == name {
					return fmt.Errorf("unreachedModuleExceptions entry %q is already reached from main.chi (stale)", rel)
				}
			}
		}
		if !found {
			return fmt.Errorf("unreachedModuleExceptions entry %q does not exist in any version (stale)", rel)
		}
	}
	return nil
}

// isMultiModuleTest reports whether relPath is the main.chi of a multi-module
// test directory (<version>/<section>/<name>/main.chi).
func isMultiModuleTest(relPath string) bool {
	slash := filepath.ToSlash(relPath)
	if path.Base(slash) != "main.chi" {
		return false
	}
	parent := path.Base(path.Dir(slash))
	return parent != "." && parent != "/" && !sectionDirRe.MatchString(parent)
}

// expectedDiagPath returns the <path> expected in a diagnostic or stop (13.1,
// 13.2, 23.1) when mainArg was passed to the command and the header named file
// ("" for the main module, or "<mod>.chi" for another module).
func expectedDiagPath(mainArg, file string) string {
	if file == "" {
		return mainArg
	}
	if i := strings.LastIndexByte(mainArg, '/'); i >= 0 {
		return mainArg[:i+1] + file
	}
	return file
}

// diagFilePath returns the path on disk (slash-separated) of the file that a
// diagnostic in test relPath refers to (relPath for the main module, or sibling
// file in the same directory for another module).
func diagFilePath(relPath, file string) string {
	slash := filepath.ToSlash(relPath)
	if file == "" {
		return slash
	}
	return path.Join(path.Dir(slash), file)
}

// testModuleFiles returns all .chi files belonging to the test at relPath, with
// main.chi (or the single file) first and any sibling modules sorted by name.
func testModuleFiles(relPath string) ([]string, error) {
	slash := filepath.ToSlash(relPath)
	if !isMultiModuleTest(slash) {
		return []string{slash}, nil
	}
	dir := filepath.Dir(filepath.FromSlash(slash))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var others []string
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() && name != "main.chi" && filepath.Ext(name) == ".chi" {
			others = append(others, path.Join(path.Dir(slash), name))
		}
	}
	sort.Strings(others)
	return append([]string{slash}, others...), nil
}

// stageTestProgram writes the test's main file (from raw) and, for a
// multi-module test, copies all sibling .chi files into workDir. It returns the
// file argument to pass to the command.
func stageTestProgram(workDir, relPath string, raw []byte) (string, error) {
	baseName := filepath.Base(relPath)
	if err := os.WriteFile(filepath.Join(workDir, baseName), raw, 0o644); err != nil {
		return "", fmt.Errorf("copying %s: %w", relPath, err)
	}
	if !isMultiModuleTest(relPath) {
		return baseName, nil
	}
	dir := filepath.Dir(filepath.FromSlash(relPath))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", fmt.Errorf("reading module directory %s: %w", dir, err)
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || name == "main.chi" || filepath.Ext(name) != ".chi" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return "", fmt.Errorf("reading module %s/%s: %w", dir, name, err)
		}
		if err := os.WriteFile(filepath.Join(workDir, name), data, 0o644); err != nil {
			return "", fmt.Errorf("copying module %s: %w", name, err)
		}
	}
	return baseName, nil
}

// parseImports returns the module names imported at the top of src, in order
// (23.1). Only syntactically leading `import <ident>` declarations with valid
// reachable module names are returned.
func parseImports(src []byte) []string {
	var imports []string
	i := 0
	for {
		i = skipSpace(src, i)
		if i >= len(src) || !isIdentStart(src[i]) {
			break
		}
		start := i
		for i < len(src) && isIdentPart(src[i]) {
			i++
		}
		if string(src[start:i]) != "import" {
			break
		}
		// Skip whitespace/comments after "import" (2.12: "import" does not insert NL).
		i = skipSpace(src, i)
		if i >= len(src) || !isIdentStart(src[i]) {
			break
		}
		nameStart := i
		for i < len(src) && isIdentPart(src[i]) {
			i++
		}
		name := string(src[nameStart:i])
		end := i
		for end < len(src) && src[end] != '\n' {
			end++
		}
		// Only a comment may follow the name: `import score as s` is E2001 and
		// imports nothing.
		if rest := strings.TrimLeft(string(src[i:end]), " \t\r"); rest != "" && !strings.HasPrefix(rest, "//") {
			break
		}
		i = end
		if isReachableModuleFile(name + ".chi") {
			imports = append(imports, name)
		}
	}
	return imports
}

// programModule represents one module in a program's 23.3 order.
// For the main module, name is "" and file is the command's file argument base.
type programModule struct {
	name string
	file string
	src  []byte
}

// loadProgramModules loads the main module (using mainRaw) and all reachable
// imported modules in the breadth-first order of 23.3.
func loadProgramModules(relPath string, mainRaw []byte) ([]programModule, error) {
	mainMod := programModule{name: "", file: filepath.Base(relPath), src: mainRaw}
	if !isMultiModuleTest(relPath) {
		return []programModule{mainMod}, nil
	}
	dir := filepath.Dir(filepath.FromSlash(relPath))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("reading module directory %s: %w", dir, err)
	}
	// Exact byte-for-byte filename lookup (23.2).
	exactFiles := make(map[string]string, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			exactFiles[e.Name()] = filepath.Join(dir, e.Name())
		}
	}
	modules := []programModule{mainMod}
	seen := map[string]bool{}
	for idx := 0; idx < len(modules); idx++ {
		for _, imp := range parseImports(modules[idx].src) {
			if seen[imp] {
				continue
			}
			fileName := imp + ".chi"
			fullPath, ok := exactFiles[fileName]
			if !ok {
				continue
			}
			data, err := os.ReadFile(fullPath)
			if err != nil {
				return nil, fmt.Errorf("reading module %s: %w", fullPath, err)
			}
			seen[imp] = true
			modules = append(modules, programModule{name: imp, file: fileName, src: data})
		}
	}
	return modules, nil
}

// programDeclaresExtern reports whether any module in modules declares an
// external function.
func programDeclaresExtern(modules []programModule) bool {
	for _, m := range modules {
		if declaresExtern(m.src) {
			return true
		}
	}
	return false
}

// checkModuleHasNoHeader checks that a non-main module file does not contain
// test header directives (15.1).
func checkModuleHasNoHeader(raw []byte) []headerIssue {
	var issues []headerIssue
	lines := strings.Split(string(raw), "\n")
	for i, line := range lines {
		trimmed := strings.TrimLeft(strings.TrimSuffix(line, "\r"), " \t")
		if trimmed == "" {
			continue
		}
		if !strings.HasPrefix(trimmed, "//") {
			break
		}
		if strings.HasPrefix(trimmed, "// rule:") || isStrayHeaderDirective(trimmed) {
			issues = append(issues, headerIssue{i + 1, "non-main module must not have a test header (15.1)"})
		}
	}
	return issues
}

// --- Runner unit tests for multi-module conformance tests ---

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestModuleDirDiscoveryAndFormat(t *testing.T) {
	t.Parallel()
	specRules := map[string]bool{"23.1": true, "23.2": true, "23.5": true, "2.1": true}

	t.Run("valid_multi_module_dir", func(t *testing.T) {
		t.Parallel()
		root := filepath.Join(t.TempDir(), "v0.0.7")
		writeFiles(t, root, map[string]string{
			"23/game/main.chi":  "// rule: 23.1\n// expect: run\nimport score\n\nfn main() {}\n",
			"23/game/score.chi": "import level\n\npub fn total(a: i64) -> i64 {\n    return a\n}\n",
			"23/game/level.chi": "pub let limit = 10\n",
			"23/single.chi":     "// rule: 23.1\n// expect: run\nfn main() {}\n",
		})
		got, err := discoverTests(root)
		if err != nil {
			t.Fatalf("discoverTests: %v", err)
		}
		want := []string{
			filepath.ToSlash(filepath.Join(root, "23/game/main.chi")),
			filepath.ToSlash(filepath.Join(root, "23/single.chi")),
		}
		if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
			t.Fatalf("discoverTests = %v, want %v", got, want)
		}
		if errs := checkSuiteFormat(root, specRules); len(errs) != 0 {
			t.Fatalf("checkSuiteFormat errors: %v", errs)
		}
		// conformance.txt lists the test by its main.chi path, never a sibling module.
		all := []string{"v0.0.7/23/game/main.chi", "v0.0.7/23/single.chi"}
		listed, err := parseConformanceList("v0.0.7/23/game/main.chi\n", all)
		if err != nil || !listed["v0.0.7/23/game/main.chi"] || listed["v0.0.7/23/single.chi"] {
			t.Fatalf("parseConformanceList(main.chi) = (%v, %v)", listed, err)
		}
		if _, err := parseConformanceList("v0.0.7/23/game/score.chi\n", all); err == nil {
			t.Fatal("parseConformanceList accepted sibling module score.chi")
		}
	})

	badDiscover := []struct {
		name    string
		ver     string
		files   map[string]string
		mkdirs  []string
		wantSub string
	}{
		{
			name:    "missing_main_chi",
			ver:     "v0.0.7",
			files:   map[string]string{"23/no_main/score.chi": "pub let x = 1\n"},
			wantSub: "missing main.chi",
		},
		{
			name:    "empty_dir",
			ver:     "v0.0.7",
			mkdirs:  []string{"23/empty_case"},
			wantSub: "empty test directory",
		},
		{
			name: "deeper_dir",
			ver:  "v0.0.7",
			files: map[string]string{
				"23/deep/main.chi":      "// rule: 23.1\n// expect: run\nfn main() {}\n",
				"23/deep/lib/score.chi": "pub let x = 1\n",
			},
			wantSub: "deeper directory",
		},
		{
			name: "unreachable_uppercase_module",
			ver:  "v0.0.7",
			files: map[string]string{
				"23/bad_case/main.chi":  "// rule: 23.2\n// expect: run\nfn main() {}\n",
				"23/bad_case/Score.chi": "pub let x = 1\n",
			},
			wantSub: "cannot be reached",
		},
		{
			name: "unreachable_wrong_name_with_other_missing_import",
			ver:  "v0.0.7",
			files: map[string]string{
				"23/bad_other/main.chi":  "// rule: 23.2\n// expect: compile-error E3008 line 3 column 8\nimport other\n\nfn main() {}\n",
				"23/bad_other/Score.chi": "pub let x = 1\n",
			},
			wantSub: "cannot be reached",
		},
		{
			name: "unreachable_digit_start_module",
			ver:  "v0.0.7",
			files: map[string]string{
				"23/bad_digit/main.chi":   "// rule: 23.2\n// expect: run\nfn main() {}\n",
				"23/bad_digit/0score.chi": "pub let x = 1\n",
			},
			wantSub: "cannot be reached",
		},
		{
			name: "unreachable_keyword_module",
			ver:  "v0.0.7",
			files: map[string]string{
				"23/bad_kw/main.chi": "// rule: 23.2\n// expect: run\nfn main() {}\n",
				"23/bad_kw/fn.chi":   "pub let x = 1\n",
			},
			wantSub: "cannot be reached",
		},
		{
			name: "unreachable_reserved_module",
			ver:  "v0.0.7",
			files: map[string]string{
				"23/bad_res/main.chi":  "// rule: 23.2\n// expect: run\nfn main() {}\n",
				"23/bad_res/while.chi": "pub let x = 1\n",
			},
			wantSub: "cannot be reached",
		},
		{
			name: "unreachable_predeclared_module",
			ver:  "v0.0.7",
			files: map[string]string{
				"23/bad_pre/main.chi":  "// rule: 23.2\n// expect: run\nfn main() {}\n",
				"23/bad_pre/print.chi": "pub let x = 1\n",
			},
			wantSub: "cannot be reached",
		},
		{
			name: "wrong_dir_name_form",
			ver:  "v0.0.7",
			files: map[string]string{
				"23/BadName/main.chi": "// rule: 23.1\n// expect: run\nfn main() {}\n",
			},
			wantSub: "lower case words",
		},
		{
			name: "two_digit_dir_name",
			ver:  "v0.0.7",
			files: map[string]string{
				"23/10/main.chi": "// rule: 23.1\n// expect: run\nfn main() {}\n",
			},
			wantSub: "not two digits",
		},
		{
			name: "unreached_module",
			ver:  "v0.0.7",
			files: map[string]string{
				"23/unreached/main.chi":   "// rule: 23.1\n// expect: run\nfn main() {}\n",
				"23/unreached/unused.chi": "pub let x = 1\n",
			},
			wantSub: "not reached from main.chi",
		},
		{
			name: "non_chi_file_in_dir",
			ver:  "v0.0.7",
			files: map[string]string{
				"23/stray/main.chi":  "// rule: 23.1\n// expect: run\nfn main() {}\n",
				"23/stray/notes.txt": "hello\n",
			},
			wantSub: "non-.chi",
		},
	}
	for _, tc := range badDiscover {
		tc := tc
		t.Run("reject/"+tc.name, func(t *testing.T) {
			t.Parallel()
			root := filepath.Join(t.TempDir(), tc.ver)
			writeFiles(t, root, tc.files)
			for _, d := range tc.mkdirs {
				if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(d)), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			_, err := discoverTests(root)
			checkErrSubstr(t, err, tc.wantSub)
			errs := checkSuiteFormat(root, specRules)
			if len(errs) == 0 || !strings.Contains(strings.Join(errs, "\n"), tc.wantSub) {
				t.Fatalf("checkSuiteFormat = %v, want substring %q", errs, tc.wantSub)
			}
		})
	}

	t.Run("reject/header_in_other_module", func(t *testing.T) {
		t.Parallel()
		root := filepath.Join(t.TempDir(), "v0.0.7")
		writeFiles(t, root, map[string]string{
			"23/mod_hdr/main.chi":  "// rule: 23.1\n// expect: run\nimport score\n\nfn main() {}\n",
			"23/mod_hdr/score.chi": "// rule: 23.1\n// expect: run\npub let x = 1\n",
		})
		errs := checkSuiteFormat(root, specRules)
		if len(errs) == 0 || !strings.Contains(strings.Join(errs, "\n"), "non-main module must not have a test header") {
			t.Fatalf("checkSuiteFormat = %v, want non-main header error", errs)
		}
	})

	t.Run("reject/single_file_expect_names_module", func(t *testing.T) {
		t.Parallel()
		root := filepath.Join(t.TempDir(), "v0.0.7")
		writeFiles(t, root, map[string]string{
			"23/single_bad.chi": "// rule: 23.5\n// expect: compile-error E3010 score.chi line 4 column 9\nfn main() {}\n",
		})
		errs := checkSuiteFormat(root, specRules)
		if len(errs) == 0 || !strings.Contains(strings.Join(errs, "\n"), "single-file test must not name another module") {
			t.Fatalf("checkSuiteFormat = %v, want single-file module error", errs)
		}
	})

	t.Run("reject/expect_names_missing_module_file", func(t *testing.T) {
		t.Parallel()
		root := filepath.Join(t.TempDir(), "v0.0.7")
		writeFiles(t, root, map[string]string{
			"23/ghost_mod/main.chi":  "// rule: 23.5\n// expect: compile-error E3010 ghost.chi line 4 column 9\nimport score\n\nfn main() {}\n",
			"23/ghost_mod/score.chi": "pub let x = 1\n",
		})
		errs := checkSuiteFormat(root, specRules)
		if len(errs) == 0 || !strings.Contains(strings.Join(errs, "\n"), `expected module file "ghost.chi" does not exist`) {
			t.Fatalf("checkSuiteFormat = %v, want missing module file error", errs)
		}
	})

	t.Run("reject/stop_expect_names_missing_module_file", func(t *testing.T) {
		t.Parallel()
		root := filepath.Join(t.TempDir(), "v0.0.7")
		writeFiles(t, root, map[string]string{
			"23/ghost_stop/main.chi":  "// rule: 23.1\n// expect: stop R0201 ghost.chi line 4 column 9\nimport score\n\nfn main() {}\n",
			"23/ghost_stop/score.chi": "pub let x = 1\n",
		})
		errs := checkSuiteFormat(root, specRules)
		if len(errs) == 0 || !strings.Contains(strings.Join(errs, "\n"), `expected module file "ghost.chi" does not exist`) {
			t.Fatalf("checkSuiteFormat = %v, want missing module file error", errs)
		}
	})

	t.Run("reject/single_file_stop_expect_names_module", func(t *testing.T) {
		t.Parallel()
		root := filepath.Join(t.TempDir(), "v0.0.7")
		writeFiles(t, root, map[string]string{
			"23/single_stop_bad.chi": "// rule: 23.1\n// expect: stop R0201 score.chi line 4 column 9\nfn main() {}\n",
		})
		errs := checkSuiteFormat(root, specRules)
		if len(errs) == 0 || !strings.Contains(strings.Join(errs, "\n"), "single-file test must not name another module") {
			t.Fatalf("checkSuiteFormat = %v, want single-file module error", errs)
		}
	})

	t.Run("case_mismatch_for_missing_import", func(t *testing.T) {
		t.Parallel()
		root := filepath.Join(t.TempDir(), "v0.0.7")
		writeFiles(t, root, map[string]string{
			"23/wrong_case/main.chi":  "// rule: 23.2\n// expect: compile-error E3008 line 3 column 8\nimport score\n\nfn main() {}\n",
			"23/wrong_case/Score.chi": "pub let x = 1\n",
		})
		got, err := discoverTests(root)
		if err != nil || len(got) != 1 {
			t.Fatalf("discoverTests = (%v, %v), want 1 test", got, err)
		}
		if errs := checkSuiteFormat(root, specRules); len(errs) != 0 {
			t.Fatalf("checkSuiteFormat errors: %v", errs)
		}
	})

	t.Run("unreached_module_exception_and_stale", func(t *testing.T) {
		t.Parallel()
		root := filepath.Join(t.TempDir(), "v0.0.7")
		writeFiles(t, root, map[string]string{
			"23/exc/main.chi":   "// rule: 23.1\n// expect: run\nimport used\n\nfn main() {}\n",
			"23/exc/used.chi":   "pub let x = 1\n",
			"23/exc/unused.chi": "pub let y = 2\n",
		})
		dir := filepath.Join(root, "23", "exc")
		checkErrSubstr(t, validateMultiModuleDirWithExceptions(dir, nil), "not reached from main.chi")
		exc := map[string]bool{"23/exc/unused.chi": true}
		checkErrSubstr(t, validateMultiModuleDirWithExceptions(dir, exc), "")
		checkErrSubstr(t, validateUnreachedModuleExceptions(exc, []string{root}), "")
		checkErrSubstr(t, validateUnreachedModuleExceptions(map[string]bool{"23/exc/missing.chi": true}, []string{root}), "does not exist")
		checkErrSubstr(t, validateUnreachedModuleExceptions(map[string]bool{"23/exc/used.chi": true}, []string{root}), "already reached")
	})
}

func TestHeaderModuleExpect(t *testing.T) {
	t.Parallel()

	t.Run("compile_error_other_module", func(t *testing.T) {
		t.Parallel()
		src := "// rule: 23.5\n// expect: compile-error E3010 score.chi line 4 column 9\nfn main() {}\n"
		hdr, issues := parseTestHeader([]byte(src))
		if len(issues) != 0 {
			t.Fatalf("unexpected issues: %v", issues)
		}
		if hdr.kind != expectCompileError || hdr.file != "score.chi" || hdr.code != "E3010" || hdr.line != 4 || hdr.column != 9 {
			t.Fatalf("hdr = %+v", hdr)
		}
		if len(hdr.errors) != 1 || hdr.errors[0].file != "score.chi" {
			t.Fatalf("hdr.errors = %+v", hdr.errors)
		}
	})

	t.Run("stop_other_module", func(t *testing.T) {
		t.Parallel()
		src := "// rule: 23.12\n// expect: stop R0201 score.chi line 3 column 12\nfn main() {}\n"
		hdr, issues := parseTestHeader([]byte(src))
		if len(issues) != 0 {
			t.Fatalf("unexpected issues: %v", issues)
		}
		if hdr.kind != expectStop || hdr.file != "score.chi" || hdr.code != "R0201" || hdr.line != 3 || hdr.column != 12 {
			t.Fatalf("hdr = %+v", hdr)
		}
	})

	t.Run("multi_error_across_modules_in_order", func(t *testing.T) {
		t.Parallel()
		src := "// rule: 23.3\n" +
			"// expect: compile-error E3001 line 10 column 5\n" +
			"// expect: compile-error E3010 a.chi line 2 column 9\n" +
			"// expect: compile-error E4001 a.chi line 5 column 3\n" +
			"// expect: compile-error E3001 b.chi line 1 column 1\n" +
			"fn main() {}\n"
		hdr, issues := parseTestHeader([]byte(src))
		if len(issues) != 0 {
			t.Fatalf("unexpected issues: %v", issues)
		}
		if len(hdr.errors) != 4 || hdr.errors[0].file != "" || hdr.errors[1].file != "a.chi" || hdr.errors[3].file != "b.chi" {
			t.Fatalf("hdr.errors = %+v", hdr.errors)
		}
	})

	badHeaders := []struct {
		name, src, wantSub string
	}{
		{
			"explicit_main_chi",
			"// rule: 23.1\n// expect: compile-error E3001 main.chi line 4 column 1\nfn main() {}\n",
			"main.chi must be omitted",
		},
		{
			"invalid_module_name",
			"// rule: 23.1\n// expect: stop R0201 Score.chi line 4 column 1\nfn main() {}\n",
			"invalid module file",
		},
		{
			"same_module_out_of_order",
			"// rule: 23.3\n// expect: compile-error E3001 a.chi line 5 column 1\n// expect: compile-error E3001 a.chi line 2 column 1\nfn main() {}\n",
			"out of order",
		},
		{
			"main_after_other_module",
			"// rule: 23.3\n// expect: compile-error E3001 a.chi line 2 column 1\n// expect: compile-error E3001 line 5 column 1\nfn main() {}\n",
			"main module must come before",
		},
		{
			"return_to_earlier_module",
			"// rule: 23.3\n// expect: compile-error E3001 a.chi line 2 column 1\n// expect: compile-error E3001 b.chi line 2 column 1\n// expect: compile-error E3001 a.chi line 5 column 1\nfn main() {}\n",
			"out of order after errors in another module",
		},
	}
	for _, tc := range badHeaders {
		tc := tc
		t.Run("reject/"+tc.name, func(t *testing.T) {
			t.Parallel()
			_, issues := parseTestHeader([]byte(tc.src))
			if len(issues) == 0 || !strings.Contains(issues[0].msg, tc.wantSub) {
				t.Fatalf("issues = %v, want substring %q", issues, tc.wantSub)
			}
		})
	}
}

// TestMultiModuleHelperProcess is a fake compiler/interpreter for multi-module
// runner tests. It checks the exact files present in the working directory.
func TestMultiModuleHelperProcess(t *testing.T) {
	if os.Getenv("CHIDOLI_FAKE_HELPER") != "multimod" {
		return
	}
	var args []string
	for i, a := range os.Args {
		if a == "--" {
			args = os.Args[i+1:]
			break
		}
	}
	end := func(code int, stdout, stderr string) {
		fmt.Fprint(os.Stdout, stdout)
		fmt.Fprint(os.Stderr, stderr)
		os.Exit(code)
	}
	if len(args) == 0 {
		end(2, "", "no args\n")
	}
	// Verify required sibling files exist when requested.
	if req := os.Getenv("CHIDOLI_FAKE_REQUIRE_FILES"); req != "" {
		for _, f := range strings.Split(req, ",") {
			if _, err := os.Stat(f); err != nil {
				end(2, "", fmt.Sprintf("missing required file %s: %v\n", f, err))
			}
		}
	}
	// Verify ONLY the single target file exists when fmt runs (23.14).
	if os.Getenv("CHIDOLI_FAKE_REQUIRE_ALONE") == "1" {
		entries, err := os.ReadDir(".")
		if err != nil {
			end(2, "", err.Error()+"\n")
		}
		if len(entries) != 1 {
			var names []string
			for _, e := range entries {
				names = append(names, e.Name())
			}
			end(2, "", fmt.Sprintf("expected single file in dir, got %v\n", names))
		}
	}
	switch args[0] {
	case "build":
		if _, err := os.Stat(args[1]); err != nil {
			end(2, "", fmt.Sprintf("missing source %s\n", args[1]))
		}
		code := 0
		if s := os.Getenv("CHIDOLI_FAKE_BUILD_EXIT"); s != "" {
			fmt.Sscanf(s, "%d", &code)
		}
		if code == 0 {
			self, _ := os.Executable()
			exe := strings.TrimSuffix(args[1], ".chi")
			script := fmt.Sprintf("#!/bin/sh\nexec '%s' -test.run=^TestMultiModuleHelperProcess$ -- run-exe\n",
				strings.ReplaceAll(self, "'", `'\''`))
			if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
				end(2, "", err.Error()+"\n")
			}
			for i := 0; i+1 < len(args); i++ {
				if args[i] == "--emit-c" {
					if err := os.WriteFile(args[i+1], []byte("/* fake c */\n"), 0o644); err != nil {
						end(2, "", err.Error()+"\n")
					}
				}
			}
		}
		end(code, os.Getenv("CHIDOLI_FAKE_BUILD_STDOUT"), os.Getenv("CHIDOLI_FAKE_BUILD_STDERR"))
	case "check", "fmt":
		if args[0] == "fmt" {
			mod := os.Getenv("CHIDOLI_FAKE_FMT_MODIFY")
			if mod == "1" || mod == "all" {
				hasCheck := false
				var target string
				for _, a := range args[1:] {
					if a == "--check" {
						hasCheck = true
					} else if strings.HasSuffix(a, ".chi") {
						target = a
					}
				}
				if (mod == "all" || hasCheck) && target != "" {
					if err := os.WriteFile(target, []byte("// modified by fmt\n"), 0o644); err != nil {
						end(2, "", err.Error()+"\n")
					}
				}
			}
		}
		code := 0
		if s := os.Getenv("CHIDOLI_FAKE_CMD_EXIT"); s != "" {
			fmt.Sscanf(s, "%d", &code)
		}
		end(code, os.Getenv("CHIDOLI_FAKE_CMD_STDOUT"), os.Getenv("CHIDOLI_FAKE_CMD_STDERR"))
	case "run":
		// Record or replay of a multi-module external program.
		mode := ""
		var recFile string
		for i := 1; i < len(args); i++ {
			if args[i] == "--record" && i+1 < len(args) {
				mode, recFile = "record", args[i+1]
			}
			if args[i] == "--replay" && i+1 < len(args) {
				mode, recFile = "replay", args[i+1]
			}
		}
		switch mode {
		case "record":
			if err := os.WriteFile(recFile, []byte(os.Getenv("CHIDOLI_FAKE_RECORD_CONTENT")), 0o644); err != nil {
				end(3, "", err.Error()+"\n")
			}
			end(0, os.Getenv("CHIDOLI_FAKE_RUN_STDOUT"), "")
		case "replay":
			switch recFile {
			case recordName:
				end(0, os.Getenv("CHIDOLI_FAKE_RUN_STDOUT"), "")
			case cutRecordName, misfitRecordName:
				end(101, os.Getenv("CHIDOLI_FAKE_CUT_STDOUT"), os.Getenv("CHIDOLI_FAKE_CUT_STDERR"))
			}
		}
		end(2, "", fmt.Sprintf("unexpected run args %v\n", args))
	case "fake-cc":
		if len(args) == 2 && args[1] == "--version" {
			end(0, "clang version 18.1.0\n", "")
		}
		var outPath, cPath string
		for i := 1; i < len(args); i++ {
			if args[i] == "-o" && i+1 < len(args) {
				outPath = args[i+1]
				i++
			} else if strings.HasSuffix(args[i], ".c") {
				cPath = args[i]
			}
		}
		if outPath == "" || cPath == "" {
			end(2, "", fmt.Sprintf("unexpected fake-cc args %v\n", args))
		}
		if _, err := os.Stat(cPath); err != nil {
			end(2, "", fmt.Sprintf("missing c file %s\n", cPath))
		}
		self, _ := os.Executable()
		script := fmt.Sprintf("#!/bin/sh\nexec '%s' -test.run=^TestMultiModuleHelperProcess$ -- run-exe\n",
			strings.ReplaceAll(self, "'", `'\''`))
		if err := os.WriteFile(outPath, []byte(script), 0o755); err != nil {
			end(2, "", err.Error()+"\n")
		}
		end(0, "", "")
	case "run-exe":
		code := 0
		if s := os.Getenv("CHIDOLI_FAKE_RUN_EXIT"); s != "" {
			fmt.Sscanf(s, "%d", &code)
		}
		end(code, os.Getenv("CHIDOLI_FAKE_RUN_STDOUT"), os.Getenv("CHIDOLI_FAKE_RUN_STDERR"))
	default:
		// Interpreter invocation: [<version>] main.chi [--virtual-clock | --replay <file>]
		recVer := currentVersion()
		if len(args) > 1 && strings.HasPrefix(args[0], "v") && !strings.HasSuffix(args[0], ".chi") {
			recVer, args = args[0], args[1:]
		}
		if _, err := os.Stat(args[0]); err != nil {
			end(2, "", fmt.Sprintf("missing source %s\n", args[0]))
		}
		for i := 1; i+1 < len(args); i++ {
			if args[i] == "--replay" {
				if raw, err := os.ReadFile(args[i+1]); err != nil || !strings.HasPrefix(string(raw), "chidoli-record "+recVer+"\n") {
					end(2, "", fmt.Sprintf("%s is no record of %s (%v)\n", args[i+1], recVer, err))
				}
				switch args[i+1] {
				case recordName:
					end(0, os.Getenv("CHIDOLI_FAKE_RUN_STDOUT"), "")
				case cutRecordName, misfitRecordName:
					end(101, os.Getenv("CHIDOLI_FAKE_CUT_STDOUT"), os.Getenv("CHIDOLI_FAKE_CUT_STDERR"))
				}
			}
		}
		code := 0
		if s := os.Getenv("CHIDOLI_FAKE_INTERP_EXIT"); s != "" {
			fmt.Sscanf(s, "%d", &code)
		} else if s := os.Getenv("CHIDOLI_FAKE_RUN_EXIT"); s != "" {
			fmt.Sscanf(s, "%d", &code)
		}
		out, hasOut := os.LookupEnv("CHIDOLI_FAKE_INTERP_STDOUT")
		if !hasOut {
			out = os.Getenv("CHIDOLI_FAKE_RUN_STDOUT")
		}
		errOut, hasErrOut := os.LookupEnv("CHIDOLI_FAKE_INTERP_STDERR")
		if !hasErrOut {
			errOut = os.Getenv("CHIDOLI_FAKE_RUN_STDERR")
		}
		end(code, out, errOut)
	}
}

func makeMultiModFakeBin(t *testing.T) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "fake-multimod")
	script := fmt.Sprintf("#!/bin/sh\nexec '%s' -test.run=^TestMultiModuleHelperProcess$ -- \"$@\"\n",
		strings.ReplaceAll(self, "'", `'\''`))
	syscall.ForkLock.RLock()
	err = os.WriteFile(bin, []byte(script), 0o755)
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	return bin
}

func makeMultiModFakeCC(t *testing.T) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "fake-multimod-cc")
	script := fmt.Sprintf("#!/bin/sh\nexec '%s' -test.run=^TestMultiModuleHelperProcess$ -- fake-cc \"$@\"\n",
		strings.ReplaceAll(self, "'", `'\''`))
	syscall.ForkLock.RLock()
	err = os.WriteFile(bin, []byte(script), 0o755)
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestRunnerMultiModule(t *testing.T) {
	t.Parallel()
	bin := makeMultiModFakeBin(t)
	cc := makeMultiModFakeCC(t)

	// 1. Run test + --emit-c (ASan) test: both main.chi and score.chi must be staged.
	t.Run("run_and_emit_c", func(t *testing.T) {
		t.Parallel()
		root := filepath.Join(t.TempDir(), "v0.0.7")
		mainSrc := "// rule: 23.1\n// expect: run\n// stdout:\n// 7\n// end\nimport score\n\nfn main() {\n    print(score.total(3, 4))\n}\n"
		writeFiles(t, root, map[string]string{
			"23/game/main.chi":  mainSrc,
			"23/game/score.chi": "pub fn total(a: i64, b: i64) -> i64 {\n    return a + b\n}\n",
		})
		mainPath := filepath.ToSlash(filepath.Join(root, "23/game/main.chi"))
		hdr, issues := parseTestHeader([]byte(mainSrc))
		if len(issues) != 0 {
			t.Fatal(issues)
		}
		env := []string{
			"CHIDOLI_FAKE_HELPER=multimod",
			"CHIDOLI_FAKE_REQUIRE_FILES=main.chi,score.chi",
			"CHIDOLI_FAKE_RUN_STDOUT=7\n",
		}
		for _, kind := range []implKind{implCompiler, implInterp} {
			r := testRunner{kind: kind, bin: bin, env: env}
			checkErrSubstr(t, r.runTest(t.TempDir(), mainPath, []byte(mainSrc), hdr), "")
		}
		rASan := testRunner{kind: implCompiler, bin: bin, cc: cc, sanitize: sanitizeAddress, env: env}
		checkErrSubstr(t, rASan.runTest(t.TempDir(), mainPath, []byte(mainSrc), hdr), "")
	})

	// 2. Stop in another module: expects stop[R0201] score.chi:2:12:, rejects main.chi:2:12:.
	t.Run("stop_in_other_module", func(t *testing.T) {
		t.Parallel()
		root := filepath.Join(t.TempDir(), "v0.0.7")
		mainSrc := "// rule: 23.12\n// expect: stop R0201 score.chi line 2 column 12\nimport score\n\nfn main() {\n    print(score.bad())\n}\n"
		writeFiles(t, root, map[string]string{
			"23/stop_mod/main.chi":  mainSrc,
			"23/stop_mod/score.chi": "pub fn bad() -> i32 {\n    let a: [1]i32 = [0]\n    return a[1]\n}\n",
		})
		mainPath := filepath.ToSlash(filepath.Join(root, "23/stop_mod/main.chi"))
		hdr, _ := parseTestHeader([]byte(mainSrc))
		for _, kind := range []implKind{implCompiler, implInterp} {
			rOK := testRunner{kind: kind, bin: bin, env: []string{
				"CHIDOLI_FAKE_HELPER=multimod",
				"CHIDOLI_FAKE_REQUIRE_FILES=main.chi,score.chi",
				"CHIDOLI_FAKE_RUN_EXIT=101",
				"CHIDOLI_FAKE_RUN_STDERR=stop[R0201] score.chi:2:12: bounds\n",
			}}
			checkErrSubstr(t, rOK.runTest(t.TempDir(), mainPath, []byte(mainSrc), hdr), "")

			rWrongPath := testRunner{kind: kind, bin: bin, env: []string{
				"CHIDOLI_FAKE_HELPER=multimod",
				"CHIDOLI_FAKE_RUN_EXIT=101",
				"CHIDOLI_FAKE_RUN_STDERR=stop[R0201] main.chi:2:12: bounds\n",
			}}
			checkErrSubstr(t, rWrongPath.runTest(t.TempDir(), mainPath, []byte(mainSrc), hdr), "does not start with")
		}
	})

	// 3. Compile-error in another module, including help line requirement on partial code (E1003 && in score.chi).
	t.Run("compile_error_and_help_in_other_module", func(t *testing.T) {
		t.Parallel()
		root := filepath.Join(t.TempDir(), "v0.0.7")
		mainSrc := "// rule: 23.3\n// expect: compile-error E1003 score.chi line 2 column 14\nimport score\n\nfn main() {}\n"
		writeFiles(t, root, map[string]string{
			"23/err_mod/main.chi":  mainSrc,
			"23/err_mod/score.chi": "pub fn ok() -> bool {\n    return a && b\n}\n",
		})
		mainPath := filepath.ToSlash(filepath.Join(root, "23/err_mod/main.chi"))
		hdr, _ := parseTestHeader([]byte(mainSrc))

		rOK := testRunner{kind: implCompiler, bin: bin, env: []string{
			"CHIDOLI_FAKE_HELPER=multimod",
			"CHIDOLI_FAKE_REQUIRE_FILES=main.chi,score.chi",
			"CHIDOLI_FAKE_BUILD_EXIT=1",
			"CHIDOLI_FAKE_BUILD_STDERR=error[E1003] score.chi:2:14: disallowed\nhelp: Write `and`, `or`, `not`.\n",
		}}
		checkErrSubstr(t, rOK.runTest(t.TempDir(), mainPath, []byte(mainSrc), hdr), "")

		// Missing required help line for && in score.chi must fail!
		rNoHelp := testRunner{kind: implCompiler, bin: bin, env: []string{
			"CHIDOLI_FAKE_HELPER=multimod",
			"CHIDOLI_FAKE_BUILD_EXIT=1",
			"CHIDOLI_FAKE_BUILD_STDERR=error[E1003] score.chi:2:14: disallowed\n",
		}}
		checkErrSubstr(t, rNoHelp.runTest(t.TempDir(), mainPath, []byte(mainSrc), hdr), "missing required help line")

		// Wrong file path in diagnostic must fail!
		rWrongFile := testRunner{kind: implCompiler, bin: bin, env: []string{
			"CHIDOLI_FAKE_HELPER=multimod",
			"CHIDOLI_FAKE_BUILD_EXIT=1",
			"CHIDOLI_FAKE_BUILD_STDERR=error[E1003] main.chi:2:14: disallowed\nhelp: Write `and`, `or`, `not`.\n",
		}}
		checkErrSubstr(t, rWrongFile.runTest(t.TempDir(), mainPath, []byte(mainSrc), hdr), "does not start with")
	})
}

func TestRunnerMultiModuleCheck(t *testing.T) {
	t.Parallel()
	bin := makeMultiModFakeBin(t)
	root := filepath.Join(t.TempDir(), "v0.0.7")
	// Import order is main -> b -> a -> c (BFS, 23.3), and unused.chi is not imported.
	mainSrc := "// rule: 23.3\n// expect: run\nimport b\nimport a\n\nfn main() {\n    let x: [2]i32 = [1, 2]\n    let y = copy(x)\n    print(y[0])\n}\n"
	writeFiles(t, root, map[string]string{
		"23/check_mod/main.chi":   mainSrc,
		"23/check_mod/b.chi":      "import c\n\npub fn fb() -> [2]i32 {\n    let x: [2]i32 = [1, 2]\n    return copy(x)\n}\n",
		"23/check_mod/a.chi":      "pub fn fa() -> [2]i32 {\n    let x: [2]i32 = [1, 2]\n    return copy(x)\n}\n",
		"23/check_mod/c.chi":      "pub fn fc() -> [2]i32 {\n    let x: [2]i32 = [1, 2]\n    return copy(x)\n}\n",
		"23/check_mod/unused.chi": "pub fn fu() -> [2]i32 {\n    let x: [2]i32 = [1, 2]\n    return copy(x)\n}\n",
	})
	mainPath := filepath.ToSlash(filepath.Join(root, "23/check_mod/main.chi"))
	hdr, _ := parseTestHeader([]byte(mainSrc))

	wantOut := "main.chi:8:13: copy of 8 bytes\n" +
		"b.chi:5:12: copy of 8 bytes\n" +
		"a.chi:3:12: copy of 8 bytes\n" +
		"c.chi:3:12: copy of 8 bytes\n"
	rOK := testRunner{kind: implCompiler, bin: bin, env: []string{
		"CHIDOLI_FAKE_HELPER=multimod",
		"CHIDOLI_FAKE_REQUIRE_FILES=main.chi,b.chi,a.chi,c.chi",
		"CHIDOLI_FAKE_CMD_STDOUT=" + wantOut,
	}}
	checkErrSubstr(t, runCheckConformanceTest(rOK, t.TempDir(), mainPath, []byte(mainSrc), hdr, []int{8, 8, 8, 8}), "")

	// Wrong module order (alphabetical instead of 23.3 BFS) must fail!
	wrongOrder := "main.chi:8:13: copy of 8 bytes\n" +
		"a.chi:3:12: copy of 8 bytes\n" +
		"b.chi:5:12: copy of 8 bytes\n" +
		"c.chi:3:12: copy of 8 bytes\n"
	rWrong := testRunner{kind: implCompiler, bin: bin, env: []string{
		"CHIDOLI_FAKE_HELPER=multimod",
		"CHIDOLI_FAKE_CMD_STDOUT=" + wrongOrder,
	}}
	checkErrSubstr(t, runCheckConformanceTest(rWrong, t.TempDir(), mainPath, []byte(mainSrc), hdr, []int{8, 8, 8, 8}), "b.chi:5:12: copy of ")
}

func TestRunnerMultiModuleFmt(t *testing.T) {
	t.Parallel()
	bin := makeMultiModFakeBin(t)

	// Phase 1-3 error in score.chi: fmt runs on main.chi alone (expects clean 0),
	// on other.chi alone (expects clean 0, not score.chi's error), and on
	// score.chi alone (expects E1005 with help line), each without the other files.
	t.Run("phase_1_to_3_error_in_other_module", func(t *testing.T) {
		t.Parallel()
		root := filepath.Join(t.TempDir(), "v0.0.7")
		mainSrc := "// rule: 23.3\n// expect: compile-error E1005 score.chi line 2 column 13\nimport score\nimport other\n\nfn main() {}\n"
		scoreSrc := "pub fn f() {\n    let x = 1;\n}\n"
		otherSrc := "pub fn g() {}\n"
		writeFiles(t, root, map[string]string{
			"23/fmt_err/main.chi":  mainSrc,
			"23/fmt_err/score.chi": scoreSrc,
			"23/fmt_err/other.chi": otherSrc,
		})
		mainPath := filepath.ToSlash(filepath.Join(root, "23/fmt_err/main.chi"))
		scorePath := filepath.ToSlash(filepath.Join(root, "23/fmt_err/score.chi"))
		otherPath := filepath.ToSlash(filepath.Join(root, "23/fmt_err/other.chi"))
		hdr, _ := parseTestHeader([]byte(mainSrc))

		// main.chi has no error of its own -> fmt --check expects exit 0, with only main.chi in dir.
		rMain := testRunner{kind: implCompiler, bin: bin, env: []string{
			"CHIDOLI_FAKE_HELPER=multimod",
			"CHIDOLI_FAKE_REQUIRE_ALONE=1",
			"CHIDOLI_FAKE_CMD_EXIT=0",
		}}
		checkErrSubstr(t, runFmtCorpusFile(rMain, t.TempDir(), mainPath, mainPath, []byte(mainSrc), hdr, 0), "")

		// other.chi is another non-main module without an error -> fmt --check expects exit 0.
		if _, phase1To3, err := isPhase1To3ErrorForFile([]byte(otherSrc), otherPath, true, hdr); err != nil || phase1To3 {
			t.Fatalf("isPhase1To3ErrorForFile(other.chi) = (%v, %v), want (false, nil)", phase1To3, err)
		}
		checkErrSubstr(t, runFmtCorpusFile(rMain, t.TempDir(), mainPath, otherPath, []byte(otherSrc), hdr, 0), "")

		// score.chi has E1005 -> fmt and fmt --check expect exit 1 + E1005 + help, with only score.chi in dir.
		rScore := testRunner{kind: implCompiler, bin: bin, env: []string{
			"CHIDOLI_FAKE_HELPER=multimod",
			"CHIDOLI_FAKE_REQUIRE_ALONE=1",
			"CHIDOLI_FAKE_CMD_EXIT=1",
			"CHIDOLI_FAKE_CMD_STDERR=error[E1005] score.chi:2:13: semicolon\nhelp: Remove `;`.\n",
		}}
		checkErrSubstr(t, runFmtCorpusFile(rScore, t.TempDir(), mainPath, scorePath, []byte(scoreSrc), hdr, 0), "")

		// Missing help line on score.chi must fail!
		rScoreNoHelp := testRunner{kind: implCompiler, bin: bin, env: []string{
			"CHIDOLI_FAKE_HELPER=multimod",
			"CHIDOLI_FAKE_REQUIRE_ALONE=1",
			"CHIDOLI_FAKE_CMD_EXIT=1",
			"CHIDOLI_FAKE_CMD_STDERR=error[E1005] score.chi:2:13: semicolon\n",
		}}
		checkErrSubstr(t, runFmtCorpusFile(rScoreNoHelp, t.TempDir(), mainPath, scorePath, []byte(scoreSrc), hdr, 0), "missing required help line")
	})

	// Second module with its own phase 1-3 error hidden by an earlier module's
	// phase 1-3 error (23.3): fmt uses fmtExtraModuleErrors, with help checks,
	// and stale/duplicate/invalid/non-phase-1-3/single-file entries fail validation.
	t.Run("extra_module_error_table", func(t *testing.T) {
		t.Parallel()
		root := filepath.Join(t.TempDir(), "v0.0.7")
		mainSrc := "// rule: 23.3\n// expect: compile-error E1005 a.chi line 2 column 13\nimport a\nimport b\n\nfn main() {}\n"
		aSrc := "pub fn fa() {\n    let x = 1;\n}\n"
		bSrc := "pub fn fb() -> bool {\n    return x && y\n}\n"
		singleSrc := "// rule: 23.1\n// expect: run\nfn main() {}\n"
		writeFiles(t, root, map[string]string{
			"23/two_errs/main.chi": mainSrc,
			"23/two_errs/a.chi":    aSrc,
			"23/two_errs/b.chi":    bSrc,
			"23/single.chi":        singleSrc,
		})
		mainPath := filepath.ToSlash(filepath.Join(root, "23/two_errs/main.chi"))
		bPath := filepath.ToSlash(filepath.Join(root, "23/two_errs/b.chi"))
		singlePath := filepath.ToSlash(filepath.Join(root, "23/single.chi"))
		hdr, _ := parseTestHeader([]byte(mainSrc))

		extra := map[string]expectedError{
			"23/two_errs/b.chi": {code: "E1003", line: 2, column: 14},
		}
		checkErrSubstr(t, validateFmtExtraModuleErrors(extra, []string{mainPath, singlePath}), "")
		// Entry naming no file of a test must fail.
		checkErrSubstr(t, validateFmtExtraModuleErrors(map[string]expectedError{
			"23/two_errs/missing.chi": {code: "E1005", line: 1, column: 1},
		}, []string{mainPath}), "does not name any file")
		// Entry for a single-file test must fail (never used).
		checkErrSubstr(t, validateFmtExtraModuleErrors(map[string]expectedError{
			"23/single.chi": {code: "E1005", line: 3, column: 1},
		}, []string{mainPath, singlePath}), "single-file test")
		// Invalid entries (empty code, line < 1, column < 1) must fail.
		checkErrSubstr(t, validateFmtExtraModuleErrors(map[string]expectedError{
			"23/two_errs/b.chi": {code: "", line: 2, column: 14},
		}, []string{mainPath}), "has invalid error")
		checkErrSubstr(t, validateFmtExtraModuleErrors(map[string]expectedError{
			"23/two_errs/b.chi": {code: "E1003", line: 0, column: 14},
		}, []string{mainPath}), "has invalid error")
		checkErrSubstr(t, validateFmtExtraModuleErrors(map[string]expectedError{
			"23/two_errs/b.chi": {code: "E1003", line: 2, column: 0},
		}, []string{mainPath}), "has invalid error")
		// Entry duplicating what the header already names for a.chi must fail.
		checkErrSubstr(t, validateFmtExtraModuleErrors(map[string]expectedError{
			"23/two_errs/a.chi": {code: "E1005", line: 2, column: 13},
		}, []string{mainPath}), "already named in the header")
		// Entry that is not a phase 1-3 error must fail.
		checkErrSubstr(t, validateFmtExtraModuleErrors(map[string]expectedError{
			"23/two_errs/b.chi": {code: "E4001", line: 2, column: 14},
		}, []string{mainPath}), "not a phase 1-3 error")

		rOK := testRunner{kind: implCompiler, bin: bin, env: []string{
			"CHIDOLI_FAKE_HELPER=multimod",
			"CHIDOLI_FAKE_REQUIRE_ALONE=1",
			"CHIDOLI_FAKE_CMD_EXIT=1",
			"CHIDOLI_FAKE_CMD_STDERR=error[E1003] b.chi:2:14: disallowed\nhelp: Write `and`, `or`, `not`.\n",
		}}
		checkErrSubstr(t, runFmtCorpusFileWithExtra(rOK, t.TempDir(), mainPath, bPath, []byte(bSrc), hdr, 0, extra), "")

		// Missing required help line for && in b.chi must fail!
		rNoHelp := testRunner{kind: implCompiler, bin: bin, env: []string{
			"CHIDOLI_FAKE_HELPER=multimod",
			"CHIDOLI_FAKE_REQUIRE_ALONE=1",
			"CHIDOLI_FAKE_CMD_EXIT=1",
			"CHIDOLI_FAKE_CMD_STDERR=error[E1003] b.chi:2:14: disallowed\n",
		}}
		checkErrSubstr(t, runFmtCorpusFileWithExtra(rNoHelp, t.TempDir(), mainPath, bPath, []byte(bSrc), hdr, 0, extra), "missing required help line")

		// A bare-path entry in helpDueEntries/helpNotDueEntries must decide only
		// for the header's error, never for an extra module error in b.chi.
		mainHelpSrc := "// rule: 23.3\n// expect: compile-error E2001 a.chi line 2 column 13\nimport a\nimport b\n\nfn main() {}\n"
		aHelpSrc := "import c\npub fn fa() {\n    let x = f[i32](1)\n}\n"
		bHelpSrc := "import c\npub fn fb() {\n    let x = f[i32](1)\n}\n"
		writeFiles(t, root, map[string]string{
			"23/help_bare/main.chi": mainHelpSrc,
			"23/help_bare/a.chi":    aHelpSrc,
			"23/help_bare/b.chi":    bHelpSrc,
		})
		mhPath := filepath.ToSlash(filepath.Join(root, "23/help_bare/main.chi"))
		ahPath := filepath.ToSlash(filepath.Join(root, "23/help_bare/a.chi"))
		bhPath := filepath.ToSlash(filepath.Join(root, "23/help_bare/b.chi"))
		hdrH, _ := parseTestHeader([]byte(mainHelpSrc))
		extraH := map[string]expectedError{
			"23/help_bare/b.chi": {code: "E2001", line: 3, column: 19},
		}
		bareDue := map[string]bool{mhPath: true}
		bareNotDue := map[string]bool{mhPath: true}
		placedKey := helpDiagKey(mhPath, expectedError{file: "b.chi", code: "E2001", line: 3, column: 19})

		rAWithHelp := testRunner{kind: implCompiler, bin: bin, env: []string{
			"CHIDOLI_FAKE_HELPER=multimod",
			"CHIDOLI_FAKE_REQUIRE_ALONE=1",
			"CHIDOLI_FAKE_CMD_EXIT=1",
			"CHIDOLI_FAKE_CMD_STDERR=error[E2001] a.chi:2:13: bad call\nhelp: A call has no types in brackets.\n",
		}}
		// Header error in a.chi IS decided by bare path.
		checkErrSubstr(t, runFmtCorpusFileWithExtraAndHelp(rAWithHelp, t.TempDir(), mhPath, ahPath, []byte(aHelpSrc), hdrH, 0, extraH, bareDue, nil), "")

		rBNoHelp := testRunner{kind: implCompiler, bin: bin, env: []string{
			"CHIDOLI_FAKE_HELPER=multimod",
			"CHIDOLI_FAKE_REQUIRE_ALONE=1",
			"CHIDOLI_FAKE_CMD_EXIT=1",
			"CHIDOLI_FAKE_CMD_STDERR=error[E2001] b.chi:3:19: bad call\n",
		}}
		// Extra error in b.chi must NOT be decided by bare path in due or notDue.
		checkErrSubstr(t, runFmtCorpusFileWithExtraAndHelp(rBNoHelp, t.TempDir(), mhPath, bhPath, []byte(bHelpSrc), hdrH, 0, extraH, bareDue, nil), "is not classified")
		checkErrSubstr(t, runFmtCorpusFileWithExtraAndHelp(rBNoHelp, t.TempDir(), mhPath, bhPath, []byte(bHelpSrc), hdrH, 0, extraH, nil, bareNotDue), "is not classified")
		// With several errors in the header, the bare path decides for none of them.
		hdrTwo := hdrH
		hdrTwo.errors = []expectedError{
			{file: "a.chi", code: "E2001", line: 3, column: 14},
			{file: "a.chi", code: "E2001", line: 3, column: 19},
		}
		rATwo := rAWithHelp
		rATwo.env = append(append([]string{}, rAWithHelp.env[:3]...), "CHIDOLI_FAKE_CMD_STDERR=error[E2001] a.chi:3:14: bad call\nhelp: A call has no types in brackets.\n")
		checkErrSubstr(t, runFmtCorpusFileWithExtraAndHelp(rATwo, t.TempDir(), mhPath, ahPath, []byte(aHelpSrc), hdrTwo, 0, nil, bareDue, nil), "is not classified")
		// Placed key in notDue decides for b.chi even when bare path is in due.
		checkErrSubstr(t, runFmtCorpusFileWithExtraAndHelp(rBNoHelp, t.TempDir(), mhPath, bhPath, []byte(bHelpSrc), hdrH, 0, extraH, bareDue, map[string]bool{placedKey: true}), "")
		// Placed key in due decides for b.chi and requires help even when bare path is in notDue.
		checkErrSubstr(t, runFmtCorpusFileWithExtraAndHelp(rBNoHelp, t.TempDir(), mhPath, bhPath, []byte(bHelpSrc), hdrH, 0, extraH, map[string]bool{placedKey: true}, bareNotDue), "missing required help line")
	})

	// 23.3 program totals (bytes and tokens) across modules are not fmt errors
	// unless this file alone exceeds the limit (15.5, 23.14).
	t.Run("program_total_bytes_and_tokens_e9001", func(t *testing.T) {
		t.Parallel()
		root := filepath.Join(t.TempDir(), "v0.0.7")
		// Split > 4 MiB across main.chi (2.5 MiB) and b.chi (2 MiB): b.chi alone <= 4 MiB.
		mainBytes := "// rule: 23.3\n// expect: compile-error E9001 b.chi line 1 column 1\nimport b\n\nfn main() {}\n// " + strings.Repeat("x", 2_600_000) + "\n"
		bBytes := "pub let x = 1\n// " + strings.Repeat("y", 2_000_000) + "\n"
		writeFiles(t, root, map[string]string{
			"23/total_bytes/main.chi": mainBytes,
			"23/total_bytes/b.chi":    bBytes,
		})
		mainPath := filepath.ToSlash(filepath.Join(root, "23/total_bytes/main.chi"))
		bPath := filepath.ToSlash(filepath.Join(root, "23/total_bytes/b.chi"))
		hdr, _ := parseTestHeader([]byte(mainBytes))
		if _, phase1To3, err := isPhase1To3ErrorForFileWithExtra([]byte(bBytes), mainPath, bPath, true, hdr, nil); err != nil || phase1To3 {
			t.Fatalf("total bytes split across modules: got (%v, %v), want (false, nil)", phase1To3, err)
		}

		// b.chi alone > 4 MiB: fmt DOES expect E9001.
		bOverBytes := "pub let x = 1\n// " + strings.Repeat("y", limitFileSize) + "\n"
		writeFiles(t, root, map[string]string{
			"23/single_bytes/main.chi": "// rule: 23.3\n// expect: compile-error E9001 b.chi line 2 column 1\nimport b\n\nfn main() {}\n",
			"23/single_bytes/b.chi":    bOverBytes,
		})
		mainPath2 := filepath.ToSlash(filepath.Join(root, "23/single_bytes/main.chi"))
		bPath2 := filepath.ToSlash(filepath.Join(root, "23/single_bytes/b.chi"))
		hdr2, _ := parseTestHeader([]byte("// rule: 23.3\n// expect: compile-error E9001 b.chi line 2 column 1\nimport b\n\nfn main() {}\n"))
		if _, phase1To3, err := isPhase1To3ErrorForFileWithExtra([]byte(bOverBytes), mainPath2, bPath2, true, hdr2, nil); err != nil || !phase1To3 {
			t.Fatalf("single file > 4 MiB: got (%v, %v), want (true, nil)", phase1To3, err)
		}

		// Split > 1,000,000 tokens across main.chi and b.chi: b.chi alone <= 1,000,000.
		// Each "1+" is 2 tokens.
		mainTok := "// rule: 23.3\n// expect: compile-error E9001 b.chi line 1 column 1\nimport b\n\nfn main() {\n    let x = " + strings.Repeat("1+", 300_000) + "1\n}\n"
		bTok := "pub fn f() -> i64 {\n    return " + strings.Repeat("1+", 210_000) + "1\n}\n"
		writeFiles(t, root, map[string]string{
			"23/total_tok/main.chi": mainTok,
			"23/total_tok/b.chi":    bTok,
		})
		mainPath3 := filepath.ToSlash(filepath.Join(root, "23/total_tok/main.chi"))
		bPath3 := filepath.ToSlash(filepath.Join(root, "23/total_tok/b.chi"))
		hdr3, _ := parseTestHeader([]byte(mainTok))
		if _, phase1To3, err := isPhase1To3ErrorForFileWithExtra([]byte(bTok), mainPath3, bPath3, true, hdr3, nil); err != nil || phase1To3 {
			t.Fatalf("total tokens split across modules: got (%v, %v), want (false, nil)", phase1To3, err)
		}

		// b.chi alone > 1,000,000 tokens: fmt DOES expect E9001.
		bOverTok := "pub fn f() -> i64 {\n    return " + strings.Repeat("1+", 500_001) + "1\n}\n"
		writeFiles(t, root, map[string]string{
			"23/single_tok/main.chi": "// rule: 23.3\n// expect: compile-error E9001 b.chi line 2 column 1\nimport b\n\nfn main() {}\n",
			"23/single_tok/b.chi":    bOverTok,
		})
		mainPath4 := filepath.ToSlash(filepath.Join(root, "23/single_tok/main.chi"))
		bPath4 := filepath.ToSlash(filepath.Join(root, "23/single_tok/b.chi"))
		hdr4, _ := parseTestHeader([]byte("// rule: 23.3\n// expect: compile-error E9001 b.chi line 2 column 1\nimport b\n\nfn main() {}\n"))
		if _, phase1To3, err := isPhase1To3ErrorForFileWithExtra([]byte(bOverTok), mainPath4, bPath4, true, hdr4, nil); err != nil || !phase1To3 {
			t.Fatalf("single file > 1,000,000 tokens: got (%v, %v), want (true, nil)", phase1To3, err)
		}
	})

	// 23.3 module count limit E9001 at `import m1024`: fmt does NOT expect E9001 (23.14, 15.5).
	t.Run("module_limit_e9001_not_expected_by_fmt", func(t *testing.T) {
		t.Parallel()
		src := []byte("// rule: 23.3\n// expect: compile-error E9001 line 3 column 8\nimport m1024\n\nfn main() {}\n")
		hdr, _ := parseTestHeader(src)
		_, phase1To3, err := isPhase1To3ErrorForFile(src, "main.chi", true, hdr)
		if err != nil {
			t.Fatal(err)
		}
		if phase1To3 {
			t.Fatal("isPhase1To3ErrorForFile returned true for 23.3 module count limit E9001")
		}
	})

	// 16.4: fmt --check must not modify the file, whatever its exit code.
	t.Run("check_must_not_modify_file", func(t *testing.T) {
		t.Parallel()
		root := filepath.Join(t.TempDir(), "v0.0.7")
		canonSrc := "// rule: 16.4\n// expect: run\nfn main() {}\n"
		nonCanonSrc := "// rule: 16.4\n// expect: run\nfn main() { }\n"
		writeFiles(t, root, map[string]string{
			"16/canon.chi":    canonSrc,
			"16/noncanon.chi": nonCanonSrc,
		})
		canonPath := filepath.ToSlash(filepath.Join(root, "16/canon.chi"))
		nonCanonPath := filepath.ToSlash(filepath.Join(root, "16/noncanon.chi"))
		canonHdr, _ := parseTestHeader([]byte(canonSrc))
		nonCanonHdr, _ := parseTestHeader([]byte(nonCanonSrc))

		// Control: clean exit 0 without modifying passes; non-canonical exit 1 without modifying passes.
		rClean := testRunner{kind: implCompiler, bin: bin, env: []string{
			"CHIDOLI_FAKE_HELPER=multimod",
			"CHIDOLI_FAKE_CMD_EXIT=0",
		}}
		checkErrSubstr(t, runFmtCorpusFile(rClean, t.TempDir(), canonPath, canonPath, []byte(canonSrc), canonHdr, 0), "")

		rLayout := testRunner{kind: implCompiler, bin: bin, env: []string{
			"CHIDOLI_FAKE_HELPER=multimod",
			"CHIDOLI_FAKE_CMD_EXIT=1",
			"CHIDOLI_FAKE_CMD_STDERR=layout noncanon.chi:3: space in empty block\n",
		}}
		checkErrSubstr(t, runFmtCorpusFile(rLayout, t.TempDir(), nonCanonPath, nonCanonPath, []byte(nonCanonSrc), nonCanonHdr, 3), "")

		// Formatter writes file under --check and exits 0 (canonical expected).
		rModExit0 := testRunner{kind: implCompiler, bin: bin, env: []string{
			"CHIDOLI_FAKE_HELPER=multimod",
			"CHIDOLI_FAKE_FMT_MODIFY=1",
			"CHIDOLI_FAKE_CMD_EXIT=0",
		}}
		checkErrSubstr(t, runFmtCorpusFile(rModExit0, t.TempDir(), canonPath, canonPath, []byte(canonSrc), canonHdr, 0), "fmt --check modified canon.chi")

		// Formatter writes file under --check and exits 1 with valid layout line (non-canonical expected).
		rModExit1 := testRunner{kind: implCompiler, bin: bin, env: []string{
			"CHIDOLI_FAKE_HELPER=multimod",
			"CHIDOLI_FAKE_FMT_MODIFY=1",
			"CHIDOLI_FAKE_CMD_EXIT=1",
			"CHIDOLI_FAKE_CMD_STDERR=layout noncanon.chi:3: space in empty block\n",
		}}
		checkErrSubstr(t, runFmtCorpusFile(rModExit1, t.TempDir(), nonCanonPath, nonCanonPath, []byte(nonCanonSrc), nonCanonHdr, 3), "fmt --check modified noncanon.chi")

		// Formatter writes file under --check and exits 1 when 0 was expected (both errors reported).
		err := runFmtCorpusFile(rModExit1, t.TempDir(), canonPath, canonPath, []byte(canonSrc), canonHdr, 0)
		checkErrSubstr(t, err, "fmt --check exited with 1, want 0")
		checkErrSubstr(t, err, "fmt --check modified canon.chi")

		// Formatter writes file under --check and exits 0 when 1 was expected (both errors reported).
		err = runFmtCorpusFile(rModExit0, t.TempDir(), nonCanonPath, nonCanonPath, []byte(nonCanonSrc), nonCanonHdr, 3)
		checkErrSubstr(t, err, "fmt --check exited with 0, want 1")
		checkErrSubstr(t, err, "fmt --check modified noncanon.chi")

		// 16.3: phase 1 to 3 error branch must also detect a formatter that modifies the file.
		badSrc := "// rule: 2.14\n// expect: compile-error E1008 line 3 column 13\nfn main() { \"\n}\n"
		writeFiles(t, root, map[string]string{
			"16/bad.chi": badSrc,
		})
		badPath := filepath.ToSlash(filepath.Join(root, "16/bad.chi"))
		badHdr, _ := parseTestHeader([]byte(badSrc))
		badNotDue := map[string]bool{badPath: true}

		// Control: exit 1 with matching E1008 diagnostic and file untouched passes.
		rBadClean := testRunner{kind: implCompiler, bin: bin, env: []string{
			"CHIDOLI_FAKE_HELPER=multimod",
			"CHIDOLI_FAKE_CMD_EXIT=1",
			"CHIDOLI_FAKE_CMD_STDERR=error[E1008] bad.chi:3:13: unterminated string\n",
		}}
		checkErrSubstr(t, runFmtCorpusFileWithExtraAndHelp(rBadClean, t.TempDir(), badPath, badPath, []byte(badSrc), badHdr, 0, nil, nil, badNotDue), "")

		// Formatter modifies file and exits 0 when E1008 was expected (both errors reported).
		rBadModExit0 := testRunner{kind: implCompiler, bin: bin, env: []string{
			"CHIDOLI_FAKE_HELPER=multimod",
			"CHIDOLI_FAKE_FMT_MODIFY=all",
			"CHIDOLI_FAKE_CMD_EXIT=0",
		}}
		err = runFmtCorpusFileWithExtraAndHelp(rBadModExit0, t.TempDir(), badPath, badPath, []byte(badSrc), badHdr, 0, nil, nil, badNotDue)
		checkErrSubstr(t, err, "fmt bad.chi exited with 0, want 1")
		checkErrSubstr(t, err, "fmt bad.chi modified bad.chi")

		// Formatter reports E1008 with exit 1 but modifies file under --check.
		rBadModCheck := testRunner{kind: implCompiler, bin: bin, env: []string{
			"CHIDOLI_FAKE_HELPER=multimod",
			"CHIDOLI_FAKE_FMT_MODIFY=1",
			"CHIDOLI_FAKE_CMD_EXIT=1",
			"CHIDOLI_FAKE_CMD_STDERR=error[E1008] bad.chi:3:13: unterminated string\n",
		}}
		checkErrSubstr(t, runFmtCorpusFileWithExtraAndHelp(rBadModCheck, t.TempDir(), badPath, badPath, []byte(badSrc), badHdr, 0, nil, nil, badNotDue), "fmt --check bad.chi modified bad.chi")
	})
}

func TestRunnerMultiModuleRecordReplay(t *testing.T) {
	t.Parallel()
	bin := makeMultiModFakeBin(t)

	root := filepath.Join(t.TempDir(), "v0.0.7")
	mainSrc := "// rule: 23.14\n// expect: run\n// stdout:\n// 3\n// end\nimport ext\n\nfn main() {\n    print(ext.absolute(-3))\n}\n"
	extSrc := "pub extern \"abs\" fn absolute(x: i32) -> i32\n"
	writeFiles(t, root, map[string]string{
		"23/rec_mod/main.chi": mainSrc,
		"23/rec_mod/ext.chi":  extSrc,
	})
	mainPath := filepath.ToSlash(filepath.Join(root, "23/rec_mod/main.chi"))
	hdr, issues := parseTestHeader([]byte(mainSrc))
	if len(issues) != 0 {
		t.Fatal(issues)
	}
	modules, err := loadProgramModules(mainPath, []byte(mainSrc))
	if err != nil {
		t.Fatal(err)
	}
	if len(modules) != 2 || modules[0].name != "" || modules[1].name != "ext" {
		t.Fatalf("loadProgramModules = %+v", modules)
	}
	if !programDeclaresExtern(modules) {
		t.Fatal("programDeclaresExtern = false, want true (extern is in ext.chi)")
	}
	// Record hash must follow 23.14 (multi-module hash differs from main.chi-only hash).
	multiHead := recordHeadForModules("v0.0.7", modules)
	singleHead := recordHeadFor("v0.0.7", []byte(mainSrc))
	if multiHead == singleHead {
		t.Fatal("multi-module record head unexpectedly equals single-file record head")
	}

	firstCalls := map[string]firstExternCall{
		mainPath: {"9:15", ""},
	}
	envOK := []string{
		"CHIDOLI_FAKE_HELPER=multimod",
		"CHIDOLI_FAKE_REQUIRE_FILES=main.chi,ext.chi",
		"CHIDOLI_FAKE_RUN_STDOUT=3\n",
		"CHIDOLI_FAKE_RECORD_CONTENT=" + multiHead + "call abs -3 = 3\n",
		"CHIDOLI_FAKE_CUT_STDOUT=",
		"CHIDOLI_FAKE_CUT_STDERR=stop[R0601] main.chi:9:15: no line left\n",
		"CHIDOLI_FAKE_INTERP_EXIT=2",
		"CHIDOLI_FAKE_INTERP_STDOUT=",
		"CHIDOLI_FAKE_INTERP_STDERR=call of the external function absolute (abs)\n",
	}
	rOK := testRunner{kind: implCompiler, bin: bin, interp: bin, interpRecords: bin, env: envOK, firstCalls: firstCalls}
	checkErrSubstr(t, rOK.runTest(t.TempDir(), mainPath, []byte(mainSrc), hdr), "")

	// Stale single-file hash in record must fail!
	envBadHash := append([]string{}, envOK...)
	envBadHash[3] = "CHIDOLI_FAKE_RECORD_CONTENT=" + singleHead + "call abs -3 = 3\n"
	rBadHash := testRunner{kind: implCompiler, bin: bin, interp: bin, interpRecords: bin, env: envBadHash, firstCalls: firstCalls}
	checkErrSubstr(t, rBadHash.runTest(t.TempDir(), mainPath, []byte(mainSrc), hdr), "does not begin with")

	// Also check an external call made inside another module (ext.chi).
	mainCallInMod := "// rule: 23.14\n// expect: run\n// stdout:\n// 3\n// end\nimport ext\n\nfn main() {\n    print(ext.wrap(-3))\n}\n"
	extCallInMod := "extern \"abs\" fn absolute(x: i32) -> i32\n\npub fn wrap(x: i32) -> i32 {\n    return absolute(x)\n}\n"
	root2 := filepath.Join(t.TempDir(), "v0.0.7")
	writeFiles(t, root2, map[string]string{
		"23/rec_in_mod/main.chi": mainCallInMod,
		"23/rec_in_mod/ext.chi":  extCallInMod,
	})
	mainPath2 := filepath.ToSlash(filepath.Join(root2, "23/rec_in_mod/main.chi"))
	hdr2, _ := parseTestHeader([]byte(mainCallInMod))
	mods2, err := loadProgramModules(mainPath2, []byte(mainCallInMod))
	if err != nil {
		t.Fatal(err)
	}
	head2 := recordHeadForModules("v0.0.7", mods2)
	firstCalls2 := map[string]firstExternCall{
		mainPath2: {"ext.chi:4:12", ""},
	}
	env2 := []string{
		"CHIDOLI_FAKE_HELPER=multimod",
		"CHIDOLI_FAKE_REQUIRE_FILES=main.chi,ext.chi",
		"CHIDOLI_FAKE_RUN_STDOUT=3\n",
		"CHIDOLI_FAKE_RECORD_CONTENT=" + head2 + "call abs -3 = 3\n",
		"CHIDOLI_FAKE_CUT_STDOUT=",
		"CHIDOLI_FAKE_CUT_STDERR=stop[R0601] ext.chi:4:12: no line left\n",
		"CHIDOLI_FAKE_INTERP_EXIT=2",
		"CHIDOLI_FAKE_INTERP_STDOUT=",
		"CHIDOLI_FAKE_INTERP_STDERR=call of the external function absolute (abs)\n",
	}
	rOK2 := testRunner{kind: implCompiler, bin: bin, interp: bin, interpRecords: bin, env: env2, firstCalls: firstCalls2}
	checkErrSubstr(t, rOK2.runTest(t.TempDir(), mainPath2, []byte(mainCallInMod), hdr2), "")
}

// TestRecordHeadMultiModuleLiteral checks the 23.14 record hash against a
// literal computed independently with shasum -a 256, for four modules whose
// 23.3 BFS order (main, z, a, m) is not alphabetical.
func TestRecordHeadMultiModuleLiteral(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "v0.0.7")
	mainSrc := "// rule: 23.14\n// expect: run\nimport z\nimport a\n\nfn main() {}\n"
	writeFiles(t, root, map[string]string{
		"23/hash_order/main.chi": mainSrc,
		"23/hash_order/z.chi":    "import m\n\npub let zv = 1\n",
		"23/hash_order/a.chi":    "pub let av = 2\n",
		"23/hash_order/m.chi":    "pub let mv = 3\n",
	})
	mainPath := filepath.ToSlash(filepath.Join(root, "23/hash_order/main.chi"))
	modules, err := loadProgramModules(mainPath, []byte(mainSrc))
	if err != nil {
		t.Fatal(err)
	}
	if len(modules) != 4 || modules[0].name != "" || modules[1].name != "z" || modules[2].name != "a" || modules[3].name != "m" {
		t.Fatalf("unexpected module order: %+v", modules)
	}
	const want = "chidoli-record v0.0.7\nprogram e345155a4cb3e84a335e8394906a635eb8e993af8a579992ff94e4d220d86d10\n"
	if got := recordHeadForModules("v0.0.7", modules); got != want {
		t.Fatalf("recordHeadForModules = %q, want %q", got, want)
	}
}

// 23.1: nothing but a comment follows the name in an import.
func TestParseImports(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		src  string
		want string
	}{
		{"import score\nimport level // the map\n\nimport tile \t\r\nfn main() {}\n", "score level tile"},
		{"import score", "score"},
		{"import a\nimport score.foo\nimport b\n", "a"},
		{"import a\nimport score, level\nimport b\n", "a"},
		{"import a\nimport score as s\nimport b\n", "a"},
		{"import a\nimport score / b\n", "a"},
		{"import \"score\"\n", ""},
		{"fn main() {}\nimport score\n", ""},
		{"import load4\nimport boolx8\nimport any_of\nimport score\n", "score"},
	} {
		if got := strings.Join(parseImports([]byte(tc.src)), " "); got != tc.want {
			t.Errorf("parseImports(%q) = %q, want %q", tc.src, got, tc.want)
		}
	}
}

func TestUnusableModuleNameMain(t *testing.T) {
	t.Parallel()
	if isReachableModuleFile("main.chi") {
		t.Fatal("isReachableModuleFile(\"main.chi\") = true, want false (23.7)")
	}
	mainSrc := "// rule: 23.7\n// expect: compile-error E3009 line 3 column 8\nimport main\n\nfn main() {}\n"
	if imps := parseImports([]byte(mainSrc)); len(imps) != 0 {
		t.Fatalf("parseImports(import main) = %v, want empty", imps)
	}
	root := filepath.Join(t.TempDir(), "v0.0.7")
	writeFiles(t, root, map[string]string{
		"23/self_main/main.chi": mainSrc,
	})
	mainPath := filepath.ToSlash(filepath.Join(root, "23/self_main/main.chi"))
	mods, err := loadProgramModules(mainPath, []byte(mainSrc))
	if err != nil {
		t.Fatal(err)
	}
	if len(mods) != 1 || mods[0].name != "" {
		t.Fatalf("loadProgramModules(import main) = %+v, want only main module", mods)
	}
}
