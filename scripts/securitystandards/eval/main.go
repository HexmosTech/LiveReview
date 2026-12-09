// Command eval runs the security-standards golden set (internal/securitystandards/eval).
//
//	eval prompts -out DIR [-map M]   write one prompt file per case (feed to any model); -map uses opaque shuffled names
//	eval score   -replies FILE.json  grade {"case-id": "<raw model reply>", ...}; exit 1 below thresholds
//	eval run     [-model ID]         call the Anthropic Messages API (needs ANTHROPIC_API_KEY) and grade
//
// Cost: ~19 short requests per run.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/rand" // nosemgrep: math-random-used -- only shuffles eval case order
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/livereview/internal/securitystandards/eval"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: eval prompts|score|run [flags]")
		os.Exit(2)
	}
	cases, err := eval.Cases()
	check(err)
	sc := eval.DefaultStandards()
	fs := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	out := fs.String("out", "", "directory for prompt files (prompts)")
	replies := fs.String("replies", "", "JSON file of replies (score)")
	model := fs.String("model", "claude-haiku-4-5", "model id (run)")
	mapPath := fs.String("map", "", "opaque-id map file: prompts writes it, score reads it (hides case ids/names from the model)")
	jsonOut := fs.String("json", "", "also write the full report as JSON to this path")
	_ = fs.Parse(os.Args[2:])

	switch os.Args[1] {
	case "prompts":
		check(os.MkdirAll(*out, 0o755))
		idMap := map[string]string{} // opaque -> real id
		order := rand.New(rand.NewSource(time.Now().UnixNano())).Perm(len(cases))
		for n, i := range order {
			c := cases[i]
			name := c.ID
			if *mapPath != "" {
				name = fmt.Sprintf("review-%02d", n+1)
				idMap[name] = c.ID
			}
			check(os.WriteFile(filepath.Join(*out, name+".txt"), []byte(eval.BuildPrompt(c, sc)), 0o644))
		}
		if *mapPath != "" {
			b, _ := json.MarshalIndent(idMap, "", " ")
			check(os.WriteFile(*mapPath, b, 0o644))
		}
		fmt.Printf("wrote %d prompts to %s\n", len(cases), *out)
	case "score":
		raw, err := os.ReadFile(*replies)
		check(err)
		m := map[string]string{}
		check(json.Unmarshal(raw, &m))
		if *mapPath != "" {
			mb, err := os.ReadFile(*mapPath)
			check(err)
			idMap := map[string]string{}
			check(json.Unmarshal(mb, &idMap))
			re := map[string]string{}
			for opaque, real := range idMap {
				if r, ok := m[opaque]; ok {
					re[real] = r
				}
			}
			m = re
		}
		finish(eval.Score(cases, m), *jsonOut)
	case "run":
		key := os.Getenv("ANTHROPIC_API_KEY")
		if key == "" {
			fmt.Fprintln(os.Stderr, "ANTHROPIC_API_KEY not set")
			os.Exit(2)
		}
		m := map[string]string{}
		for _, c := range cases {
			r, err := ask(key, *model, eval.BuildPrompt(c, sc))
			if err != nil {
				fmt.Fprintf(os.Stderr, "%s: %v\n", c.ID, err)
				continue
			}
			m[c.ID] = r
		}
		finish(eval.Score(cases, m), *jsonOut)
	default:
		fmt.Fprintln(os.Stderr, "unknown command")
		os.Exit(2)
	}
}

func finish(r eval.Report, jsonPath string) {
	fmt.Print(r.Summary())
	if jsonPath != "" {
		b, _ := json.MarshalIndent(r, "", " ")
		check(os.WriteFile(jsonPath, b, 0o644))
	}
	if !r.Passed {
		os.Exit(1)
	}
}

func ask(key, model, prompt string) (string, error) {
	body, _ := json.Marshal(map[string]interface{}{
		"model": model, "max_tokens": 1024,
		"messages": []map[string]string{{"role": "user", "content": prompt}},
	})
	req, _ := http.NewRequest("POST", "https://api.anthropic.com/v1/messages", bytes.NewReader(body))
	req.Header.Set("x-api-key", key)
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("content-type", "application/json")
	resp, err := (&http.Client{Timeout: 90 * time.Second}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("status %d: %.200s", resp.StatusCode, raw)
	}
	var r struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &r); err != nil || len(r.Content) == 0 {
		return "", fmt.Errorf("bad response")
	}
	return r.Content[0].Text, nil
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
