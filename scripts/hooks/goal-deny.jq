# goal-deny.jq — What the goal deny hooks share: reading the Bash(<prefix>:*)
# rules of orca/settings/goal.deny.json and matching a command line against
# them. Loaded with `jq -L <this directory> 'include "goal-deny"; ...'`.

# goal_deny_prefixes — the <prefix> of every Bash(<prefix>:*) rule in the
# input array of deny rules.
def goal_deny_prefixes: [.[] | capture("^Bash\\((?<p>.+):\\*\\)$") | .p];

# goal_deny_runs($line; $prefixes) — true when $line is a string that runs one
# of $prefixes as a command: at the start, or after `;`, `&`, `|`, `(`, `{`,
# `!`, a quote, a backtick, a newline, or a shell keyword (if, then, else,
# elif, do, while, until, time, xargs); behind env, command, exec, nohup,
# sudo, builtin or VAR=value words; by a path ending in its first word; with
# any run of spaces, and options, between its words; and ending at a space,
# an operator, a closing bracket, a quote or a redirection.
# A quote counts as a start so that `bash -c 'orca slack'` is caught; the cost
# is that a line only quoting the words, such as `grep 'orca slack'` or a
# commit message naming them, is matched too.
def goal_deny_runs($line; $prefixes):
  ($line | type) == "string"
  and any($prefixes[]; . as $x | $line | test(
    "(^|[;&|(`\"'\\n{!]|(^|\\s)(if|then|else|elif|do|while|until|time|xargs)\\s)\\s*"
    + "((env|command|exec|nohup|sudo|builtin)\\s+|[A-Za-z_][A-Za-z0-9_]*=\\S*\\s+)*"
    + "(\\S*/)?"
    + ($x | gsub("(?<c>[.*+?^${}()|\\[\\]\\\\])"; "\\\(.c)") | gsub(" +"; "\\s+(-\\S*\\s+)*"))
    + "([\\s;&|)}`\"'<>]|$)"));
