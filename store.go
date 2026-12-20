package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type Status string

const (
	Pending   Status = "pending"
	Answered  Status = "answered"
	Dismissed Status = "dismissed"
)

// Answer is what the user chose. A custom answer is just a Choice that is not one of the options;
// an empty Choice with a Note replies without picking, to keep the conversation going.
type Answer struct {
	Choice string `json:"choice"`
	Note   string `json:"note,omitempty"`
}

type Question struct {
	ID          string    `json:"id"`
	CreatedAt   time.Time `json:"created_at"`
	Title       string    `json:"title"`
	Body        string    `json:"body"`
	Options     []string  `json:"options"`
	Recommended string    `json:"recommended,omitempty"`
	Free        bool      `json:"free"`
	PaneID      string    `json:"pane_id"`
	WorkspaceID string    `json:"workspace_id,omitempty"`
	TabID       string    `json:"tab_id,omitempty"`
	Cwd         string    `json:"cwd"`
	AgentName   string    `json:"agent_name,omitempty"`
	AgentLabel  string    `json:"agent_label,omitempty"`
	Status      Status    `json:"status"`
	// Draft holds an answer the user gave whose delivery has not succeeded yet, so a retry reuses it.
	Draft      *Answer   `json:"draft,omitempty"`
	Answer     string    `json:"answer,omitempty"`
	AnsweredAt time.Time `json:"answered_at,omitzero"`
	LastError  string    `json:"last_error,omitempty"`
}

func (q Question) Agent() string {
	if q.AgentName != "" {
		return q.AgentName
	}
	if q.AgentLabel != "" {
		return q.AgentLabel
	}
	return q.PaneID
}

func (q Question) Repo() string { return filepath.Base(q.Cwd) }

type Store struct{ Dir string }

func DefaultStore() Store {
	state := os.Getenv("XDG_STATE_HOME")
	if state == "" {
		home, _ := os.UserHomeDir()
		state = filepath.Join(home, ".local", "state")
	}
	return Store{Dir: filepath.Join(state, "inbox", "questions")}
}

func newID() string {
	b := make([]byte, 3)
	rand.Read(b)
	return time.Now().Format("0102-150405") + "-" + hex.EncodeToString(b)
}

func (s Store) path(id string) string { return filepath.Join(s.Dir, id+".json") }

func (s Store) Save(q Question) error {
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(q, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.Dir, ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.path(q.ID))
}

func (s Store) Load(id string) (Question, error) {
	var q Question
	data, err := os.ReadFile(s.path(id))
	if err != nil {
		return q, err
	}
	return q, json.Unmarshal(data, &q)
}

// Pending returns pending questions, oldest first. Unreadable files are skipped, not fatal:
// one corrupt file must not hide every other question.
func (s Store) Pending() ([]Question, error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var qs []Question
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || strings.HasPrefix(id, ".") {
			continue
		}
		q, err := s.Load(id)
		if err == nil && q.Status == Pending {
			qs = append(qs, q)
		}
	}
	sort.Slice(qs, func(i, j int) bool { return qs[i].CreatedAt.Before(qs[j].CreatedAt) })
	return qs, nil
}
