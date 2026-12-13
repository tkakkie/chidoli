#!/usr/bin/env perl
# Runs a command so that neither it nor anything it starts outlives the
# supervisor's caller. Used by orchestrate-lock.sh hold and run-agent.sh.
#
# Usage: scripts/supervise.pl <caller-pid> <limit-seconds|0> <grace-seconds> -- <command...>
#
# <caller-pid> is the PID of the script that starts it ($$); if that is not
# the supervisor's parent any more, nothing is started (exit 125).
# The supervisor puts itself in a process group of its own and the command
# in another, with default signal handling. While the command runs, it
# notes every process that belongs to it, by PID and start time, every half
# second: the command's process group and every descendant, so it still
# knows a process that later moves to another process group or is left as
# an orphan. On Linux it also finds every process carrying an environment
# mark (CHIDOLI_SUPERVISED_<id>=1) that the command's descendants inherit.
# It stops all of them:
#   - when the time limit is reached: exit 124;
#   - when the supervisor gets HUP, INT or TERM: exit 128 + the signal;
#   - within a fifth of a second after its caller dies, even by SIGKILL and
#     even if nobody reaps the caller (the supervisor is re-parented): 125;
# If a process scan fails, the command's process group is still stopped.
#   - when the command exits: whatever it left behind is stopped, and the
#     supervisor exits with the command's status (128 + signal if killed).
# The command's process group is kept by an anchor process until the end,
# so its number is never reused while it may be signalled; processes are
# known by PID and start time (on Linux in clock ticks).
# Stopping: everything found is frozen (SIGSTOP), sent TERM and CONT, given
# <grace> seconds, then killed (KILL). Works on Linux and macOS. A process
# that leaves the command's process group and is orphaned within half a
# second of starting can be missed (on Linux only if it also clears its
# environment); catching those needs containment by the system.
use strict;
use warnings;
use POSIX qw(:sys_wait_h :signal_h setpgid _exit);
use Time::HiRes qw(time sleep);

my ($parent, $limit, $grace, $sep, @cmd) = @ARGV;
unless (defined $sep && $sep eq '--' && @cmd && $parent =~ /^[1-9]\d*$/
        && $limit =~ /^\d+$/ && $grace =~ /^\d+$/) {
  print STDERR "Usage: supervise.pl <caller-pid> <limit-seconds|0> <grace-seconds> -- <command...>\n";
  exit 2;
}
exit 125 if getppid() != $parent;    # the caller died before we started
my $mark = sprintf 'CHIDOLI_SUPERVISED_%d_%d_%d', $$, time, int(rand(1e9));
my $proc = -r '/proc/self/environ';
my %signum = (HUP => 1, INT => 2, TERM => 15);
my $got = '';
$SIG{$_} = do { my $s = $_; sub { $got ||= $s } } for keys %signum;
setpgid(0, 0);

my $pid = fork;
defined $pid or die "fork: $!\n";
if ($pid == 0) {
  setpgid(0, 0);
  $SIG{$_} = 'DEFAULT' for qw(HUP INT TERM QUIT PIPE);
  sigprocmask(SIG_SETMASK, POSIX::SigSet->new);
  $ENV{$mark} = 1;
  exec { $cmd[0] } @cmd or do { print STDERR "$cmd[0]: $!\n"; _exit(127) };
}
setpgid($pid, $pid);    # also in the parent, so there is no race

# An anchor process stays in the command's process group until the end, so
# the group's number cannot be reused while it may still be signalled. It
# ignores HUP, INT and TERM and leaves once the supervisor is gone.
my $sup = $$;
my $anchor = fork;
defined $anchor or die "fork: $!\n";
if ($anchor == 0) {
  $SIG{$_} = 'IGNORE' for qw(HUP INT TERM);
  open(STDIN, '<', '/dev/null'); open(STDOUT, '>', '/dev/null'); open(STDERR, '>', '/dev/null');
  setpgid(0, $pid) or _exit(1);
  sleep 0.5 while getppid() == $sup;
  _exit(0);
}

