#!/usr/bin/env bash
# Copy stdin to the clipboard with the first transport that works: wl-copy
# (Wayland), xclip and xsel (X11), and finally an OSC 52 escape written to the
# controlling terminal, which also works over ssh and tmux (DCS passthrough).
# Always prints the path stdin is redirected from, or "-" for a pipe or a tty.
# Usage: scripts/clip.sh < file
set -euo pipefail

tmp=$(mktemp)
trap 'rm -f -- "$tmp"' EXIT
cat >"$tmp"

copied=
if command -v wl-copy >/dev/null 2>&1 && wl-copy <"$tmp" 2>/dev/null; then
	copied=wl-copy
elif command -v xclip >/dev/null 2>&1 && xclip -selection clipboard -i <"$tmp" 2>/dev/null; then
	copied=xclip
elif command -v xsel >/dev/null 2>&1 && xsel -b -i <"$tmp" 2>/dev/null; then
	copied=xsel
elif [ -w /dev/tty ]; then
	# OSC 52: the terminal sets the clipboard of the machine it runs on.
	b64=$(base64 -w0 <"$tmp" 2>/dev/null || true)
	seq=$(printf '\033]52;c;%s\007' "$b64")
	if [ -n "${TMUX:-}" ]; then
		# \\ is a single backslash in printf: write it as \134 so shellcheck
		# (SC1003) does not read the DCS terminator as a quoting mistake.
		seq=$(printf '\033Ptmux;\033%s\033\134' "$seq")
	fi
	if [ -n "$b64" ] && printf '%s' "$seq" >/dev/tty 2>/dev/null; then
		copied="OSC 52"
	fi
fi

if [ -z "$copied" ]; then
	echo "clip: no transport worked (install wl-clipboard, xclip or xsel, or run in a terminal)" >&2
else
	bytes=$(wc -c <"$tmp")
	echo "clip: ${bytes// /} bytes copied with $copied" >&2
fi

# The caller keeps the file around: say which one was copied.
path=$(readlink -f /proc/self/fd/0 2>/dev/null || true)
if [ -n "$path" ] && [ -f "$path" ]; then
	printf '%s\n' "$path"
else
	printf '%s\n' -
fi

[ -n "$copied" ]
