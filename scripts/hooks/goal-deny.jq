# goal-deny.jq — What the goal deny hooks share: reading the Bash(<prefix>:*)
# rules of orca/settings/goal.deny.json and matching a command line against
# them. Loaded with `jq -L <this directory> 'include "goal-deny"; ...'`.

# goal_deny_prefixes — the <prefix> of every Bash(<prefix>:*) rule in the
# input array of deny rules.
def goal_deny_prefixes: [.[] | capture("^Bash\\((?<p>.+):\\*\\)$") | .p];

# goal_deny_runs($line; $prefixes) — true when $line is a string that runs one
# of $prefixes as a command: at the start, or after `;`, `&`, `|`, `(`, a
# quote, a backtick, or a newline, with any run of spaces between its words.
def goal_deny_runs($line; $prefixes):
  ($line | type) == "string"
  and any($prefixes[]; . as $x | $line | test("(^|[;&|(`\"'\\n])\\s*" + ($x | gsub("(?<c>[.*+?^${}()|\\[\\]\\\\])"; "\\\(.c)") | gsub(" +"; "\\s+")) + "(\\s|$)"));
