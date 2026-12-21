package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

const resolveUsage = `Usage: inbox resolve ID ANSWER

Close a question the user answered directly in your pane instead of in the inbox.
ANSWER is what they decided, in their words. Leave the question open if they only
asked about it or have not decided yet.
`

func runResolve(args []string, store Store) error {
	if len(args) != 2 || strings.TrimSpace(args[1]) == "" {
		return errors.New(resolveUsage)
	}
	return store.Resolve(args[0], args[1])
}

func (s Store) Resolve(id, answer string) error {
	q, err := s.Load(id)
	if err != nil {
		return err
	}
	if q.Status != Pending {
		return fmt.Errorf("question %s is already %s", id, q.Status)
	}
	q.Status = Answered
	q.Answer = answer
	q.AnsweredAt = time.Now()
	q.Draft = nil
	q.LastError = ""
	return s.Save(q)
}

// runRemind is a Claude Code UserPromptSubmit hook: what it prints is added to the agent's context.
func runRemind(stdin io.Reader, stdout io.Writer, store Store) error {
	paneID := os.Getenv("HERDR_PANE_ID")
	if paneID == "" {
		return nil
	}
	var hook struct {
		Prompt string `json:"prompt"`
	}
	if err := json.NewDecoder(stdin).Decode(&hook); err != nil {
		return err
	}
	qs, err := store.Pending()
	if err != nil {
		return err
	}
	var open strings.Builder
	for _, q := range qs {
		// Deliver marks a question answered only after herdr accepts the prompt, so its own reply still finds it pending.
		if q.PaneID == paneID && !strings.HasPrefix(hook.Prompt, replyPrefix(q)) {
			fmt.Fprintf(&open, "- %s: %s\n", q.ID, q.Title)
		}
	}
	if open.Len() > 0 {
		fmt.Fprintf(stdout, "Your questions still open in the user's inbox:\n%sIf this message answers one, run `inbox resolve ID ANSWER` for it. Otherwise leave it open.\n", open.String())
	}
	return nil
}
