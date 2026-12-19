package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The supervisor runs a command so that neither it nor anything it starts
// outlives the supervisor's caller. orchestrate-lock.sh hold and
// run-agent.sh use it:
//
//	tool supervise <caller-pid> <limit-seconds|0> <grace-seconds> -- <command> ...
//
// <caller-pid> is the PID of the script that starts it ($$); if that is not
// the supervisor's parent any more, nothing is started (exit 125). The times
// are whole numbers below 2^31.
// The supervisor puts itself in a process group of its own and the command
// in another, with default signal handling. While the command runs, it
// notes every process that belongs to it, by PID and start time, about every
// half second: the command's process group and every descendant, so it still
// knows a process that later moves to another process group or is left as
// an orphan. On Linux it also finds every process carrying an environment
// mark (CHIDOLI_SUPERVISED_<id>=1) that the command's descendants inherit.
// It stops all of them:
//   - when the time limit is reached: exit 124;
//   - when the supervisor gets HUP, INT or TERM: exit 128 + the signal;
//   - when its caller dies, even by SIGKILL and even if nobody reaps the
//     caller (the supervisor is re-parented): 125;
//   - when the command exits: whatever it left behind is stopped, and the
//     supervisor exits with the command's status (128 + signal if killed);
//   - when the anchor (below) does not start within ten seconds: 2.
//
// It checks for all of this five times a second, except while a process scan
// takes longer than that. While it waits for the anchor, it looks only for the
// signals and its caller: the time limit counts from the end of that wait, and
// a signal or a dead caller seen in it goes before everything else, also if the
// command has ended or the anchor has failed meanwhile. A command that cannot
// be started gives 127.
// If a process scan fails, the command's process group is still stopped. A
// scan is ps, reading its list and, on Linux, files in /proc, under one
// deadline of two seconds at most. One that takes longer counts as failed:
// its ps is killed, what it finds later is dropped, and until it has really
// ended, no other one is started.
// The command's process group is kept by an anchor process until the end,
// so its number is never reused while it may be signalled; processes are
// known by PID and start time (on Linux in clock ticks).
// Stopping: everything found is frozen (SIGSTOP), sent TERM and CONT, given
// <grace> seconds, then killed (KILL). Scans that hang lengthen this by two
// seconds before TERM and two before the end at most, so a supervisor told to
// stop has ended after <grace> and about six seconds. Works on Linux and macOS.
//
// One kind of process can be missed: one that leaves the command's process
// group and loses its parent before a scan sees it. A scan starts about half
// a second after the previous one ended, and a scan may take two seconds, so
// one that has just started may miss it and the next one see it up to about
// three seconds later. At the start of the command, the first scan comes only
// once the anchor has answered, so up to ten seconds; while a scan hangs, none
// comes. On Linux it must also have cleared its environment. Catching those
// needs containment by the system.
type supervisor struct {
	pid    int            // the command, and its process group
	anchor int            // keeps the process group; 0 if it did not start
	mark   string         // the environment variable of the command
	known  map[int]string // PID and start time of every process seen as ours
	scans  scanner
	scanOK bool // the last scan worked
	warned bool
}

const (
	callerGone = 125
	timeLimit  = 124
	notFound   = 127

	checkEvery = 200 * time.Millisecond
	scanWait   = 2 * time.Second
	pipeWait   = 200 * time.Millisecond // for output after ps itself has ended
)

var anchorWait = 10 * time.Second // changed only by tests

