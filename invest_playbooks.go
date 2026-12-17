package main

import (
	"embed"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Playbooks are the written instructions for each kind of research task:
// where to look, what each figure means, the pitfalls, the output and what
// counts as done. They live in playbooks/*.md, are embedded in the binary
// and reach agents three ways: inside a task's brief, as MCP resources
// (kosh://playbooks/<kind>) and through the get_playbook tool. A submission
// records the playbook's version, so Kosh knows what to recheck when one
// improves.

//go:embed playbooks/*.md
var playbookFiles embed.FS

type playbook struct {
	Kind    string `json:"kind"`
	Version int    `json:"version"`
	Title   string `json:"title"`
	Text    string `json:"text"`
}

// tag is how a submission records the playbook it followed.
func (p playbook) tag() string { return fmt.Sprintf("%s@%d", p.Kind, p.Version) }

func (p playbook) uri() string { return "kosh://playbooks/" + p.Kind }

var playbooks = loadPlaybooks()

func loadPlaybooks() map[string]playbook {
	out := map[string]playbook{}
	entries, err := playbookFiles.ReadDir("playbooks")
	if err != nil {
		panic(err)
	}
	for _, e := range entries {
		raw, err := playbookFiles.ReadFile("playbooks/" + e.Name())
		if err != nil {
			panic(err)
		}
		p, err := parsePlaybook(string(raw))
		if err != nil {
			panic(fmt.Sprintf("playbooks/%s: %v", e.Name(), err))
		}
		if p.Kind+".md" != e.Name() {
			panic(fmt.Sprintf("playbooks/%s says it is for %q", e.Name(), p.Kind))
		}
		out[p.Kind] = p
	}
	return out
}

// parsePlaybook reads the front matter (kind, version, title) and the text.
func parsePlaybook(s string) (playbook, error) {
	var p playbook
	rest, ok := strings.CutPrefix(s, "---\n")
	if !ok {
		return p, fmt.Errorf("no front matter")
	}
	head, body, ok := strings.Cut(rest, "\n---\n")
	if !ok {
		return p, fmt.Errorf("front matter isn't closed")
	}
	for line := range strings.SplitSeq(head, "\n") {
		k, v, _ := strings.Cut(line, ":")
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "kind":
			p.Kind = v
		case "title":
			p.Title = v
		case "version":
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				return p, fmt.Errorf("version must be a whole number")
			}
			p.Version = n
		}
	}
	p.Text = strings.TrimSpace(body)
	if p.Kind == "" || p.Title == "" || p.Version == 0 || p.Text == "" {
		return p, fmt.Errorf("kind, version, title and text are all needed")
	}
	return p, nil
}

func playbookKinds() []string {
	kinds := make([]string, 0, len(playbooks))
	for k := range playbooks {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	return kinds
}
