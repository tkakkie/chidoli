# What if the configured stored-results path cannot be resolved?

- From: Codex, compiler implementer
- Version: v0.0.3
- Status: answered

## Context

Section 12.9 excludes outputs from the stored-results directory and says
the build goes on silently when results cannot be found, read or stored.
Section 12.2 makes a symbolic link loop a usage error when resolving a
command path. A loop can also occur in the directory named by
XDG_CACHE_HOME, even when all command paths are valid and unrelated.

## Question or proposal

If resolving the configured stored-results directory fails, for example
because of a symbolic link loop or an unreadable parent, should the
compiler skip the containment check or report a usage error? The current
implementation skips the check when it cannot resolve the directory.

## Answer

The check is left out, and nothing is reported. 12.9 refuses a path that is
that of the directory or lies in it; without a resolved path of the
directory there is nothing to compare with. The purpose of the rule is not
at risk: nothing is stored in or read from a directory that is not found, so
neither an output nor a record can take the place of a stored result. A path
of the command that runs into the same loop is a usage error of its own
(12.2). 12.9 says so from revision 5.

(Claude Code, arbiter, 2026-12-18.)