func supervise(args []string) (int, error) {
	if len(args) < 5 || args[3] != "--" {
		return 2, errors.New("usage: supervise <caller-pid> <limit-seconds|0> <grace-seconds> -- <command> ...")
	}
	n, err := numbers(args[:3])
	if err != nil {
		return 2, err
	}
	caller, limit, grace, command := n[0], n[1], time.Duration(n[2])*time.Second, args[4:]
	if args[0][0] == '0' {
		return 2, errors.New("not a PID: " + args[0])
	}
	if syscall.Getppid() != caller { // it died before we started
		return callerGone, nil
	}
	signals := make(chan os.Signal, 1) // keeps the first
	signal.Notify(signals, syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM)
	// No error matters here: a group leader stays one.
	_ = syscall.Setpgid(0, 0)

	s := &supervisor{
		mark:  fmt.Sprintf("CHIDOLI_SUPERVISED_%d_%d", os.Getpid(), time.Now().UnixNano()),
		known: map[int]string{},
	}
	// A command named without a slash whose first match in PATH is relative
	// to the working directory (an entry such as ".", "", "bin" or "../bin")
	// is refused: the directory the supervisor was started in may be a
	// worktree an agent wrote. The second test holds even when GODEBUG lets
	// LookPath return such a match without an error.
	path, err := exec.LookPath(command[0])
	if err == nil && !strings.Contains(command[0], "/") && !filepath.IsAbs(path) {
		err = fmt.Errorf("%s: found only through a relative entry of PATH", command[0])
	}
	if err != nil {
		return notFound, err
	}
	// Signals with a handler, and those the Go runtime handles, get their
	// default handling in the command. QUIT may still be ignored.
	if signal.Ignored(syscall.SIGQUIT) {
		signal.Notify(make(chan os.Signal, 1), syscall.SIGQUIT)
	}
	s.pid, err = syscall.ForkExec(path, command, &syscall.ProcAttr{
		Env:   append(os.Environ(), s.mark+"=1"),
		Files: []uintptr{0, 1, 2},
		Sys:   &syscall.SysProcAttr{Setpgid: true},
	})
	if err != nil {
		return notFound, fmt.Errorf("%s: %w", command[0], err)
	}
	// Why to stop, as an exit status, or 0.
	told := func() int {
		select {
		case got := <-signals:
			return 128 + int(got.(syscall.Signal))
		default:
		}
		if syscall.Getppid() != caller {
			return callerGone
		}
		return 0
	}
	// The command is not reaped before the anchor has joined, so its process
	// group still exists even if it has ended already.
	release, why, err := s.startAnchor(told)
	if why != 0 || err != nil {
		s.stopAll(grace)
		s.reap(0)
		if err != nil {
			return 2, fmt.Errorf("anchor: %w", err)
		}
		return why, nil
	}
	defer release()

	var status syscall.WaitStatus
	ended := false
	start := time.Now()
	var scanned time.Time
	for {
		if status, ended = s.reap(syscall.WNOHANG); ended {
			break
		}
		if why = told(); why != 0 {
			break
		}
		if limit > 0 && time.Since(start) >= time.Duration(limit)*time.Second {
			fmt.Fprintf(os.Stderr, "Reached the time limit of %d seconds; stopped the command.\n", limit)
			why = timeLimit
			break
		}
		if time.Since(scanned) >= 500*time.Millisecond {
			s.members(time.Now().Add(scanWait))
			scanned = time.Now()
		}
		time.Sleep(checkEvery)
	}
	s.stopAll(grace)
	if !ended {
		status, _ = s.reap(0)
	}
	switch {
	case why != 0:
		return why, nil
	case status.Signaled():
		return 128 + int(status.Signal()), nil
	}
	return status.ExitStatus(), nil
}

// reap waits for the command; with WNOHANG it only looks. It reports whether
// the command has ended.
func (s *supervisor) reap(options int) (syscall.WaitStatus, bool) {
	var status syscall.WaitStatus
	for {
		pid, err := syscall.Wait4(s.pid, &status, options, nil)
		if err != syscall.EINTR {
			return status, pid == s.pid
		}
	}
}

