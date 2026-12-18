package main

import (
	"encoding/binary"
	"hash"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// The native Apple driver uses its integrated assembler and sibling ld.
// Cover the search trees, including directories, so a previously missing
// header or library appearing earlier in the search invalidates the key.
func appleToolchain(h hash.Hash, cc string, cutoff time.Time) bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	version, err := os.ReadFile("/System/Library/CoreServices/SystemVersion.plist")
	if err != nil {
		return false
	}
	h.Write(version)
	roots, ok := appleRoots(cc)
	return ok && toolchain(h, roots, rootOwner, cutoff)
}

func appleRoots(cc string) (toolchainRoots, bool) {
	const xcode = "/Applications/Xcode.app/Contents/Developer"
	const clt = "/Library/Developer/CommandLineTools"
	dev := xcode
	var tools []string
	if cc == "/usr/bin/clang" {
		selected, err := os.Readlink("/var/db/xcode_select_link")
		if err != nil || selected != xcode && selected != clt {
			return toolchainRoots{}, false
		}
		dev = selected
		tools = append(tools, "/var/db/xcode_select_link", "/usr/bin/xcrun", "/usr/bin/xcode-select", "/usr/bin/xcodebuild")
		if dev == xcode {
			tools = append(tools, dev+"/usr/bin/xcodebuild")
		}
	} else if cc == clt+"/usr/bin/clang" {
		dev = clt
	}
	usr, sdk := dev+"/usr", dev+"/SDKs/MacOSX.sdk"
	if dev == xcode {
		usr = dev + "/Toolchains/XcodeDefault.xctoolchain/usr"
		sdk = dev + "/Platforms/MacOSX.platform/Developer/SDKs/MacOSX.sdk"
	}
	if cc != "/usr/bin/clang" && cc != usr+"/bin/clang" {
		return toolchainRoots{}, false
	}
	if root := os.Getenv("SDKROOT"); root != sdk && (root != "" || cc != "/usr/bin/clang") {
		return toolchainRoots{}, false
	}
	for _, e := range os.Environ() {
		name, _, _ := strings.Cut(e, "=")
		for _, prefix := range []string{
			"DYLD_", "LD_", "CCC_", "CLANG_", "LLVM_", "XCRUN_", "DEVELOPER_DIR", "TOOLCHAINS",
			"CPATH", "C_INCLUDE_PATH", "LIBRARY_PATH", "COMPILER_PATH", "GCC_EXEC_PREFIX",
			"MACOSX_DEPLOYMENT_TARGET", "DEPENDENCIES_OUTPUT", "RC_", "SDK_VARIANT", "XDG_CONFIG_HOME",
		} {
			if strings.HasPrefix(name, prefix) {
				return toolchainRoots{}, false
			}
		}
	}
	tools = append(tools, cc, "/System/Library/CoreServices/SystemVersion.plist", "/System/Library/Kernels/kernel",
		"/usr/lib/dyld", usr+"/bin", usr+"/bin/clang", usr+"/bin/ld", usr+"/lib",
		sdk+"/System/Library/Frameworks", sdk+"/System/Library/SubFrameworks", sdk+"/usr/lib/swift",
		sdk+"/SDKSettings.json", sdk+"/usr/lib", sdk+"/usr/lib/libSystem.tbd", sdk+"/usr/lib/libm.tbd")
	libs, err := filepath.Glob(usr + "/lib/*.dylib")
	if err != nil || len(libs) == 0 {
		return toolchainRoots{}, false
	}
	roots := toolchainRoots{
		files: append(tools, libs...),
		trees: []string{usr + "/lib/clang", usr + "/include", sdk + "/usr/include", sdk + "/usr/lib/system"},
		absent: []string{
			"/usr/local/include", "/usr/local/lib", sdk + "/usr/local/include", sdk + "/usr/local/lib",
			os.Getenv("HOME") + "/.config/clang", "/etc/clang", usr + "/etc/clang", usr + "/bin/clang.cfg",
			sdk + "/usr/lib/libSystem.dylib", sdk + "/usr/lib/libm.dylib",
		},
	}
	if cc == "/usr/bin/clang" {
		temp, err := exec.Command("/usr/bin/getconf", "DARWIN_USER_TEMP_DIR").Output()
		if err != nil || !filepath.IsAbs(string(temp)) {
			return toolchainRoots{}, false
		}
		roots.addShim(sdk, strings.TrimSuffix(string(temp), "\n"))
	}
	return roots, true
}

