package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// fakeHerdr installs a herdr stand-in that records its argv (NUL-separated) and replies with reply/exit.
func fakeHerdr(t *testing.T, reply string, exit int) (argsFile string) {
	t.Helper()
	dir := t.TempDir()
	argsFile = filepath.Join(dir, "args")
	script := filepath.Join(dir, "herdr")
	body := "#!/bin/sh\nprintf '%s\\0' \"$@\" > " + argsFile + "\necho '" + reply + "'\nexit " + strconv.Itoa(exit) + "\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("INBOX_HERDR_BIN", script)
	return argsFile
}

func recordedArgs(t *testing.T, file string) []string {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00")
}

func askOne(t *testing.T, store Store, args ...string) Question {
	t.Helper()
	fakeHerdr(t, `{"result":{"agent":{"name":"impl-x","terminal_title_stripped":"title"}}}`, 0)
	t.Setenv("HERDR_PANE_ID", "w1:p2")
	if err := runAsk(args, store); err != nil {
		t.Fatal(err)
	}
	qs, err := store.Pending()
	if err != nil || len(qs) != 1 {
		t.Fatalf("pending = %v, %v", qs, err)
	}
	return qs[0]
}

func TestAskQueuesPendingQuestion(t *testing.T) {
	store := Store{Dir: t.TempDir()}
	q := askOne(t, store, "--title", "Pick", "--body", "ctx", "--option", "A", "--option", "B", "--recommend", "B")
	if q.Title != "Pick" || q.PaneID != "w1:p2" || q.AgentName != "impl-x" || q.Recommended != "B" || len(q.Options) != 2 {
		t.Fatalf("unexpected question %+v", q)
	}
}

func TestAskRejectsUndeliverableOrInvalid(t *testing.T) {
	store := Store{Dir: t.TempDir()}
	t.Setenv("HERDR_PANE_ID", "")
	if err := runAsk([]string{"--title", "x", "--option", "A", "--option", "B"}, store); err == nil {
		t.Fatal("ask outside herdr must fail")
	}
	t.Setenv("HERDR_PANE_ID", "w1:p2")
	for _, args := range [][]string{
		{"--title", "x", "--option", "A"},
		{"--title", "x", "--option", "A", "--option", "B", "--recommend", "C"},
		{"--option", "A", "--option", "B"},
	} {
		if err := runAsk(args, store); err == nil {
			t.Errorf("ask %v should fail", args)
		}
	}
}

func TestDeliverSendsAnswerAndMarksAnswered(t *testing.T) {
	store := Store{Dir: t.TempDir()}
	q := askOne(t, store, "--title", "Pick", "--option", "A", "--option", "B")
	argsFile := fakeHerdr(t, `{"result":{}}`, 0)

	if _, err := store.Deliver(q.ID, Answer{Choice: "B", Note: "ship it"}); err != nil {
		t.Fatal(err)
	}
	want := []string{"agent", "prompt", "w1:p2", "[inbox] Reply to \"Pick\": B\nship it"}
	if got := recordedArgs(t, argsFile); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("herdr args = %q, want %q", got, want)
	}
	stored, _ := store.Load(q.ID)
	if stored.Status != Answered || stored.Draft != nil {
		t.Fatalf("after delivery: %+v", stored)
	}
	if qs, _ := store.Pending(); len(qs) != 0 {
		t.Fatalf("answered question still pending")
	}
}

func TestNoteOnlyReply(t *testing.T) {
	store := Store{Dir: t.TempDir()}
	q := askOne(t, store, "--title", "Pick", "--option", "A", "--option", "B")
	argsFile := fakeHerdr(t, `{"result":{}}`, 0)

	if _, err := store.Deliver(q.ID, Answer{Note: "let's talk first"}); err != nil {
		t.Fatal(err)
	}
	want := "[inbox] Reply to \"Pick\": let's talk first"
	if got := recordedArgs(t, argsFile); got[len(got)-1] != want {
		t.Fatalf("prompt = %q, want %q", got[len(got)-1], want)
	}
}

func TestFailedDeliveryKeepsDraftForRetry(t *testing.T) {
	store := Store{Dir: t.TempDir()}
	q := askOne(t, store, "--title", "Why", "--free")
	fakeHerdr(t, `{"error":{"code":"agent_blocked","message":"blocked"}}`, 1)

	if _, err := store.Deliver(q.ID, Answer{Choice: "because"}); err == nil {
		t.Fatal("expected delivery error")
	}
	stored, _ := store.Load(q.ID)
	if stored.Status != Pending || !strings.Contains(stored.LastError, "agent_blocked") || stored.Draft == nil || stored.Draft.Choice != "because" {
		t.Fatalf("after failure: %+v", stored)
	}

	fakeHerdr(t, `{"result":{}}`, 0)
	if _, err := store.Deliver(q.ID, *stored.Draft); err != nil {
		t.Fatal(err)
	}
	if stored, _ = store.Load(q.ID); stored.Status != Answered || stored.LastError != "" {
		t.Fatalf("after retry: %+v", stored)
	}
}

func remind(t *testing.T, store Store, pane, prompt string) string {
	t.Helper()
	t.Setenv("HERDR_PANE_ID", pane)
	input, _ := json.Marshal(map[string]string{"prompt": prompt})
	var out strings.Builder
	if err := runRemind(bytes.NewReader(input), &out, store); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestAnswerInPaneIsRemindedThenResolved(t *testing.T) {
	store := Store{Dir: t.TempDir()}
	q := askOne(t, store, "--title", "Pick", "--option", "A", "--option", "B")

	if out := remind(t, store, "w1:p2", "go with B"); !strings.Contains(out, q.ID) {
		t.Fatalf("asking pane not reminded: %q", out)
	}
	if out := remind(t, store, "w9:p9", "go with B"); out != "" {
		t.Fatalf("another pane was reminded: %q", out)
	}
	if out := remind(t, store, "w1:p2", answerMessage(q, Answer{Choice: "B"})); out != "" {
		t.Fatalf("inbox's own reply triggered a reminder: %q", out)
	}

	if err := runResolve([]string{q.ID, "go with B"}, store); err != nil {
		t.Fatal(err)
	}
	if stored, _ := store.Load(q.ID); stored.Status != Answered || stored.Answer != "go with B" {
		t.Fatalf("after resolve: %+v", stored)
	}
	if out := remind(t, store, "w1:p2", "next"); out != "" {
		t.Fatalf("resolved question still reminded: %q", out)
	}
}
