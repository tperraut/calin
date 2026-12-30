package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"calin/internal/install"
	"calin/internal/outbound"
)

const (
	repository = "tperraut/calin"

	maxReleaseBytes = 4 << 20
	maxBinaryBytes  = 512 << 20
	checkTimeout    = 15 * time.Second
	downloadTimeout = 5 * time.Minute
)

// EnvDevURL names a stand-in for GitHub: its API and its downloads.
const EnvDevURL = "CALIN_UNSAFE_DEV_UPDATE_URL"

// ParseDevURL reads the value of [EnvDevURL], which may only be plain http on loopback.
func ParseDevURL(raw string) (string, error) {
	origin, rest, err := outbound.SplitURL(raw)
	if err != nil || rest != "/" || origin.Scheme != "http" || outbound.CheckScheme(origin, true) != nil {
		return "", errors.New(EnvDevURL + " must be http on localhost or 127.0.0.1 with an explicit port, and no path")
	}
	return origin.String(), nil
}

// source is where releases come from.
type source struct {
	api, site string
	standIn   bool
}

func sourceAt(devURL string) source {
	if devURL != "" {
		return source{devURL, devURL, true}
	}
	return source{api: "https://api.github.com", site: "https://github.com"}
}

// offer is a release this server could run.
type offer struct {
	version, notes, page string
	binary               install.Download
	size                 int64
}

// https://docs.github.com/en/rest/releases/releases#get-the-latest-release
type githubRelease struct {
	TagName    string        `json:"tag_name"`
	HTMLURL    string        `json:"html_url"`
	Body       string        `json:"body"`
	Draft      bool          `json:"draft"`
	Prerelease bool          `json:"prerelease"`
	Assets     []githubAsset `json:"assets"`
}

type githubAsset struct {
	Name   string `json:"name"`
	URL    string `json:"browser_download_url"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"`
}

func (s source) request(ctx context.Context, url string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err == nil {
		req.Header.Set("User-Agent", "calin")
	}
	return req, err
}

// latest is the release to offer to a server that runs current; nil when there is none.
func (s source) latest(ctx context.Context, current version) (*offer, error) {
	req, err := s.request(ctx, s.api+"/repos/"+repository+"/releases/latest")
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	client := outbound.New(outbound.Config{Timeout: checkTimeout, MaxBytes: maxReleaseBytes, LoopbackHTTP: s.standIn})
	answer, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("GitHub cannot be reached: %w", err)
	}
	if answer.Status != http.StatusOK {
		return nil, fmt.Errorf("GitHub answered HTTP %d", answer.Status)
	}
	return s.offered(answer.Body, current)
}

func (s source) offered(data []byte, current version) (*offer, error) {
	var release githubRelease
	if err := json.Unmarshal(data, &release); err != nil {
		return nil, errors.New("GitHub's answer is not a release")
	}
	name, tagged := strings.CutPrefix(release.TagName, "v")
	found, ok := parseVersion(name)
	if !tagged || !ok || release.Draft || release.Prerelease || !found.newerThan(current) {
		return nil, nil
	}
	at := slices.IndexFunc(release.Assets, func(a githubAsset) bool { return a.Name == "calin-"+runtime.GOOS+"-"+runtime.GOARCH })
	if at < 0 {
		return nil, nil
	}
	asset := release.Assets[at]
	digest, ok := asset.sha256()
	switch {
	case !ok:
		return nil, nil
	case asset.Size <= 0 || asset.Size > maxBinaryBytes:
		return nil, fmt.Errorf("version %s has a binary of %d bytes", name, asset.Size)
	case !s.serves(asset.URL) || !s.serves(release.HTMLURL):
		return nil, fmt.Errorf("version %s names an address that is not GitHub's", name)
	}
	return &offer{version: name, notes: release.Body, page: release.HTMLURL, size: asset.Size,
		binary: install.Download{URL: asset.URL, SHA256: digest}}, nil
}

func (a githubAsset) sha256() (digest string, ok bool) {
	digest, ok = strings.CutPrefix(a.Digest, "sha256:")
	raw, err := hex.DecodeString(digest)
	return strings.ToLower(digest), ok && err == nil && len(raw) == sha256.Size
}

func (s source) serves(url string) bool {
	origin, _, err := outbound.SplitURL(url)
	return err == nil && origin.String() == s.site
}

// download saves the offered binary to file and checks it against the release.
func (s source) download(ctx context.Context, o offer, file *os.File) error {
	req, err := s.request(ctx, o.binary.URL)
	if err != nil {
		return err
	}
	client := outbound.New(outbound.Config{Timeout: downloadTimeout, MaxBytes: o.size, LoopbackHTTP: s.standIn})
	saved := newDigest(file)
	status, err := client.Save(req, saved)
	switch {
	case saved.failed != nil:
		return notWritten(saved.failed)
	case err != nil:
		return fmt.Errorf("the download failed: %w", err)
	case status != http.StatusOK:
		return fmt.Errorf("the download failed: HTTP %d", status)
	case saved.size != o.size:
		return fmt.Errorf("the download has %d bytes, and the release says %d", saved.size, o.size)
	}
	if hex.EncodeToString(saved.hash.Sum(nil)) != o.binary.SHA256 {
		return errors.New("the download is not the release's binary: its SHA-256 differs")
	}
	return nil
}