// startAnchor starts this program again as "tool anchor", which joins the
// command's process group, so the group's number cannot be reused while it
// may still be signalled. It returns once the anchor has joined, or with the
// reason once told gives one; then, and after an error, the anchor has ended.
// Otherwise it ends when release is called, or by itself when the supervisor
// dies, because that closes the pipe it reads.
func (s *supervisor) startAnchor(told func() int) (release func(), why int, err error) {
	self, err := os.Executable()
	if err != nil {
		return nil, 0, err
	}
	cmd := exec.Command(self, "anchor", strconv.Itoa(s.pid))
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, 0, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, 0, err
	}
	if err := cmd.Start(); err != nil {
		return nil, 0, err
	}
	s.anchor = cmd.Process.Pid
	release = func() {
		_ = cmd.Process.Kill()
		_ = in.Close()
		_ = cmd.Wait()
	}
	joined := make(chan error, 1)
	go func() {
		_, err := io.ReadFull(out, make([]byte, 1))
		joined <- err
	}()
	// A group-wide STOP from the command could keep the anchor from answering.
	if why, err = await(joined, told, anchorWait); why != 0 || err != nil {
		release()
		return nil, why, err
	}
	return release, 0, nil
}

// await waits for the anchor's answer. Meanwhile and once it is there, a
// reason to stop goes first. An answer given in time counts, however late it
// is seen.
func await(answer <-chan error, told func() int, wait time.Duration) (why int, err error) {
	for end := time.Now().Add(wait); ; {
		late := !time.Now().Before(end)
		err, ok := within(answer, min(checkEvery, time.Until(end)))
		if why := told(); why != 0 {
			return why, nil
		}
		if ok {
			return 0, err
		}
		if late {
			return 0, fmt.Errorf("no answer within %v", wait)
		}
	}
}

// anchor joins the process group, says so with one byte, and keeps the
// group in use until its input ends. It ignores the signals first: the
// command may send them to its own group at any moment.
func anchor(group string) (int, error) {
	n, err := numbers([]string{group})
	if err != nil {
		return 2, err
	}
	signal.Ignore(syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM)
	if err := syscall.Setpgid(0, n[0]); err != nil {
		return 2, err
	}
	if _, err := os.Stdout.Write([]byte{'\n'}); err != nil {
		return 2, err
	}
	if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
		return 2, err
	}
	return 0, nil
}

type process struct {
	pid, parent, group int
	start              string
}

// A scanner runs one process scan at a time.
type scanner struct {
	hung chan error // of a killed ps that has not ended yet; nil if none
	// mu is held while ps starts, so that a scan given up on is not missed
	// at that moment; running is the ps of the scan, while it runs.
	mu      sync.Mutex
	running *os.Process
	// busy gives the result of a scan that took too long, once it has ended;
	// nil if none. The result is dropped.
	busy chan scanned
	read func(string) ([]byte, error) // os.ReadFile; changed only by tests
}

// scanned is what one scan found: the live processes and, on Linux, those
// that carry the mark.
type scanned struct {
	all    []process
	marked map[int]bool
	err    error
}

var errHung = errors.New("the process scan took too long")

// scan lists the live processes and those that carry mark. All its work
// (running ps, reading its list and reading the files in /proc) must end
// before until, and at most scanWait after the scan starts; otherwise the
// scan counts as failed (errHung). The work runs apart from the caller, so
// that a read that hangs cannot hold the caller: while one that took too
// long has not ended, no other one starts, and its result is dropped. Only
// the caller changes what the supervisor knows.
func (s *scanner) scan(mark string, until time.Time) scanned {
	if s.busy != nil {
		select {
		case <-s.busy:
			s.busy = nil
		default:
			return scanned{err: errHung}
		}
	}
	until = earliest(until, time.Now().Add(scanWait))
	left := time.Until(until)
	if left <= 0 {
		return scanned{err: errHung}
	}
	done := make(chan scanned, 1)
	go func() { done <- s.collect(mark, until) }()
	r, ok := within(done, left)
	if !ok {
		s.giveUp()
		s.busy = done
		return scanned{err: errHung}
	}
	return r
}

