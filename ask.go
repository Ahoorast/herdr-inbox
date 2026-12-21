package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"time"
)

const askUsage = `Usage: inbox ask --title TITLE [--body MARKDOWN | --body -] (--option LABEL --option LABEL ... [--recommend LABEL] | --free)

Queue a question for the user and return immediately. Do not wait or poll.
After running this, END YOUR TURN. The user answers in the inbox TUI whenever
they get to it (minutes or days later), and the answer is typed into this pane
as your next prompt, in the form:

  [inbox] Reply to "TITLE": CHOICE
  NOTE

CHOICE is one of your option labels, NOTE is free text from the user. Either
can be missing.

The user may also answer by typing in this pane. Then closing the question is your
job: run inbox resolve ID ANSWER.

Flags:
  --title TEXT      Short one-line title shown in the list (required).
  --body TEXT       Markdown with the context the user needs to decide: what you
                    found, the trade-offs, code blocks. Use "-" to read stdin.
  --option LABEL    A possible answer. Repeat it; at least 2 are required unless
                    --free is given. Keep labels short and self-explanatory.
  --recommend LABEL Your recommended option; must equal one --option exactly.
  --free            No options: the user types a free-form answer.

Must run inside a herdr pane (HERDR_PANE_ID set), since that is where the answer
is delivered.

Example:
  inbox ask --title "Drop the legacy v1 endpoint?" \
    --body "$(cat <<'EOF'
  Nothing has called /v1/users in 30 days (access logs).
  Removing it deletes ~400 lines.
  EOF
  )" \
    --option "Delete it" --option "Keep it" --recommend "Delete it"
`

type repeated []string

func (r *repeated) String() string     { return fmt.Sprint(*r) }
func (r *repeated) Set(v string) error { *r = append(*r, v); return nil }

func runAsk(args []string, store Store) error {
	fs := flag.NewFlagSet("ask", flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(fs.Output(), askUsage) }
	title := fs.String("title", "", "")
	body := fs.String("body", "", "")
	recommend := fs.String("recommend", "", "")
	free := fs.Bool("free", false, "")
	var options repeated
	fs.Var(&options, "option", "")
	if err := fs.Parse(args); err != nil {
		return err
	}

	switch {
	case *title == "":
		return errors.New("--title is required")
	case *free && len(options) > 0:
		return errors.New("--free takes no --option")
	case !*free && len(options) < 2:
		return errors.New("give at least 2 --option, or --free for a typed answer")
	case *recommend != "" && !slices.Contains(options, *recommend):
		return fmt.Errorf("--recommend %q is not one of the options", *recommend)
	}
	paneID := os.Getenv("HERDR_PANE_ID")
	if paneID == "" {
		return errors.New("HERDR_PANE_ID is not set: inbox ask must run inside a herdr pane, otherwise the answer cannot be delivered")
	}
	if *body == "-" {
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			return err
		}
		*body = string(data)
	}
	cwd, _ := os.Getwd()

	q := Question{
		ID:          newID(),
		CreatedAt:   time.Now(),
		Title:       *title,
		Body:        *body,
		Options:     options,
		Recommended: *recommend,
		Free:        *free,
		PaneID:      paneID,
		WorkspaceID: os.Getenv("HERDR_WORKSPACE_ID"),
		TabID:       os.Getenv("HERDR_TAB_ID"),
		Cwd:         cwd,
		Status:      Pending,
	}
	q.AgentName, q.AgentLabel = agentIdentity(paneID)
	if err := store.Save(q); err != nil {
		return err
	}
	fmt.Printf("Queued question %s. End your turn now; the user's answer will arrive as your next prompt. If they answer by typing here instead, run: inbox resolve %s ANSWER\n", q.ID, q.ID)
	return nil
}

// agentIdentity is best effort: a question without a name is still deliverable by pane id.
func agentIdentity(paneID string) (name, label string) {
	result, err := herdr("agent", "get", paneID)
	if err != nil {
		return "", ""
	}
	var r struct {
		Agent struct {
			Name                  *string `json:"name"`
			TerminalTitleStripped string  `json:"terminal_title_stripped"`
		} `json:"agent"`
	}
	if json.Unmarshal(result, &r) != nil {
		return "", ""
	}
	if r.Agent.Name != nil {
		name = *r.Agent.Name
	}
	return name, r.Agent.TerminalTitleStripped
}
