// Package benchutil holds helpers shared by benchmark commands.
package benchutil

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// FindRepoRoot walks up from the current directory to locate the repository root.
func FindRepoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			if _, err := os.Stat(filepath.Join(dir, "compiler", "cmd", "chidoli")); err == nil {
				return dir, nil
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("repository root not found")
		}
		dir = parent
	}
}

// BuildCompiler builds ./compiler/cmd/chidoli into tmpDir and returns the binary path.
func BuildCompiler(repoRoot, tmpDir string) (string, error) {
	bin := filepath.Join(tmpDir, "chidoli")
	cmd := exec.Command("go", "build", "-o", bin, "./compiler/cmd/chidoli")
	cmd.Dir = repoRoot
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("go build compiler: %v\n%s", err, out)
	}
	return bin, nil
}

// CCompiler returns the configured C compiler, defaulting to clang.
func CCompiler() string {
	if cc := os.Getenv("CC"); cc != "" {
		return cc
	}
	return "clang"
}

// CPUModel returns a human-readable CPU name when available.
func CPUModel() string {
	if runtime.GOOS == "darwin" {
		if s := CmdFirstLine("sysctl", "-n", "machdep.cpu.brand_string"); s != "" && s != "unknown" {
			return s
		}
	}
	if data, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "model name") {
				if _, after, ok := strings.Cut(line, ":"); ok {
					return strings.TrimSpace(after)
				}
			}
		}
	}
	return runtime.GOARCH
}

// CmdFirstLine runs a command and returns the first trimmed line of stdout.
func CmdFirstLine(name string, args ...string) string {
	out, err := exec.Command(name, args...).Output()
	if err != nil {
		return "unknown"
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	return strings.TrimSpace(line)
}
