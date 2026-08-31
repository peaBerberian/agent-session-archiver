package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const defaultOutput = "codex-session.md"

type session struct {
	Path    string
	ModTime time.Time
	Title   string
}

type record struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

type message struct {
	Type    string `json:"type"`
	Role    string `json:"role"`
	Content []struct {
		Text string `json:"text"`
	} `json:"content"`
}

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("find home directory: %w", err)
	}

	flags := flag.NewFlagSet("agent-session-archiver", flag.ContinueOnError)
	flags.SetOutput(stderr)
	sessionsDir := flags.String("sessions-dir", filepath.Join(home, ".codex", "sessions"), "Codex sessions directory")
	output := flags.String("output", defaultOutput, "output Markdown file (use - for stdout)")
	selected := flags.String("session", "", "session path or unambiguous ID/name fragment (skips picker)")
	list := flags.Bool("list", false, "list sessions without archiving")
	limit := flags.Int("limit", 20, "maximum sessions shown in picker/list (0 means all)")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "Usage: agent-session-archiver [options]")
		fmt.Fprintln(flags.Output(), "\nInteractively select a Codex session and archive its conversation as Markdown.")
		fmt.Fprintln(flags.Output(), "\nOptions:")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(flags.Args(), " "))
	}
	if *limit < 0 {
		return errors.New("limit cannot be negative")
	}

	sessions, err := discoverSessions(*sessionsDir)
	if err != nil {
		return err
	}
	if len(sessions) == 0 {
		return fmt.Errorf("no Codex sessions found under %s", *sessionsDir)
	}
	displayed := sessions
	if *limit > 0 && len(displayed) > *limit {
		displayed = displayed[:*limit]
	}
	if *list {
		printSessions(stdout, displayed)
		return nil
	}

	var chosen session
	if *selected != "" {
		chosen, err = resolveSession(sessions, *selected)
	} else {
		// Keep stdout clean when Markdown is requested with --output -.
		chosen, err = pickSession(stdin, stderr, displayed)
	}
	if err != nil {
		return err
	}

	var destination io.Writer
	var file *os.File
	if *output == "-" {
		destination = stdout
	} else {
		file, err = os.Create(*output)
		if err != nil {
			return fmt.Errorf("create %s: %w", *output, err)
		}
		destination = file
		defer file.Close()
	}
	if err := archive(chosen.Path, destination); err != nil {
		return err
	}
	if file != nil {
		if err := file.Close(); err != nil {
			return fmt.Errorf("close %s: %w", *output, err)
		}
		file = nil
		fmt.Fprintf(stdout, "Archived %s to %s\n", filepath.Base(chosen.Path), *output)
	}
	return nil
}

func discoverSessions(root string) ([]session, error) {
	var sessions []session
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), "rollout-") || filepath.Ext(entry.Name()) != ".jsonl" {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		sessions = append(sessions, session{Path: path, ModTime: info.ModTime(), Title: sessionTitle(path)})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scan sessions directory: %w", err)
	}
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].ModTime.After(sessions[j].ModTime) })
	return sessions, nil
}

func sessionTitle(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return "(untitled)"
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	setScannerBuffer(scanner)
	for scanner.Scan() {
		msg, ok := decodeMessage(scanner.Bytes())
		if !ok || msg.Role != "user" {
			continue
		}
		text := messageText(msg)
		if text == "" || isSessionPrelude(text) {
			continue
		}
		text = strings.Join(strings.Fields(text), " ")
		const max = 72
		if len([]rune(text)) > max {
			text = string([]rune(text)[:max-1]) + "…"
		}
		return text
	}
	return "(untitled)"
}

// isSessionPrelude identifies context that Codex records as a user message even
// though it was injected before the user's actual prompt.
func isSessionPrelude(text string) bool {
	text = strings.TrimSpace(text)
	return strings.HasPrefix(text, "<environment_context>") ||
		strings.HasPrefix(text, "# AGENTS.md instructions for ")
}

func printSessions(w io.Writer, sessions []session) {
	for i, item := range sessions {
		fmt.Fprintf(w, "%2d  %s  %s\n", i+1, item.ModTime.Local().Format("2006-01-02 15:04"), item.Title)
	}
}

func pickSession(r io.Reader, w io.Writer, sessions []session) (session, error) {
	printSessions(w, sessions)
	fmt.Fprintf(w, "\nSelect a session [1-%d]: ", len(sessions))
	line, err := bufio.NewReader(r).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return session{}, fmt.Errorf("read selection: %w", err)
	}
	n, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || n < 1 || n > len(sessions) {
		return session{}, fmt.Errorf("invalid selection %q", strings.TrimSpace(line))
	}
	return sessions[n-1], nil
}

func resolveSession(sessions []session, query string) (session, error) {
	if info, err := os.Stat(query); err == nil && !info.IsDir() {
		absolute, err := filepath.Abs(query)
		if err != nil {
			return session{}, err
		}
		return session{Path: absolute, ModTime: info.ModTime()}, nil
	}
	var matches []session
	for _, item := range sessions {
		if strings.Contains(filepath.Base(item.Path), query) {
			matches = append(matches, item)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) == 0 {
		return session{}, fmt.Errorf("no session matches %q", query)
	}
	return session{}, fmt.Errorf("session %q is ambiguous (%d matches)", query, len(matches))
}

func archive(path string, w io.Writer) error {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open session: %w", err)
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	setScannerBuffer(scanner)
	writer := bufio.NewWriter(w)
	for scanner.Scan() {
		msg, ok := decodeMessage(scanner.Bytes())
		if !ok || (msg.Role != "user" && msg.Role != "assistant") {
			continue
		}
		text := messageText(msg)
		if text == "" {
			continue
		}
		heading := "Codex"
		if msg.Role == "user" {
			heading = "You"
		}
		if _, err := fmt.Fprintf(writer, "## %s\n\n%s\n\n", heading, text); err != nil {
			return fmt.Errorf("write archive: %w", err)
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read session: %w", err)
	}
	if err := writer.Flush(); err != nil {
		return fmt.Errorf("write archive: %w", err)
	}
	return nil
}

func decodeMessage(line []byte) (message, bool) {
	var rec record
	if json.Unmarshal(line, &rec) != nil || rec.Type != "response_item" {
		return message{}, false
	}
	var msg message
	if json.Unmarshal(rec.Payload, &msg) != nil || msg.Type != "message" {
		return message{}, false
	}
	return msg, true
}

func messageText(msg message) string {
	parts := make([]string, 0, len(msg.Content))
	for _, part := range msg.Content {
		if part.Text != "" {
			parts = append(parts, part.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func setScannerBuffer(scanner *bufio.Scanner) {
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
}
