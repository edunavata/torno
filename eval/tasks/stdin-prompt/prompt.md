# Fix the confirmation prompt that never waits

`ask.sh` runs the pre-flight command `preflight.sh` as a child process and then
asks the operator whether to continue. `preflight.sh` reads standard input
until EOF, like a real pre-flight command that drains its input (a login, a
`git` command, an installer).

The script is broken. When standard input is a pipe or a file, the pre-flight
command consumes all of it, so the `read` of the confirmation prompt sees EOF
and the script always aborts, whatever the operator typed.

Fix `ask.sh` so that:

- It keeps running `preflight.sh` as a child process; the marker the child
  prints is part of the output.
- The pre-flight command must not consume the input meant for the prompt.
- The confirmation prompt reads the operator's answer from the standard input
  the script was started with. Do not read from `/dev/tty`: the script must
  keep working with a pipe or a redirected file.
- `y` or `Y` (and nothing else) continues: print `continuing` and exit 0.
- Any other answer, and EOF, aborts: print `aborted` and exit 0.

Keep it a small bash script, no dependencies and no network. Only `ask.sh` is
yours to change; leave `preflight.sh` as it is.
