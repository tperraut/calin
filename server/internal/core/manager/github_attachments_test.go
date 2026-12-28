package manager

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"calin/internal/core"
)

type workGH struct {
	t   *testing.T
	dir string
}

func newWorkGH(t *testing.T) workGH {
	gh := workGH{t, t.TempDir()}
	script, err := os.ReadFile("testdata/work-gh")
	check(t, err)
	check(t, os.WriteFile(filepath.Join(gh.dir, "gh"), script, 0755))
	return gh
}

func (gh workGH) config(c *Config)       { c.GHBin = filepath.Join(gh.dir, "gh") }
func (gh workGH) start() *fixture        { return start(gh.t, gh.t.TempDir(), options{config: gh.config}) }
func (gh workGH) set(name, value string) { writeFile(gh.t, gh.dir, name, value) }
func (gh workGH) clear(name string)      { check(gh.t, os.Remove(filepath.Join(gh.dir, name))) }
func (gh workGH) calls(prefix string) []string {
	data, err := os.ReadFile(filepath.Join(gh.dir, "log"))
	if os.IsNotExist(err) {
		return nil
	}
	check(gh.t, err)
	var got []string
	for line := range strings.SplitSeq(string(data), "\n") {
		if _, args, ok := strings.Cut(line, "|"); ok && strings.HasPrefix(args, prefix) {
			got = append(got, line)
		}
	}
	return got
}

func TestGitHubStatus(t *testing.T) {
	gh := newWorkGH(t)
	gh.set("unsigned", "")
	f := gh.start()
	equal(t, strings.Contains(f.m.GitHubProblem(f.ctx), "not signed in"), true)
	gh.clear("unsigned")
	equal(t, strings.Contains(f.m.GitHubProblem(f.ctx), "not signed in"), true)
	equal(t, f.m.githubProblem(f.ctx, true), "")
	equal(t, f.m.githubProblem(f.ctx, true), "")
	equal(t, len(gh.calls("auth status")), 2)
}

const attachmentUUID = "ab12cdef-1234-4321-9012-abcdef123456"
const responseOK = "HTTP/2.0 200 OK\r\nContent-Type: image/png\r\n\r\n"

type waitingContext struct {
	context.Context
	waiting chan struct{}
}

func (c waitingContext) Done() <-chan struct{} {
	select {
	case c.waiting <- struct{}{}:
	default:
	}
	return c.Context.Done()
}

func TestSharedGitHubDownload(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.start()
	png := "\x89PNG\r\n\x1a\n\x00\xff\r\n\r\n"
	gh.set("attachment", responseOK+png)
	gh.set("wait", "")
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	first := async(func() error { _, _, err := f.m.GitHubAttachment(ctx, attachmentUUID); return err })
	eventually(t, "download", func() bool { return len(gh.calls("api --include")) == 1 })
	wait := waitingContext{f.ctx, make(chan struct{}, 1)}
	var kind string
	var data []byte
	second := async(func() error {
		var err error
		kind, data, err = f.m.GitHubAttachment(wait, strings.ToUpper(attachmentUUID))
		return err
	})
	<-wait.waiting
	cancel()
	equal(t, finish(t, first), context.Canceled)
	gh.clear("wait")
	check(t, finish(t, second))
	equal(t, kind, "image/png")
	equal(t, string(data), png)
	calls := gh.calls("api --include")
	equal(t, len(calls), 1)
	equal(t, strings.HasSuffix(calls[0], "|api --include https://github.com/user-attachments/assets/"+attachmentUUID), true)
}

func TestSeparateAttachmentSlots(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.start()
	for range cap(f.m.githubSlots) {
		f.m.githubSlots <- struct{}{}
	}
	defer func() {
		for range cap(f.m.githubSlots) {
			<-f.m.githubSlots
		}
	}()
	ctx, cancel := context.WithTimeout(f.ctx, 2*time.Second)
	defer cancel()
	gh.set("attachment", responseOK+"<svg/>")
	_, _, err := f.m.GitHubAttachment(ctx, attachmentUUID)
	check(t, err)
}

func TestGitHubImageTypes(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.start()
	for bytes, kind := range map[string]string{
		`<?xml version="1.0"?>
<svg xmlns="http://www.w3.org/2000/svg"><style>@font-face{src:url(data:font/woff2;base64,AA==)}</style></svg>`: "image/svg+xml",
		"<svg/>": "image/svg+xml", "<!--diagram-->\n<!DOCTYPE svg>\n<svg/>": "image/svg+xml", "<!DOCTYPE svg>\n<!--diagram--><svg/>": "image/svg+xml",
		"GIF89a...": "image/gif", "\xff\xd8\xff\x00": "image/jpeg", "RIFF\x00\x00\x00\x00WEBP": "image/webp",
	} {
		gh.set("attachment", "HTTP/2.0 200 OK\r\nContent-Type: "+kind+"; charset=utf-8\r\n\r\n"+bytes)
		actual, data, err := f.m.GitHubAttachment(f.ctx, attachmentUUID)
		check(t, err)
		equal(t, actual, kind)
		equal(t, string(data), bytes)
	}
}

func TestRejectGitHubImage(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.start()
	_, _, err := f.m.GitHubAttachment(f.ctx, "bad")
	refused(t, err, core.Invalid, "expected a GitHub attachment UUID")
	for _, bad := range []string{"HTTP/2.0 302 Found\r\nLocation: https://secret.invalid\r\n\r\nGIF89a", responseOK + "<html><svg></svg></html>", responseOK + "<svgx/>", responseOK + "<!DOCTYPE svg [ ]><svg/>", responseOK + "<!DOCTYPE svgx><svg/>", responseOK + "%PDF-1.0", "GIF89a"} {
		gh.set("attachment", bad)
		_, _, err := f.m.GitHubAttachment(f.ctx, attachmentUUID)
		refused(t, err, core.Missing, "GitHub image unavailable")
	}
	gh.set("limit", "signed URL https://secret.invalid")
	_, _, err = f.m.GitHubAttachment(f.ctx, attachmentUUID)
	refused(t, err, core.Missing, "GitHub image unavailable")
}
