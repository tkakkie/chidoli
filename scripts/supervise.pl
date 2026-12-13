#!/usr/bin/env perl
# Runs a command so that neither it nor anything it starts outlives the
# supervisor's caller. Used by orchestrate-lock.sh hold and run-agent.sh.
#
# Usage: scripts/supervise.pl <limit-seconds|0> <grace-seconds> -- <command...>
#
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
#   - when the command exits: whatever it left behind is stopped, and the
#     supervisor exits with the command's status (128 + signal if killed).
# Stopping: everything found is frozen (SIGSTOP), sent TERM and CONT, given
# <grace> seconds, then killed (KILL). Works on Linux and macOS. On macOS a
# process that leaves the command's process group and is orphaned within
# half a second of starting can be missed.
use strict;
use warnings;
use POSIX qw(:sys_wait_h :signal_h setpgid _exit);
use Time::HiRes qw(time sleep);

my ($limit, $grace, $sep, @cmd) = @ARGV;
unless (defined $sep && $sep eq '--' && @cmd
        && $limit =~ /^\d+$/ && $grace =~ /^\d+$/) {
  print STDERR "Usage: supervise.pl <limit-seconds|0> <grace-seconds> -- <command...>\n";
  exit 2;
}
my $parent = getppid();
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

my %known;              # pid => start time of every process seen as ours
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
waitpid($pid, WNOHANG) unless defined $status;
exit $why if defined $why;
exit(WIFEXITED($status) ? WEXITSTATUS($status) : 128 + WTERMSIG($status));

# Live processes that are ours: the command's process group, descendants
# of the supervisor, processes noted before (same PID and start time), and
# on Linux every process carrying the mark. Notes them all.
sub members {
  my (%kids, %start, %found);
  my $ps_pid = open(my $ps, '-|', 'ps', '-A', '-o', 'pid=,ppid=,pgid=,stat=,lstart=')
    or return ();
  while (<$ps>) {
    my ($p, $pp, $g, $st, @lstart) = split;
    next unless @lstart && $p =~ /^\d+$/ && $st !~ /^Z/;
    $start{$p} = "@lstart";
    push @{ $kids{$pp} }, $p;
    $found{$p} = 1 if $g == $pid;
    $found{$p} = 1 if defined $known{$p} && $known{$p} eq $start{$p};
  }
  close $ps;
  my @queue = ($$);
  while (@queue) {
    for my $c (@{ $kids{ shift @queue } || [] }) {
      next if $found{$c} && $found{$c} == 2;
      $found{$c} = 2;
      push @queue, $c;
    }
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
  delete @found{ $$, $ps_pid };
  my @live = grep { $start{$_} } keys %found;
  $known{$_} = $start{$_} for @live;
  return @live;
}

sub stop_all {
  my %all;
  for (1 .. 3) {        # freeze, and look again for anything just forked
    my @m = grep { !$all{$_} } members();
    last unless @m;
    kill 'STOP', @m;
    $all{$_} = 1 for @m;
  }
  return unless %all;
  my @all = keys %all;
  kill 'TERM', @all;
  kill 'CONT', @all;
  my $until = time + $grace;
  while (time < $until) {
    waitpid($pid, WNOHANG) unless defined $status;
    last unless members();
    sleep 0.1;
  }
  for (1 .. 5) {
    my @m = members();
    last unless @m;
    kill 'KILL', @m;
    sleep 0.05;
  }
}
