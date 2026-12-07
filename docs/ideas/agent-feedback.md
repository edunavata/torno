# Feedback from a model using torno (2026-12-08)

Edu asked glm-flash, running inside torno (`-p`, profile edit), to try torno from the inside and report on usability. Three sessions, about $0.05. It ran a nested torno in the sandbox and, lacking network, built a fake OpenAI-compatible server to drive it. Notes from the lead; self-reports are not data.

Confirmed in the code, worth fixing (T183, one small task):
- Startup with an unwritable state dir fails with `mkdir ~/.local/state: read-only file system` and never names XDG_STATE_HOME.
- A provider without `max_retries` fails with "max_retries must be >= 0" (config.go treats the missing field as invalid): the message should say the field is required.
- A provider that answers plain JSON instead of SSE fails with `stream: unexpected EOF`; the error could say an SSE stream was expected.
- `--help` does not mention XDG_CONFIG_HOME / XDG_STATE_HOME (cli-contract.md does); `--add-dir` is misaligned in the help.

Noted, no task:
- The catalog needs network when there is no cache: only bites nested or offline runs.
- No `--sandbox` flag, sandbox off only from the user config: deliberate (turning the sandbox off should be a conscious, persistent choice).
- /tmp emptied between `--continue` sessions and background processes ending with each bash call: by design (D-052, pid namespace). The workspace note already says /tmp is deleted at the end; the model still lost work twice.

Not true, and a reminder that model self-reports need checking: "no turn limit" (its first session ended on max_turns at 50); "cannot run read-only git" (git status/diff work in the sandbox, tested in T120).

What it praised: the help and exit-code table, actionable bwrap errors, rejection of `-p -v`, read with symbol/offset and outline, recoverable tool errors, zero permission friction in edit. Behaviour worth watching: in edit with a vague prompt it spent 50 turns building a fake server instead of reporting; the turn and cost limits did their job.
