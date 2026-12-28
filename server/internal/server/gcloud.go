package server

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"calin/internal/process"
	"calin/internal/proto"
	"calin/internal/secret"
	"calin/internal/text"
)

const googleURL = "https://accounts.google.com/"

type gcloud struct {
	bin     string
	mu      sync.Mutex
	pending sync.WaitGroup
	at      time.Time
	probe   proto.GcloudStatus
	login   *cloudLogin
}

type cloudLogin struct {
	state  proto.GcloudLogin
	codes  chan secret.Secret
	cancel context.CancelFunc
}

func (g *gcloud) command(args ...string) *exec.Cmd {
	cmd := exec.Command(g.bin, args...)
	cmd.Env = process.UserEnviron()
	return cmd
}

func (g *gcloud) succeeds(ctx context.Context, args ...string) bool {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	p, err := process.Start(g.command(args...), 0)
	if err != nil {
		return false
	}
	status, err := p.Wait(ctx)
	return err == nil && status.Success()
}

func (g *gcloud) account(ctx context.Context) *string {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	result, err := process.Run(ctx, g.command("auth", "list", "--filter=status:ACTIVE", "--format=value(account)"), process.Options{})
	if err == nil && result.Status.Success() {
		for line := range strings.Lines(text.Lossy(result.Stdout)) {
			if name := strings.TrimSpace(line); name != "" {
				return &name
			}
		}
	}
	return nil
}

func (g *gcloud) status(ctx context.Context) proto.GcloudStatus {
	g.mu.Lock()
	if time.Since(g.at) >= time.Minute {
		g.mu.Unlock()
		probe := proto.GcloudStatus{Installed: g.succeeds(ctx, "--version")}
		if probe.Installed {
			probe.Account = g.account(ctx)
			probe.SignedIn = probe.Account != nil && g.succeeds(ctx, "auth", "print-access-token")
		}
		g.mu.Lock()
		if ctx.Err() == nil {
			g.probe, g.at = probe, time.Now()
		}
	}
	defer g.mu.Unlock()
	state := g.probe
	if g.login != nil {
		state.Login = new(g.login.state)
	}
	return state
}

func (g *gcloud) start(remote bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.login != nil && g.login.state.State == proto.GcloudLoginStateWaiting {
		return nil
	}
	cmd := g.command("auth", "login")
	if remote {
		cmd.Args = append(cmd.Args, "--no-launch-browser")
	}
	p, err := process.Start(cmd, process.Stdin|process.Stdout|process.Stderr)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	login := &cloudLogin{state: proto.GcloudLogin{State: proto.GcloudLoginStateWaiting, NeedsCode: remote}, cancel: cancel}
	if remote {
		login.codes = make(chan secret.Secret, 1)
	}
	g.login = login
	g.pending.Go(func() { defer cancel(); g.watch(ctx, p, login) })
	return nil
}

func (g *gcloud) cancel() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.login != nil && g.login.cancel != nil {
		g.login.cancel()
	}
	g.login = nil
	g.at = time.Time{}
}

func (g *gcloud) send(code string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.login != nil {
		select {
		case g.login.codes <- secret.New(code):
			return true
		default:
		}
	}
	return false
}

func (g *gcloud) lines(login *cloudLogin, file *os.File, problem *string) {
	reader := bufio.NewReader(file)
	for {
		line, err := reader.ReadString('\n')
		if !utf8.ValidString(line) {
			return
		}
		line = strings.TrimSpace(line)
		if problem != nil && line != "" && !strings.Contains(line, googleURL) {
			chars := []rune(line)
			*problem = string(chars[:min(300, len(chars))])
		}
		for word := range strings.FieldsSeq(line) {
			if strings.HasPrefix(word, googleURL) {
				g.mu.Lock()
				if login.state.URL == nil {
					login.state.URL = &word
				}
				g.mu.Unlock()
				break
			}
		}
		if err != nil {
			return
		}
	}
}

func (g *gcloud) watch(ctx context.Context, p *process.Process, login *cloudLogin) {
	var problem string
	var pipes sync.WaitGroup
	pipes.Go(func() { g.lines(login, p.Stdout, nil) })
	pipes.Go(func() { g.lines(login, p.Stderr, &problem) })
	pipes.Go(func() {
		for {
			select {
			case <-p.Exited():
				return
			case code := <-login.codes:
				_, _ = p.Stdin.WriteString(code.Reveal() + "\n")
			}
		}
	})
	status, err := p.Wait(ctx)
	timer := time.AfterFunc(time.Second, p.Close)
	pipes.Wait()
	timer.Stop()
	p.Close()
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.login != login {
		return
	}
	g.at = time.Time{}
	g.login = nil
	if err == nil && status.Success() {
		return
	}
	if err == context.DeadlineExceeded {
		problem = "The sign-in was not completed in 5 minutes."
	}
	if problem == "" {
		problem = "gcloud stopped without a message."
	}
	g.login = &cloudLogin{state: proto.GcloudLogin{State: proto.GcloudLoginStateFailed, Problem: &problem}}
}

func (r *request) gcloudStatus() response {
	status := r.app.cloud.status(r.Context())
	return jsonResponse(200, &status)
}

func (r *request) gcloudLogin() response {
	body, bad := readJSON[proto.StartGcloudLoginRequest](r.Request)
	if bad.code != 0 {
		return bad
	}
	g := &r.app.cloud
	if !g.status(r.Context()).Installed {
		return failure(409, "gcloud is not installed on this machine")
	}
	if err := g.start(body.Remote); err != nil {
		return failure(409, "gcloud could not be started")
	}
	return r.gcloudStatus()
}

func (r *request) gcloudCode() response {
	body, bad := readJSON[proto.GcloudLoginCodeRequest](r.Request)
	if bad.code != 0 {
		return bad
	}
	code := strings.TrimSpace(body.Code)
	if code == "" || utf8.RuneCountInString(code) > 512 || strings.ContainsFunc(code, unicode.IsControl) || strings.ContainsFunc(code, unicode.IsSpace) {
		return failure(400, "the code must be one word of at most 512 characters")
	}
	if !r.app.cloud.send(code) {
		return failure(409, "no sign-in is waiting for a code")
	}
	return r.gcloudStatus()
}

func (r *request) gcloudCancel() response {
	r.app.cloud.cancel()
	return r.gcloudStatus()
}