my %known;              # pid => start time of every process seen as ours
my ($warned, $scan_ok);
my $end = $limit ? time + $limit : 0;
my $next_scan = 0;
my ($status, $why);
while (1) {
  if (waitpid($pid, WNOHANG) == $pid) { $status = $?; last }
  if ($got) { $why = 128 + $signum{$got}; last }
  if (getppid() != $parent) { $why = 125; last }
  if ($end && time >= $end) {
    print STDERR "Reached the time limit of $limit seconds; stopped the command.\n";
    $why = 124; last;
  }
  if (time >= $next_scan) { members(); $next_scan = time + 0.5 }
  sleep 0.2;
}
stop_all();
waitpid($pid, 0) unless defined $status;
kill 'KILL', $anchor;
waitpid($anchor, 0);
exit $why if defined $why;
exit(WIFEXITED($status) ? WEXITSTATUS($status) : 128 + WTERMSIG($status));

# Live processes that are ours: the command's process group, descendants
# of the supervisor, processes noted before (same PID and start time), and
# on Linux every process carrying the mark. Notes them all.
sub members {
  my (%kids, %start, %found);
  my $ps_pid = open(my $ps, '-|', 'ps', '-A', '-o', 'pid=,ppid=,pgid=,stat=,lstart=');
  $scan_ok = 0;
  unless ($ps_pid) { scan_failed(); return () }
  my $lines = 0;
  while (<$ps>) {
    $lines++;
    my ($p, $pp, $g, $st, @lstart) = split;
    next unless @lstart && $p =~ /^\d+$/ && $st !~ /^Z/;
    $start{$p} = "@lstart";
    push @{ $kids{$pp} }, $p;
    $found{$p} = 1 if $g == $pid;
  }
  unless (close($ps) && $lines) { scan_failed(); return () }
  $scan_ok = 1;
  # ps gives start times in seconds; Linux also gives clock ticks.
  if ($proc) {
    for my $p (keys %start) {
      open(my $f, '<', "/proc/$p/stat") or next;
      my $stat = <$f> // '';
      my @after = split ' ', substr($stat, rindex($stat, ')') + 2);
      $start{$p} .= " $after[19]" if defined $after[19];
    }
  }
  for my $p (keys %start) {
    $found{$p} = 1 if defined $known{$p} && $known{$p} eq $start{$p};
  }
  if ($proc) {
    for my $dir (glob '/proc/[0-9]*') {
      my ($p) = $dir =~ m{(\d+)$};
      next unless $start{$p};
      open(my $f, '<', "$dir/environ") or next;
      local $/;
      my $env = <$f> // '';
      $found{$p} = 1 if index("\0$env", "\0$mark=1\0") >= 0;
    }
  }
  # Descendants of the supervisor and of every process already found
  # (one that was orphaned keeps its children).
  delete @found{ $$, $ps_pid };
  my @queue = ($$, keys %found);
  while (@queue) {
    for my $c (@{ $kids{ shift @queue } || [] }) {
      next if $c == $ps_pid || ($found{$c} && $found{$c} == 2);
      $found{$c} = 2;
      push @queue, $c;
    }
  }
  delete @found{ $$, $ps_pid, $anchor };
  my @live = grep { $start{$_} } keys %found;
  $known{$_} = $start{$_} for @live;
  return @live;
}

sub scan_failed {
  print STDERR "supervise.pl: could not list processes; stopping the process group only.\n"
    unless $warned++;
}

# Always signals the command's process group too, so a failed scan still
# stops it.
sub stop_all {
  my %all;
  kill 'STOP', -$pid;
  for (1 .. 3) {        # freeze, and look again for anything just forked
    my @m = grep { !$all{$_} } members();
    last unless @m;
    kill 'STOP', @m;
    $all{$_} = 1 for @m;
  }
  my @all = keys %all;
  kill 'TERM', -$pid, @all;
  kill 'CONT', -$pid, @all;
  my $until = time + $grace;
  # The command is not reaped before the end, so its PID and process group
  # cannot be reused meanwhile. Zombies do not count as left.
  while (time < $until) {
    last unless members() || (!$scan_ok && kill 0, -$pid);
    sleep 0.1;
  }
  for (1 .. 5) {
    my @m = members();
    last unless @m || (!$scan_ok && kill 0, -$pid);
    kill 'KILL', @m;
    kill 'KILL', -$pid;
    sleep 0.05;
  }
}
