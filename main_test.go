package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestArchive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	data := strings.Join([]string{
		`{"type":"event_msg","payload":{}}`,
		`{"type":"response_item","payload":{"type":"message","role":"developer","content":[{"text":"secret"}]}}`,
		`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Hello"}]}}`,
		`{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Hi there"}]}}`,
	}, "\n")
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := archive(path, &output); err != nil {
		t.Fatal(err)
	}
	want := "## You\n\nHello\n\n## Codex\n\nHi there\n\n"
	if output.String() != want {
		t.Fatalf("got %q, want %q", output.String(), want)
	}
}

func TestPickSession(t *testing.T) {
	sessions := []session{{Path: "new"}, {Path: "old"}}
	var output bytes.Buffer
	got, err := pickSession(strings.NewReader("2\n"), &output, sessions)
	if err != nil {
		t.Fatal(err)
	}
	if got.Path != "old" {
		t.Fatalf("got %q, want old", got.Path)
	}
}

func TestSessionTitleSkipsInjectedPrelude(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout-test.jsonl")
	data := strings.Join([]string{
		`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"text":"# AGENTS.md instructions for /project\n\n<INSTRUCTIONS>rules</INSTRUCTIONS>"}]}}`,
		`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"text":"<environment_context>details</environment_context>"}]}}`,
		`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"text":"Implement the feature I described"}]}}`,
	}, "\n")
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if got, want := sessionTitle(path), "Implement the feature I described"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestResolveSessionRejectsAmbiguousFragment(t *testing.T) {
	sessions := []session{{Path: "rollout-same-one.jsonl"}, {Path: "rollout-same-two.jsonl"}}
	if _, err := resolveSession(sessions, "same"); err == nil {
		t.Fatal("expected ambiguity error")
	}
}