type toolchainRoots struct {
	files, trees, absent []string
	database             string
}

func (r *toolchainRoots) addShim(sdk, temp string) {
	r.files = append(r.files, filepath.Dir(sdk))
	r.database = filepath.Join(temp, "xcrun_db")
}

func rootOwner(uid uint32) bool { return uid == 0 }

func fileStamp(buf []byte, path string, st fs.FileInfo, ctime int64) []byte {
	s := st.Sys().(*syscall.Stat_t)
	// Paths cannot contain NUL. Use fixed-width fields for the many SDK entries.
	buf = append(buf[:0], path...)
	buf = append(buf, 0)
	for _, n := range [...]uint64{uint64(s.Dev), s.Ino, uint64(s.Size), uint64(st.ModTime().UnixNano()), uint64(ctime)} {
		buf = binary.LittleEndian.AppendUint64(buf, n)
	}
	return buf
}

func toolchain(h hash.Hash, roots toolchainRoots, owner func(uint32) bool, cutoff time.Time) bool {
	for _, path := range roots.absent {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			return false
		}
	}
	var buf []byte
	stamp := func(path string, st fs.FileInfo) bool {
		s := st.Sys().(*syscall.Stat_t)
		ctime := changed(st)
		if path == roots.database {
			if !st.Mode().IsRegular() || !private(st) {
				return false
			}
		} else if !owner(s.Uid) {
			return false
		}
		if st.ModTime().After(cutoff) || time.Unix(0, ctime).After(cutoff) {
			return false
		}
		buf = fileStamp(buf, path, st, ctime)
		h.Write(buf)
		return true
	}
	if roots.database != "" {
		st, err := os.Lstat(roots.database)
		if err != nil || !stamp(roots.database, st) {
			return false
		}
	}
	for _, path := range roots.files {
		st, err := os.Stat(path)
		if err != nil || !stamp(path, st) {
			return false
		}
	}
	// Read independent file metadata concurrently, then hash in walk order.
	type entry struct {
		path string
		d    fs.DirEntry
		info fs.FileInfo
	}
	var entries []entry
	for _, root := range roots.trees {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err == nil {
				entries = append(entries, entry{path: path, d: d})
			}
			return err
		})
		if err != nil {
			return false
		}
	}
	const workers = 4
	var wg sync.WaitGroup
	for i := range workers {
		wg.Go(func() {
			for j := i; j < len(entries); j += workers {
				if st, err := entries[j].d.Info(); err == nil {
					entries[j].info = st
				}
			}
		})
	}
	wg.Wait()
	for _, e := range entries {
		if e.info == nil || !stamp(e.path, e.info) {
			return false
		}
		if e.d.Type()&os.ModeSymlink != 0 {
			target, err := os.Stat(e.path)
			if err != nil && !os.IsNotExist(err) || err == nil && !stamp(e.path, target) {
				return false
			}
		}
	}
	return true
}

// A macOS ACL can grant write access even on a file with mode 0600.
// Ask for ATTR_CMN_EXTENDED_SECURITY. Only accept an empty attribute.
func noACL(f *os.File) bool {
	if runtime.GOOS != "darwin" { // The Linux group mode bounds ACL grants.
		return true
	}
	const fgetattrlist = 228 // Darwin SYS_FGETATTRLIST
	fields := [6]uint32{5, 0x00400000}
	var attr struct{ Size, Offset, Length uint32 }
	_, _, errno := syscall.Syscall6(fgetattrlist, f.Fd(), uintptr(unsafe.Pointer(&fields)), uintptr(unsafe.Pointer(&attr)), unsafe.Sizeof(attr), 0, 0)
	return errno == 0 && attr.Size == 12 && attr.Length == 0
}

// Stat_t spells the status time differently on the two systems.
func changed(st os.FileInfo) int64 {
	field := "Ctimespec"
	if runtime.GOOS == "linux" {
		field = "Ctim"
	}
	ts := reflect.ValueOf(st.Sys()).Elem().FieldByName(field).Interface().(syscall.Timespec)
	return ts.Nano()
}
