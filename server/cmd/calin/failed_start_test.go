package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/core/manager"
	"calin/internal/core/store"
	"calin/internal/proto"
)

func leaveRunningSession(t *testing.T, data string) string {
	t.Helper()
	s, err := store.Open(core.NewHome(data))
	must(t, err)
	c := manager.DefaultConfig()
	c.GHBin, c.HomePullPoll = "/nonexistent/calin/gh", 0
	delay := time.Hour
	registry := agents.NewRegistry(t.Context(), agents.RegistryConfig{DryRun: true, Mock: agents.MockRunner{Delay: &delay}})
	m, err := manager.Start(context.Background(), s, registry, c)
	must(t, err)
	created, err := m.CreateSession(t.Context(), proto.CreateSessionRequest{Prompt: "hello", PermissionMode: new(proto.PermissionModeAutonomous)})
	must(t, err)
	time.Sleep(500 * time.Millisecond)
	m.Shutdown()
	must(t, s.Close())
	return created.Session.ID
}

func TestAPublicStartThatFailsLeavesTheSessionsAlone(t *testing.T) {
	data := t.TempDir()
	id := leaveRunningSession(t, data)
	logPath := core.NewHome(data).LogPath(id)
	before, err := os.ReadFile(logPath)
	must(t, err)
	must(t, os.WriteFile(filepath.Join(data, "push-vapid-key.json"), []byte("not a key"), 0o600))
	got := binary(t, t.TempDir(), []string{"CALIN_DRY_RUN=1", "CALIN_PUBLIC_URL=http://localhost:4680", "CALIN_OIDC_ISSUER=http://127.0.0.1:9",
		"CALIN_OIDC_CLIENT_ID=calin-dev", "CALIN_ALLOWED_USERS=alice@example.com", envUnsafeHTTP + "=1"},
		"serve", "--bind", unusedPort, "--home", data)
	if got.code == 0 {
		t.Fatal("the server started with a corrupt push key")
	}
	after, err := os.ReadFile(logPath)
	must(t, err)
	if len(after) != len(before) {
		t.Errorf("a start that failed on the push key wrote to the session log: %s", after[len(before):])
	}
}
