package agents

import (
	"context"
	"os/exec"

	"calin/internal/process"
)

func command(bin string, args []string, cwd string, env []string) *exec.Cmd {
	cmd := exec.Command(bin, args...)
	cmd.Dir = cwd
	cmd.Env = append(process.UserEnviron(), env...)
	return cmd
}

func reap(p *process.Process) {
	p.Kill()
	p.Close()
	_, _ = p.Wait(context.Background())
}

func watch(ctx context.Context, p *process.Process) func() {
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(done)
		p.Kill()
		p.Close()
	})
	return func() {
		if !stop() {
			<-done
		}
		reap(p)
	}
}