// giveUp kills the ps of a scan that took too long. Its own deadline is the
// same, but the supervisor may end before that is seen. A ps that is still
// starting gets pipeWait to start; one that takes longer is killed by its
// scan once it has started, if the supervisor still runs.
func (s *scanner) giveUp() {
	for end := time.Now().Add(pipeWait); !s.mu.TryLock(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			return
		}
	}
	defer s.mu.Unlock()
	if s.running != nil {
		_ = s.running.Kill()
	}
}

func earliest(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

// collect does the work of one scan; nothing else runs it meanwhile. It
// gives up once until has come.
func (s *scanner) collect(mark string, until time.Time) scanned {
	all, err := s.list(until)
	if err != nil {
		return scanned{err: err}
	}
	return s.inspect(all, mark, until)
}

// inspect reads /proc for each process listed. It checks the time after
// every read, so that at most one read runs past until, and only work that
// ended before until counts.
func (s *scanner) inspect(all []process, mark string, until time.Time) scanned {
	late := func() bool { return !time.Now().Before(until) }
	if late() {
		return scanned{err: errHung}
	}
	marked := map[int]bool{}
	for i, p := range all {
		// ps gives start times in seconds; Linux also gives clock ticks.
		all[i].start += s.ticks(p.pid)
		if late() {
			return scanned{err: errHung}
		}
		if s.marked(p.pid, mark) {
			marked[p.pid] = true
		}
		if late() {
			return scanned{err: errHung}
		}
	}
	return scanned{all: all, marked: marked}
}

// run returns the output of ps and its PID, or errHung if it has not ended
// at that time or after scanWait.
func (s *scanner) run(ps *exec.Cmd, until time.Time) (string, int, error) {
	if s.hung != nil {
		select {
		case <-s.hung:
			s.hung = nil
		default: // a process that hangs in the system ignores even KILL
			return "", 0, errHung
		}
	}
	left := min(time.Until(until), scanWait)
	if left <= 0 {
		return "", 0, errHung
	}
	var out bytes.Buffer // read only once ps has ended
	ps.Stdout = &out
	// A child of ps may keep its standard output open. Without this, Wait
	// would not return before that child ends. With it, Wait gives
	// ErrWaitDelay: the list may be cut off, so the scan has failed.
	ps.WaitDelay = pipeWait
	s.mu.Lock()
	err := ps.Start()
	if err == nil {
		s.running = ps.Process
	}
	s.mu.Unlock()
	if err != nil {
		return "", 0, err
	}
	defer func() {
		s.mu.Lock()
		s.running = nil
		s.mu.Unlock()
	}()
	ended := make(chan error, 1)
	go func() { ended <- ps.Wait() }()
	// Starting it may have taken some of the time.
	err, ok := within(ended, min(time.Until(until), left))
	if !ok {
		_ = ps.Process.Kill()
		s.hung = ended
		return "", 0, errHung
	}
	if err != nil {
		return "", 0, err
	}
	return out.String(), ps.Process.Pid, nil
}

// within waits for a result, which counts also if it comes just at the end.
func within[T any](ended <-chan T, wait time.Duration) (T, bool) {
	late := time.NewTimer(wait)
	defer late.Stop()
	select {
	case r := <-ended:
		return r, true
	case <-late.C:
	}
	select {
	case r := <-ended:
		return r, true
	default:
		var none T
		return none, false
	}
}

// list returns the live processes, without the ps that lists them.
func (s *scanner) list(until time.Time) ([]process, error) {
	ps := exec.Command("ps", "-A", "-o", "pid=,ppid=,pgid=,stat=,lstart=")
	ps.Env = append(os.Environ(), "LC_ALL=C")
	ps.Stderr = os.Stderr
	out, self, err := s.run(ps, until)
	if err != nil {
		return nil, err
	}
	var all []process
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 5 || strings.HasPrefix(f[3], "Z") {
			continue
		}
		n, err := numbers(f[:3])
		if err != nil || n[0] == self {
			continue
		}
		all = append(all, process{n[0], n[1], n[2], strings.Join(f[4:], " ")})
	}
	if len(all) == 0 {
		return nil, errors.New("ps listed nothing")
	}
	return all, nil
}

