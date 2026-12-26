package interp

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
)

const maxModules = 1024

// LoadError reports a failure while loading the modules of a program.
// IsUsage is true for unreadable files or directories (12.3, 23.2), which exit
// with code 2; other errors (missing modules, cycles, lex/parse errors) exit
// with code 1.
type LoadError struct {
	IsUsage bool
	Msg     string
}

func (e *LoadError) Error() string { return e.Msg }

// LoadProgram reads, lexes and parses mainPath and every module it reaches in
// the breadth-first order of 23.3.
func LoadProgram(mainPath string) (*Program, error) {
	mainSrc, err := readModuleFile(mainPath)
	if err != nil {
		return nil, err
	}
	mainProg, err := parseModuleBytes(mainPath, mainSrc)
	if err != nil {
		return nil, err
	}

	dirPart := ""
	if idx := strings.LastIndexByte(mainPath, '/'); idx >= 0 {
		dirPart = mainPath[:idx+1]
	}

	mainMod := &Module{Name: "", Path: mainPath, Src: mainSrc, Prog: mainProg}
	mods := []*Module{mainMod}
	byName := make(map[string]*Module)
	var dirEntries map[string]bool
	dirCaseSensitive := false
	readDir := dirPart
	if readDir == "" {
		readDir = "."
	}

	for i := 0; i < len(mods); i++ {
		cur := mods[i]
		if cur.Prog == nil {
			entryName := cur.Name + ".chi"
			if i == 1 {
				// 23.2: a directory that cannot be read is a usage error, also
				// when no name in it is read below.
				d, err := os.Open(readDir)
				if err != nil {
					return nil, &LoadError{IsUsage: true, Msg: fmt.Sprintf("cannot read directory %s: %v", readDir, err)}
				}
				d.Close()
			}
			if dirEntries != nil {
				if !dirEntries[entryName] {
					return nil, &LoadError{Msg: fmt.Sprintf("E3008: missing module %q (%s)", cur.Name, cur.Path)}
				}
			} else {
				_, err := os.Lstat(cur.Path)
				if err != nil {
					// The longest names of modules are too long for a file.
					if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENAMETOOLONG) {
						return nil, &LoadError{Msg: fmt.Sprintf("E3008: missing module %q (%s)", cur.Name, cur.Path)}
					}
					return nil, &LoadError{IsUsage: true, Msg: fmt.Sprintf("cannot read %s: %v", cur.Path, err)}
				}
				if !dirCaseSensitive {
					_, altErr := os.Lstat(dirPart + cur.Name + ".CHI")
					// Two files with these names say nothing: some mounts
					// ignore case and still number each spelling apart.
					if errors.Is(altErr, os.ErrNotExist) {
						dirCaseSensitive = true
					} else {
						dirEntries, err = readChiDirEntries(readDir)
						if err != nil {
							return nil, err
						}
						if !dirEntries[entryName] {
							return nil, &LoadError{Msg: fmt.Sprintf("E3008: missing module %q (%s)", cur.Name, cur.Path)}
						}
					}
				}
			}
			src, err := readModuleFile(cur.Path)
			if err != nil {
				return nil, err
			}
			prog, err := parseModuleBytes(cur.Path, src)
			if err != nil {
				return nil, err
			}
			cur.Src, cur.Prog = src, prog
		}
		for _, imp := range cur.Prog.Imports {
			modPath := dirPart + imp.Name + ".chi"
			if modPath == mainPath {
				return nil, &LoadError{Msg: fmt.Sprintf("E3009: %s:%d:%d: module cannot import the main module %q", cur.Path, imp.Pos.Line, imp.Pos.Col, imp.Name)}
			}
			if _, exists := byName[imp.Name]; exists {
				continue
			}
			if len(mods) >= maxModules {
				return nil, &LoadError{Msg: fmt.Sprintf("E9001: %s:%d:%d: program exceeds %d modules", cur.Path, imp.Pos.Line, imp.Pos.Col, maxModules)}
			}
			m := &Module{Name: imp.Name, Path: modPath}
			byName[imp.Name] = m
			mods = append(mods, m)
		}
	}

	// Check for import cycles (23.7).
	state := make(map[*Module]uint8, len(mods))
	var visit func(m *Module) error
	visit = func(m *Module) error {
		state[m] = 1
		for _, imp := range m.Prog.Imports {
			next := byName[imp.Name]
			if next == nil {
				continue
			}
			if state[next] == 1 {
				return &LoadError{Msg: fmt.Sprintf("E3009: %s:%d:%d: cyclic import of %q", m.Path, imp.Pos.Line, imp.Pos.Col, imp.Name)}
			}
			if state[next] == 0 {
				if err := visit(next); err != nil {
					return err
				}
			}
		}
		state[m] = 2
		return nil
	}
	for _, m := range mods {
		if state[m] == 0 {
			if err := visit(m); err != nil {
				return nil, err
			}
		}
	}

	mainProg.Modules = mods
	return mainProg, nil
}

func readChiDirEntries(readDir string) (map[string]bool, error) {
	f, err := os.Open(readDir)
	if err != nil {
		return nil, &LoadError{IsUsage: true, Msg: fmt.Sprintf("cannot read directory %s: %v", readDir, err)}
	}
	defer f.Close()
	dirEntries := make(map[string]bool)
	for {
		names, err := f.Readdirnames(256)
		for _, name := range names {
			if strings.HasSuffix(name, ".chi") {
				dirEntries[name] = true
			}
		}
		if err == io.EOF {
			return dirEntries, nil
		}
		if err != nil {
			return nil, &LoadError{IsUsage: true, Msg: fmt.Sprintf("cannot read directory %s: %v", readDir, err)}
		}
	}
}

func readModuleFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, &LoadError{IsUsage: true, Msg: fmt.Sprintf("cannot read %s", path)}
	}
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, &LoadError{IsUsage: true, Msg: fmt.Sprintf("cannot read %s: %v", path, err)}
	}
	return src, nil
}

func parseModuleBytes(path string, src []byte) (*Program, error) {
	tokens, err := Lex(src)
	if err != nil {
		return nil, &LoadError{Msg: fmt.Sprintf("%s: %v", path, err)}
	}
	prog, err := Parse(tokens)
	if err != nil {
		return nil, &LoadError{Msg: fmt.Sprintf("%s: %v", path, err)}
	}
	return prog, nil
}
