package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

func herdrBin() string {
	if bin := os.Getenv("INBOX_HERDR_BIN"); bin != "" {
		return bin
	}
	return "herdr"
}

type herdrReply struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// herdr runs the herdr CLI and returns its result payload, turning herdr's JSON error into a Go error.
func herdr(args ...string) (json.RawMessage, error) {
	out, err := exec.Command(herdrBin(), args...).CombinedOutput()
	var reply herdrReply
	parsed := json.Unmarshal(out, &reply) == nil
	if parsed && reply.Error != nil {
		return nil, fmt.Errorf("%s: %s", reply.Error.Code, reply.Error.Message)
	}
	if err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return nil, errors.New(msg)
		}
		return nil, err
	}
	return reply.Result, nil
}

func answerMessage(q Question, a Answer) string {
	if a.Choice == "" {
		return fmt.Sprintf("[inbox] Note on %q, no option chosen: %s", q.Title, a.Note)
	}
	msg := fmt.Sprintf("[inbox] Answer to %q: %s", q.Title, a.Choice)
	if a.Note != "" {
		msg += "\nNote: " + a.Note
	}
	return msg
}

// Deliver types the answer into the asking agent's pane. The question is marked answered only
// after herdr accepts the prompt; until then the answer is kept as a draft so nothing typed is lost.
func (s Store) Deliver(id string, a Answer) (Question, error) {
	q, err := s.Load(id)
	if err != nil {
		return q, err
	}
	if q.Status != Pending {
		return q, fmt.Errorf("question %s is already %s", id, q.Status)
	}
	q.Draft = &a
	if err := s.Save(q); err != nil {
		return q, err
	}
	msg := answerMessage(q, a)
	if _, err := herdr("agent", "prompt", q.PaneID, msg); err != nil {
		q.LastError = err.Error()
		if saveErr := s.Save(q); saveErr != nil {
			return q, errors.Join(err, saveErr)
		}
		return q, err
	}
	q.Status = Answered
	q.Answer = msg
	q.AnsweredAt = time.Now()
	q.Draft = nil
	q.LastError = ""
	return q, s.Save(q)
}

func (s Store) Dismiss(id string) error {
	q, err := s.Load(id)
	if err != nil {
		return err
	}
	q.Status = Dismissed
	return s.Save(q)
}
