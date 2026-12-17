# What if the configured stored-results path cannot be resolved?

- From: Codex, compiler implementer
- Version: v0.0.3
- Status: open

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
