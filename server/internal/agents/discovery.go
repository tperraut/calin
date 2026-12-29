package agents

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"calin/internal/process"
	"calin/internal/proto"
	"calin/internal/text"
)

const (
	statusLimit = 5 * time.Second
	listLimit   = 20 * time.Second
	limitsLimit = 15 * time.Second
	maxModels   = 200
	noWindow    = "the CLI's answer holds no plan limit window"
)

func statusOf(ctx context.Context, bin string, args ...string) (*bool, string) {
	ctx, cancel := context.WithTimeout(ctx, statusLimit)
	defer cancel()
	p, err := process.StartSingle(command(bin, args, "", nil), process.Stdout)
	if err != nil {
		return nil, ""
	}
	defer p.Close()
	var out bytes.Buffer
	reader := process.NewDrain(p.Stdout, func(b []byte) bool { out.Write(b); return true })
	status, err := p.Wait(ctx)
	if !reader.Wait(ctx) {
		reader.Wait(context.Background())
		return nil, ""
	}
	if err != nil {
		return nil, ""
	}
	return new(status.Success()), text.Lossy(out.Bytes())
}

type probe struct {
	bin     string
	args    []string
	opening obj
	answer  func(obj) ([]obj, bool, error)
}

func (p probe) run(parent context.Context, limit time.Duration) error {
	dir, err := os.MkdirTemp("", "calin-probe-*")
	if err != nil {
		return fmt.Errorf("no directory to probe in: %s", text.OSError(err))
	}
	defer os.RemoveAll(dir)
	child, err := process.Start(command(p.bin, p.args, dir, nil), process.Stdin|process.Stdout)
	if err != nil {
		return fmt.Errorf("%s: %s", p.bin, text.OSError(err))
	}
	ctx, cancel := context.WithTimeout(parent, limit)
	defer cancel()
	defer watch(ctx, child)()
	err = p.talk(child)
	if ctx.Err() != nil {
		return errors.New("the CLI did not answer in time")
	}
	return err
}

func (p probe) talk(child *process.Process) error {
	reader := bufio.NewReader(child.Stdout)
	pending := []obj{p.opening}
	for {
		for _, m := range pending {
			if _, err := child.Stdin.Write(append(raw(m), '\n')); err != nil {
				return fmt.Errorf("could not write to the CLI: %s", text.OSError(err))
			}
		}
		pending = nil
		line, err := reader.ReadString('\n')
		if err != nil && err != io.EOF {
			return err
		}
		if len(line) == 0 {
			return errors.New("the CLI exited without answering")
		}
		if !utf8.ValidString(line) {
			return errors.New("stream did not contain valid UTF-8")
		}
		if m := object(parse(line)); m != nil {
			var done bool
			pending, done, err = p.answer(m)
			if done || err != nil {
				return err
			}
		}
	}
}

func (r ClaudeRunner) probe(ctx context.Context, limits bool) (obj, error) {
	id, method, fallback, limit := "calin-list-models", "list_models", "the CLI cannot list its models", listLimit
	if limits {
		id, method, fallback, limit = "calin-usage", "get_usage", "the CLI cannot report its limits", limitsLimit
	}
	var answer obj
	p := probe{bin: r.Binary(), args: []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--safe-mode", "--no-session-persistence"}, opening: control(id, method), answer: func(m obj) ([]obj, bool, error) {
		resp := m.child("response")
		if m["type"] != "control_response" || resp["request_id"] != id {
			return nil, false, nil
		}
		if resp["subtype"] != "success" {
			return nil, true, errors.New(textOr(resp["error"], fallback))
		}
		answer = resp.child("response")
		return nil, true, nil
	}}
	err := p.run(ctx, limit)
	return answer, err
}

func (r ClaudeRunner) Discover(ctx context.Context) Discovery {
	_, status := statusOf(ctx, r.Binary(), "auth", "status")
	var d Discovery
	if b, ok := object(parse(status))["loggedIn"].(bool); ok {
		d.SignedIn = &b
	}
	response, err := r.probe(ctx, false)
	d.Models, d.Err = claudeModels(array(response["models"])), err
	return d
}

func (r ClaudeRunner) LimitsNow(ctx context.Context) (Limits, error) {
	response, err := r.probe(ctx, true)
	if err != nil {
		return nil, err
	}
	return usageWindows(response)
}

func usageWindows(response obj) (Limits, error) {
	if response["rate_limits_available"] == false {
		return nil, errors.New("the CLI has no plan limits to report (signed out, or on an API key)")
	}
	limits := response.child("rate_limits")
	var windows Limits
	for _, name := range slices.Sorted(maps.Keys(limits)) {
		if !strings.HasPrefix(name, "five_hour") && !strings.HasPrefix(name, "seven_day") {
			continue
		}
		m := limits.child(name)
		locked := m["locked_reason"] != nil && m["locked_reason"] != false && strings.TrimSpace(textOr(m["locked_reason"], "set")) != ""
		used, ok := number(m["utilization_precise"])
		if !ok {
			used, ok = number(m["utilization"])
		}
		if !ok {
			if !locked {
				continue
			}
			used = 100
		}
		w := proto.LimitWindow{Name: name, Used: min(1, max(0, used/100)), Refused: locked || used >= 100}
		w.ResetsAt = resetTime(m.str("resets_at"))
		windows = append(windows, w)
	}
	if len(windows) == 0 {
		return nil, errors.New(noWindow)
	}
	return windows, nil
}

func claudeModels(rows []any) []proto.ModelInfo {
	var choices, pins []obj
	var target string
	found := false
	for _, v := range rows {
		row := object(v)
		id := firstText(row, "value")
		if id == "" {
			continue
		}
		resolved := firstText(row, "resolvedModel")
		if resolved != "" && resolved != "default" {
			pins = append(pins, row)
		}
		if id != "default" {
			choices = append(choices, row)
		} else if !found {
			target = resolved
			found = true
		}
	}
	for _, row := range choices {
		if target != "" && target != "default" && row["resolvedModel"] == target {
			target = row.str("value")
			break
		}
	}
	var models []proto.ModelInfo
	seen := map[string]bool{}
	for i, row := range append(choices, pins...) {
		id := row.str("value")
		if i >= len(choices) {
			id = row.str("resolvedModel")
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		label := id
		if id == row.str("value") {
			label = textOr(row["displayName"], id)
		}
		models = append(models, proto.ModelInfo{ID: id, Label: label, Description: row.str("description"), Default: id == target})
		if len(models) == maxModels {
			break
		}
	}
	return models
}

func resetTime(date string) *int64 {
	if len(date) > 10 && date[10] == ' ' {
		date = date[:10] + "T" + date[11:]
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05-0700"} {
		if t, err := time.Parse(layout, date); err == nil {
			return new(t.UnixMilli())
		}
	}
	return nil
}
