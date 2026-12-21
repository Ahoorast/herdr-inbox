# inbox

One screen for every question your herdr agents are waiting on. Agents queue a
question and end their turn; you answer in a Telescope-like TUI whenever you get
to it, and the answer is typed into the asking agent's pane as its next prompt.

## Install

```sh
git clone https://github.com/Ahoorast/herdr-inbox && cd herdr-inbox
go build -o ~/.local/bin/inbox .
```

## Use

```sh
inbox        # open the TUI
inbox list   # pending questions, plain text
```

Questions live as JSON files in `$XDG_STATE_HOME/inbox/questions/`
(default `~/.local/state/inbox/questions/`). Leaving the TUI loses nothing.

| key | action |
| --- | --- |
| `j`/`k`, `g`/`G` | move |
| `/`, `esc` | fuzzy filter (title, body, agent, repo), clear it |
| `enter` | answer: `j`/`k`+`enter` or `1`-`9` picks, `n` writes a note sent with the pick, `s` sends the note alone |
| `o` | jump to the asking agent (`herdr agent focus`) |
| `d` | dismiss, nothing is sent |
| `r` | retry an answer whose delivery failed |
| `ctrl-d`/`ctrl-u` | scroll preview (also while answering) |
| `tab` | full-width preview: `j`/`k`, `g`/`G` scroll, `tab`/`esc` back |
| `?`, `q` | help, quit |

Delivery runs `herdr agent prompt <pane> "[inbox] Reply to \"<title>\": <choice>\n<note>"`
(either part may be missing). A question is marked answered only after herdr accepts
the prompt. On failure it stays pending with the error and the undelivered answer
shown, ready for `r`. `INBOX_HERDR_BIN` overrides the herdr binary.

## For agents

```sh
inbox ask --title "Drop the legacy v1 endpoint?" \
  --body "Nothing has called /v1/users in 30 days." \
  --option "Delete it" --option "Keep it" --recommend "Delete it"
```

`--body -` reads markdown from stdin, `--free` asks for a typed answer instead of
options. It must run inside a herdr pane. It returns immediately; end your turn and
the answer arrives as your next prompt. Full details in `inbox ask --help`.

The user can also answer by typing in the agent's pane. The agent then closes the
question itself with `inbox resolve ID ANSWER`. To remind it, add `inbox remind` as a
Claude Code `UserPromptSubmit` hook in `~/.claude/settings.json`: it lists the pane's open
questions to the agent with each message the user sends.

```json
{ "hooks": { "UserPromptSubmit": [{ "hooks": [{ "type": "command", "command": "inbox remind", "timeout": 10 }] }] } }
```
