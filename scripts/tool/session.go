package main

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
)

// newSession runs a command in a session of its own, so that it has no
// controlling terminal: it cannot open /dev/tty, and the system refuses it
// TIOCSTI (typing into a terminal) on any terminal it holds a descriptor
// of. scripts/isolate.sh starts the sandbox this way. The tool stays in the
// caller's session and process group and passes HUP, INT, QUIT and TERM on
// to the command's process group, so Control-C in the caller's terminal
// still stops the command. It returns the command's exit status (128 + the
// signal if a signal ended it), 127 if it cannot be started.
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
	done := make(chan struct{})
	go func() {
		for {
			select {
			case s := <-signals:
				// The command leads its session and its process group.
				_ = syscall.Kill(-cmd.Process.Pid, s.(syscall.Signal))
			case <-done:
				return
			}
		}
	}()
	err := cmd.Wait()
	close(done)
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return 2, err
	}
	status := cmd.ProcessState.Sys().(syscall.WaitStatus)
	if status.Signaled() {
		return 128 + int(status.Signal()), nil
	}
	return status.ExitStatus(), nil
}
