package main

import (
	"fmt"
	"hash"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// The native Apple driver uses its integrated assembler and sibling ld.
// Cover the search trees, including directories, so a previously missing
// header or library appearing earlier in the search invalidates the key.
func toolchain(h hash.Hash, cc string, cutoff time.Time) bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	const xcode = "/Applications/Xcode.app/Contents/Developer"
	const clt = "/Library/Developer/CommandLineTools"
	dev := xcode
	var tools []string
	if cc == "/usr/bin/clang" {
		selected, err := os.Readlink("/var/db/xcode_select_link")
		if err != nil || selected != xcode && selected != clt {
			return false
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
		return false
	}
	if root := os.Getenv("SDKROOT"); root != sdk && (root != "" || cc != "/usr/bin/clang") {
		return false
	}
	for _, e := range os.Environ() {
		name, _, _ := strings.Cut(e, "=")
		for _, prefix := range []string{
			"DYLD_", "LD_", "CCC_", "CLANG_", "LLVM_", "XCRUN_", "DEVELOPER_DIR", "TOOLCHAINS",
			"CPATH", "C_INCLUDE_PATH", "LIBRARY_PATH", "COMPILER_PATH", "GCC_EXEC_PREFIX",
			"MACOSX_DEPLOYMENT_TARGET", "DEPENDENCIES_OUTPUT", "RC_", "SDK_VARIANT", "XDG_CONFIG_HOME",
		} {
			if strings.HasPrefix(name, prefix) {
				return false
			}
		}
	}
	version, err := os.ReadFile("/System/Library/CoreServices/SystemVersion.plist")
	if err != nil {
		return false
	}
	h.Write(version)
	for _, path := range []string{
		"/usr/local/include", "/usr/local/lib", sdk + "/usr/local/include", sdk + "/usr/local/lib",
		os.Getenv("HOME") + "/.config/clang", "/etc/clang", usr + "/etc/clang", usr + "/bin/clang.cfg",
		sdk + "/usr/lib/libSystem.dylib", sdk + "/usr/lib/libm.dylib",
	} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			return false
		}
	}
	stamp := func(path string, st fs.FileInfo) bool {
		s := st.Sys().(*syscall.Stat_t)
		ctime := changed(st)
		if s.Uid != 0 || st.ModTime().After(cutoff) || time.Unix(0, ctime).After(cutoff) {
			return false
		}
		fmt.Fprintf(h, "%q %d %d %d %d %d ", path, s.Dev, s.Ino, s.Size, st.ModTime().UnixNano(), ctime)
		return true
	}
	tools = append(tools, cc, "/System/Library/CoreServices/SystemVersion.plist", "/System/Library/Kernels/kernel",
		"/usr/lib/dyld", usr+"/bin", usr+"/bin/clang", usr+"/bin/ld", usr+"/lib",
		sdk+"/SDKSettings.json", sdk+"/usr/lib", sdk+"/usr/lib/libSystem.tbd", sdk+"/usr/lib/libm.tbd")
	libs, err := filepath.Glob(usr + "/lib/*.dylib")
	if err != nil || len(libs) == 0 {
		return false
	}
	for _, path := range append(tools, libs...) {
		st, err := os.Stat(path)
		if err != nil || !stamp(path, st) {
			return false
		}
	}
	for _, root := range []string{usr + "/lib/clang", usr + "/include", sdk + "/usr/include", sdk + "/usr/lib/system"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			st, err := d.Info()
			if err != nil || !stamp(path, st) {
				return fs.ErrInvalid
			}
			if d.Type()&os.ModeSymlink != 0 {
				target, err := os.Stat(path)
				if err != nil && !os.IsNotExist(err) || err == nil && !stamp(path, target) {
					return fs.ErrInvalid
				}
			}
			return nil
		})
		if err != nil {
			return false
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
