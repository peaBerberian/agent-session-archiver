# agent-session-archiver

Just a tool I use to save my agent sessions locally for later, not to
resume them but to actually read them again.

Build and run:

```sh
go build -o agent-session-archiver .
./agent-session-archiver
```

The default command shows the 20 most recently modified sessions and prompts for
one. The archive is written to `codex-session.md`.

Useful non-interactive options:

```sh
agent-session-archiver --list
agent-session-archiver --session 01a05851 --output session.md
agent-session-archiver --session /path/to/rollout.jsonl --output -
agent-session-archiver --limit 0
```

Run `agent-session-archiver --help` for all options.
