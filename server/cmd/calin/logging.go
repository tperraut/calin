package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"math"
	"os"
	"runtime"
	"slices"
	"strings"
)

const (
	envLog     = "CALIN_LOG"
	defaultLog = "info"
	levelTrace = slog.LevelDebug - 4
	levelOff   = slog.Level(math.MaxInt32)
)

// initLogging logs to stderr; stdout carries only what a command answers.
func initLogging(out io.Writer) {
	requested, set := os.LookupEnv(envLog)
	if !set {
		requested = defaultLog
	}
	directives, err := parseFilter(requested)
	if err != nil {
		directives, _ = parseFilter(defaultLog)
	}
	lowest := slices.MinFunc(directives, func(a, b directive) int { return int(a.level) - int(b.level) }).level
	text := slog.NewTextHandler(out, &slog.HandlerOptions{Level: lowest})
	slog.SetDefault(slog.New(filtered{text, directives}))
	if err != nil {
		slog.Warn("ignoring "+envLog+"="+requested+"; using "+defaultLog, "err", err)
	}
}

type directive struct {
	target string
	level  slog.Level
}

var levels = map[string]slog.Level{
	"trace": levelTrace, "debug": slog.LevelDebug, "info": slog.LevelInfo, "warn": slog.LevelWarn,
	"error": slog.LevelError, "off": levelOff,
	"5": levelTrace, "4": slog.LevelDebug, "3": slog.LevelInfo, "2": slog.LevelWarn, "1": slog.LevelError, "0": levelOff,
}

// parseFilter reads the part of tracing's filter syntax that names levels and targets.
func parseFilter(filter string) ([]directive, error) {
	var out []directive
	for _, part := range strings.Split(filter, ",") {
		if part == "" {
			continue
		}
		target, name, scoped := strings.Cut(part, "=")
		level, known := levels[strings.ToLower(name)]
		if scoped && name == "" {
			level, known = levelTrace, true
		}
		if !scoped {
			if level, known = levels[strings.ToLower(part)]; known {
				target = ""
			} else {
				level, known = levelTrace, true
			}
		}
		if !known || scoped && target == "" || strings.ContainsAny(target, "[]{}\" ") {
			return nil, errors.New("invalid filter directive")
		}
		out = append(out, directive{target, level})
	}
	if len(out) == 0 {
		out = []directive{{"", slog.LevelError}}
	}
	return out, nil
}

type filtered struct {
	slog.Handler
	directives []directive
}

func (f filtered) Handle(ctx context.Context, r slog.Record) error {
	frame, _ := runtime.CallersFrames([]uintptr{r.PC}).Next()
	name := target(frame.Function)
	threshold, longest := levelOff, -1
	for _, d := range f.directives {
		if len(d.target) >= longest && strings.HasPrefix(name, d.target) {
			threshold, longest = d.level, len(d.target)
		}
	}
	if r.Level < threshold {
		return nil
	}
	return f.Handler.Handle(ctx, r)
}

func (f filtered) WithAttrs(attrs []slog.Attr) slog.Handler {
	return filtered{f.Handler.WithAttrs(attrs), f.directives}
}

func (f filtered) WithGroup(name string) slog.Handler {
	return filtered{f.Handler.WithGroup(name), f.directives}
}

// target names a function's package as the Rust crate and module it ports.
func target(function string) string {
	slash := strings.LastIndexByte(function, '/') + 1
	name, _, _ := strings.Cut(function[slash:], ".")
	pkg := function[:slash] + name
	if inner, ok := strings.CutPrefix(pkg, "calin/internal/"); ok {
		return "calin_" + strings.ReplaceAll(inner, "/", "::")
	}
	if pkg == "main" || pkg == "calin/cmd/calin" {
		return "calin"
	}
	return strings.ReplaceAll(pkg, "/", "::")
}
