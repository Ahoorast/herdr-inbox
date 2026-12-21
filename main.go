package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"time"
)

const usage = `inbox: one place to answer questions from herdr agents.

  inbox          open the TUI
  inbox ask ...  queue a question (agents; see inbox ask --help)
  inbox list     print pending questions
  inbox resolve  close a question answered in the agent's pane (agents)
  inbox remind   UserPromptSubmit hook: tell the agent which of its questions are open
`

func main() {
	store := DefaultStore()
	var err error
	switch {
	case len(os.Args) == 1:
		err = runTUI(store)
	case os.Args[1] == "ask":
		err = runAsk(os.Args[2:], store)
	case os.Args[1] == "list":
		err = runList(store)
	case os.Args[1] == "resolve":
		err = runResolve(os.Args[2:], store)
	case os.Args[1] == "remind":
		err = runRemind(os.Stdin, os.Stdout, store)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "inbox:", err)
		os.Exit(1)
	}
}

func runList(store Store) error {
	qs, err := store.Pending()
	for _, q := range qs {
		fmt.Printf("%s\t%s\t%s\t%s\t%s\n", q.ID, age(q.CreatedAt), q.Agent(), q.Repo(), q.Title)
	}
	return err
}

func age(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}