func (s *scanner) readFile(name string) ([]byte, error) {
	if s.read != nil {
		return s.read(name)
	}
	return os.ReadFile(name)
}

// ticks returns the start time in /proc/<pid>/stat, or "" without one.
func (s *scanner) ticks(pid int) string {
	stat, err := s.readFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return ""
	}
	// The name, in parentheses, may hold anything; the start time is the
	// 20th field after it.
	f := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
	if len(f) < 20 {
		return ""
	}
	return " " + f[19]
}

// marked reports whether the process carries the mark (only on Linux).
func (s *scanner) marked(pid int, mark string) bool {
	env, err := s.readFile(filepath.Join("/proc", strconv.Itoa(pid), "environ"))
	return err == nil && strings.Contains("\x00"+string(env), "\x00"+mark+"=1\x00")
}

// members returns the live processes that are ours, and notes them: the
// command's process group, processes noted before (same PID and start
// time), on Linux those with the mark, and the descendants of all of them
// and of the supervisor (one that was orphaned keeps its children). It
// returns none if the scan fails or has not ended at that time.
func (s *supervisor) members(until time.Time) []int {
	found := s.scans.scan(s.mark, until)
	all, err := found.all, found.err
	s.scanOK = err == nil
	if err != nil {
		if !s.warned {
			fmt.Fprintln(os.Stderr, "supervise: could not list processes; stopping the process group only.")
			s.warned = true
		}
		return nil
	}
	self := os.Getpid()
	children := map[int][]int{}
	start := map[int]string{}
	queue := []int{self}
	for _, p := range all {
		children[p.parent] = append(children[p.parent], p.pid)
		start[p.pid] = p.start
		if p.group == s.pid || s.known[p.pid] == p.start || found.marked[p.pid] {
			queue = append(queue, p.pid)
		}
	}
	seen := map[int]bool{}
	var ours []int
	for len(queue) > 0 {
		pid := queue[0]
		queue = queue[1:]
		if seen[pid] {
			continue
		}
		seen[pid] = true
		queue = append(queue, children[pid]...)
		if pid != self && pid != s.anchor {
			s.known[pid] = start[pid]
			ours = append(ours, pid)
		}
	}
	return ours
}

// toGroup sends the signal to the command's process group, so that a failed
// scan still stops it. A process that is gone is no error, here and below.
func (s *supervisor) toGroup(sig syscall.Signal) { _ = syscall.Kill(-s.pid, sig) }

func toEach(sig syscall.Signal, pids []int) {
	for _, pid := range pids {
		_ = syscall.Kill(pid, sig)
	}
}

// left returns the processes that are still there, and whether there may be
// any: without a scan, whether the process group still exists.
func (s *supervisor) left(until time.Time) ([]int, bool) {
	pids := s.members(until)
	return pids, len(pids) > 0 || (!s.scanOK && syscall.Kill(-s.pid, 0) == nil)
}

func (s *supervisor) stopAll(grace time.Duration) {
	s.toGroup(syscall.SIGSTOP)
	frozen := map[int]bool{}
	var all []int
	until := time.Now().Add(scanWait) // for all these scans together
	for range 3 {                     // freeze, and look again for anything just forked
		var found []int
		for _, pid := range s.members(until) {
			if !frozen[pid] {
				frozen[pid] = true
				found = append(found, pid)
			}
		}
		if len(found) == 0 {
			break
		}
		toEach(syscall.SIGSTOP, found)
		all = append(all, found...)
	}
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGCONT} {
		s.toGroup(sig)
		toEach(sig, all)
	}
	// Zombies do not count as left.
	for end := time.Now().Add(grace); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if _, some := s.left(end); !some {
			break // and look once more below
		}
	}
	until = time.Now().Add(scanWait) // and for these
	for range 5 {
		pids, some := s.left(until)
		if !some {
			return
		}
		toEach(syscall.SIGKILL, pids)
		s.toGroup(syscall.SIGKILL)
		time.Sleep(50 * time.Millisecond)
	}
}
