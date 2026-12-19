package main

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// newSession runs a command in a session of its own, so that it has no
// controlling terminal: it cannot open /dev/tty, and the system refuses it
// TIOCSTI (typing into a terminal). scripts/isolate.sh starts the sandbox
// this way. The command gets no descriptor of a terminal either, so nothing
// it leaves behind can read the caller's keystrokes or change the
// terminal's modes:
//   - a standard input that is a device (a terminal) becomes /dev/null;
//   - a standard output or error that is a device goes through a pipe that
//     the tool copies to it without control characters (but tab, newline
//     and carriage return), so no escape sequence reaches the terminal;
//     once the command has exited, it copies while output keeps coming,
//     for five seconds at most, and then returns whatever is left behind;
//   - no other descriptor the tool inherited (above 2) is passed on.
//
// The tool stays in the caller's session and process group and passes HUP,
// INT, QUIT and TERM on to the command's process group, so Control-C in the
// caller's terminal still stops the command. It returns the command's exit
// status (128 + the signal if a signal ended it), 127 if it cannot be
// started, 2 if setting it up or waiting for it fails.
func newSession(args []string) (int, error) {
	cmd := exec.Command(args[0], args[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdin = os.Stdin
	if isDevice(os.Stdin) {
		null, err := os.Open(os.DevNull)
		if err != nil {
			return 2, err
		}
		defer null.Close()
		cmd.Stdin = null
	}
	if err := closeInherited(); err != nil {
		return 2, err
	}
	var copies sync.WaitGroup
	var readers []*os.File
	var ending atomic.Bool
	output := func(to *os.File) (*os.File, error) {
		if !isDevice(to) {
			return to, nil
		}
		r, w, err := os.Pipe()
		if err != nil {
			return nil, err
		}
		readers = append(readers, r)
		copies.Add(1)
		go func() {
			defer copies.Done()
			copyFiltered(r, &controlFilter{to: to}, &ending)
		}()
		return w, nil
	}
	var err error
	if cmd.Stdout, err = output(os.Stdout); err != nil {
		return 2, err
	}
	cmd.Stderr = cmd.Stdout
	if !sameFile(os.Stdout, os.Stderr) {
		if cmd.Stderr, err = output(os.Stderr); err != nil {
			return 2, err
		}
	}
	signals := make(chan os.Signal, 8)
	signal.Notify(signals, syscall.SIGHUP, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTERM)
	defer signal.Stop(signals)
	err = cmd.Start()
	for _, w := range []io.Writer{cmd.Stdout, cmd.Stderr} {
		if f, ok := w.(*os.File); ok && f != os.Stdout && f != os.Stderr {
			f.Close() // the command holds the write end now
		}
	}
	finish := func() {
		// What the command wrote before it exited is in the pipe; whatever
		// it left behind may hold the write end open, and the terminal may
		// stop taking output, so the copies get five seconds at most.
		ending.Store(true)
		for _, r := range readers {
			_ = r.SetReadDeadline(time.Now().Add(idle))
		}
		done := make(chan struct{})
		go func() { copies.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
		for _, r := range readers {
			r.Close()
		}
	}
	if err != nil {
		finish()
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
		if errors.Is(err, syscall.EINTR) {
			mu.Unlock()
			continue
		}
		if err != nil || got == pid {
			reaped = true
		}
		mu.Unlock()
		switch {
		case err != nil:
			finish()
			return 2, err
		case got != pid:
			time.Sleep(20 * time.Millisecond)
		case status.Signaled():
			finish()
			return 128 + int(status.Signal()), nil
		default:
			finish()
			return status.ExitStatus(), nil
		}
	}
}

// idle is how long a copy waits for more output once the command has exited.
const idle = 200 * time.Millisecond

// copyFiltered copies r to w. Once ending is set, each read waits idle at
// most. After a failed write it keeps reading, to io.Discard, so the
// command never blocks on a full pipe.
func copyFiltered(r *os.File, w io.Writer, ending *atomic.Bool) {
	buf := make([]byte, 32*1024)
	for {
		if ending.Load() {
			_ = r.SetReadDeadline(time.Now().Add(idle))
		}
		n, err := r.Read(buf)
		if n > 0 && w != io.Discard {
			if _, werr := w.Write(buf[:n]); werr != nil {
				w = io.Discard
			}
		}
		if err != nil {
			return
		}
	}
}

// closeInherited marks every descriptor above 2 close-on-exec, so the
// command inherits none that the tool's caller left open (a terminal,
// say), only its standard ones.
func closeInherited() error {
	entries, err := os.ReadDir("/dev/fd")
	if err != nil {
		return err
	}
	for _, e := range entries {
		if fd, err := strconv.Atoi(e.Name()); err == nil && fd > 2 {
			syscall.CloseOnExec(fd)
		}
	}
	return nil
}

func sameFile(a, b *os.File) bool {
	ai, err1 := a.Stat()
	bi, err2 := b.Stat()
	return err1 == nil && err2 == nil && os.SameFile(ai, bi)
}

// isDevice reports whether f is a character device other than /dev/null,
// such as a terminal.
func isDevice(f *os.File) bool {
	info, err := f.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	null, err := os.Stat(os.DevNull)
	return err != nil || !os.SameFile(info, null)
}

// controlFilter writes what it gets without C0 control characters (but tab,
// newline and carriage return), DEL, and C1 control characters in UTF-8
// (0xC2 0x80 to 0xC2 0x9F).
type controlFilter struct {
	to      io.Writer
	pending bool // the last byte was 0xC2
}

func (c *controlFilter) Write(p []byte) (int, error) {
	out := make([]byte, 0, len(p)+1)
	for _, b := range p {
		if c.pending {
			c.pending = false
			if b >= 0x80 && b <= 0x9f {
				continue
			}
			out = append(out, 0xc2)
		}
		switch {
		case b == 0xc2:
			c.pending = true
		case b == '\t' || b == '\n' || b == '\r':
			out = append(out, b)
		case b < 0x20 || b == 0x7f:
		default:
			out = append(out, b)
		}
	}
	if _, err := c.to.Write(out); err != nil {
		return 0, err
	}
	return len(p), nil
}
