// Command tool does what the development scripts cannot do in shell: lock a
// file that the script has open, restore the default handling of signals,
// kill a process after a time, and run a command so that nothing it starts
// is left behind. scripts/build-tool.sh builds it.
//
//	tool lock <fd> <seconds>            lock the open file, waiting that long
//	tool unlock <fd>                    release it
//	tool default-signals <command> ...  become the command, with HUP, INT,
//	                                    QUIT and TERM no longer ignored
//	tool kill-after <seconds> <pid>     sleep, then kill the process
//	tool supervise ...                  run a command; see supervise.go
//	tool anchor <group>                 for supervise only
//	tool new-session <command> ...      run the command without a controlling
//	                                    terminal; see session.go
//	tool gh-args <dir> tally|plain <gh arguments...>
//	                                    check a comment; see comment.go
//	tool faults ...                     try which small faults in Go files the
//	                                    tests notice; see faults.go
//	tool ready                          print "ready"
//
// Exit statuses: 122 lock: the file stayed locked by another process;
// 2 anything else that failed. supervise has its own; new-session exits
// with the command's status, 128 + the signal that ended it, or 127 if the
// command cannot be started.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

const busy = 122

func main() {
	status, err := run(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "tool:", err)
	}
	os.Exit(status)
}

func run(args []string) (int, error) {
	switch {
	case len(args) > 0 && args[0] == "check-version":
		return checkVersion(args[1:])
	case len(args) == 3 && args[0] == "lock":
		n, err := numbers(args[1:])
		if err != nil {
			return 2, err
		}
		return lock(n[0], n[1])
	case len(args) == 2 && args[0] == "unlock":
		n, err := numbers(args[1:])
		if err != nil {
			return 2, err
		}
		if err := flock(n[0], syscall.LOCK_UN); err != nil {
			return 2, err
		}
		return 0, nil
	case len(args) >= 2 && args[0] == "default-signals":
		return 2, defaultSignals(args[1:])
	case len(args) >= 1 && args[0] == "supervise":
		return supervise(args[1:])
	case len(args) >= 2 && args[0] == "new-session":
		return newSession(args[1:])
	case len(args) >= 1 && args[0] == "gh-args":
		return printGhArgs(args[1:])
	case len(args) >= 1 && args[0] == "faults":
		return faults(args[1:], os.Stdout)
	case len(args) == 2 && args[0] == "anchor":
		return anchor(args[1])
	case len(args) == 3 && args[0] == "kill-after":
		n, err := numbers(args[1:])
		if err != nil {
			return 2, err
		}
		if n[1] == 0 { // would be the whole process group
			return 2, errors.New("no process 0")
		}
		time.Sleep(time.Duration(n[0]) * time.Second)
		if err := syscall.Kill(n[1], syscall.SIGKILL); err != nil {
			return 2, err
		}
		return 0, nil
	}
	if len(args) == 1 && args[0] == "ready" {
		if _, err := fmt.Println("ready"); err != nil {
			return 2, err
		}
		return 0, nil
	}
	return 2, errors.New("usage: ready | lock <fd> <seconds> | unlock <fd> | default-signals <command> ... | kill-after <seconds> <pid> | supervise ... | new-session <command> ... | gh-args <dir> tally|plain <gh arguments...> | faults ... | check-version <version> --before-review|--before-acceptance")
}

func numbers(args []string) ([]int, error) {
	var out []int
	for _, a := range args {
		n, err := strconv.ParseUint(a, 10, 31)
		if err != nil {
			return nil, err
		}
		out = append(out, int(n))
	}
	return out, nil
}

// lock tries once and then once a second. The lock belongs to the open file,
// not to this process: it stays when this process ends, until it is released
// or every process that has the file open has ended.
func lock(fd, seconds int) (int, error) {
	for i := 0; ; i++ {
		err := flock(fd, syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return 0, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return 2, err
		}
		if i == seconds {
			return busy, nil
		}
		time.Sleep(time.Second)
	}
}

func flock(fd, how int) error {
	for {
		if err := syscall.Flock(fd, how); err != syscall.EINTR {
			return err
		}
	}
}

// defaultSignals replaces this process with the command. An ignored signal
// stays ignored in a new program, but one with a handler gets its default
// handling, so each ignored one gets a handler first. The others are left
// alone: they end this process at any moment, as they would end the command.
func defaultSignals(command []string) error {
	path, err := exec.LookPath(command[0])
	if err != nil {
		return err
	}
	for _, sig := range []os.Signal{syscall.SIGHUP, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTERM} {
		if signal.Ignored(sig) {
			signal.Notify(make(chan os.Signal, 1), sig)
		}
	}
	return syscall.Exec(path, command, os.Environ())
}
