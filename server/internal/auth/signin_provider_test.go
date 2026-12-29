package auth

import (
	"bufio"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheProviderCommandSignsInWhoItIsTold(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "signin-provider")
	out, err := exec.Command("go", "build", "-o", binary, "../../tools/signin-provider").CombinedOutput()
	check(t, err == nil, string(out))
	command := exec.Command(binary, "0", clientID, "alice@example.com")
	stdout, err := command.StdoutPipe()
	noErr(t, err)
	noErr(t, command.Start())
	t.Cleanup(func() { _ = command.Process.Kill(); _ = command.Wait() })
	issuer, err := bufio.NewReader(stdout).ReadString('\n')
	noErr(t, err)
	issuer = strings.TrimSpace(issuer)
	check(t, strings.HasPrefix(issuer, "http://127.0.0.1:"), issuer)

	mode, err := env{
		EnvPublicURL: "http://localhost:4680", EnvIssuer: issuer, EnvClientID: clientID, EnvAllowedUsers: "alice@example.com",
	}.read(true)
	noErr(t, err)
	client := NewOIDCClient(*mode.Public, SystemClock{}, Cookies{})
	login, err := client.BeginLogin(t.Context(), local, "/tasks/1")
	noErr(t, err)
	browser := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	answer, err := browser.Get(login.AuthorizationURL())
	noErr(t, err)
	noErr(t, answer.Body.Close())
	equal(t, answer.StatusCode, 302)
	back, err := url.Parse(answer.Header.Get("Location"))
	noErr(t, err)
	equal(t, back.Scheme+"://"+back.Host+back.Path, "http://localhost:4680/auth/callback")
	result, err := client.FinishLogin(t.Context(), local, client.cookies.Pending([]string{login.SetCookie()}), ParseCallback(back.RawQuery))
	noErr(t, err)
	equal(t, result.Identity, alice)
	equal(t, result.Next, "/tasks/1")
}
