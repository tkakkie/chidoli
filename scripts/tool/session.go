package main

import (
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

// newSession runs a command in a session of its own, so that it has no
// controlling terminal: it cannot open /dev/tty, and the system refuses it
// TIOCSTI (typing into a terminal) on any terminal it holds a descriptor
// of. scripts/isolate.sh starts the sandbox this way. The tool stays in the
// caller's session and process group and passes HUP, INT, QUIT and TERM on
// to the command's process group, so Control-C in the caller's terminal
// still stops the command. It returns the command's exit status (128 + the
// signal if a signal ended it), 127 if it cannot be started, 2 if waiting
// for it fails.
func newSession(args []string) (int, error) {
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	signals := make(chan os.Signal, 8)
	signal.Notify(signals, syscall.SIGHUP, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTERM)
	defer signal.Stop(signals)
	if err := cmd.Start(); err != nil {
		return 127, err
	}
	pid := cmd.Process.Pid
	// The command leads its session and its process group, whose number is
	// its PID. A signal is sent and the command reaped only under mu, and
	// none is sent once it is reaped, so a signal never reaches a process
	// group that has taken the number over.
	var mu sync.Mutex
	reaped := false
	go func() {
		for s := range signals {
			mu.Lock()
			if !reaped {
				_ = syscall.Kill(-pid, s.(syscall.Signal))
			}
			mu.Unlock()
		}
	}()
	for {
		var status syscall.WaitStatus
		mu.Lock()
		got, err := syscall.Wait4(pid, &status, syscall.WNOHANG, nil)
		if err == syscall.EINTR {
			mu.Unlock()
			continue
		}
		if err != nil || got == pid {
			reaped = true
		}
		mu.Unlock()
		switch {
		case err != nil:
			return 2, err
		case got != pid:
			time.Sleep(20 * time.Millisecond)
		case status.Signaled():
			return 128 + int(status.Signal()), nil
		default:
			return status.ExitStatus(), nil
		}
	}
}
