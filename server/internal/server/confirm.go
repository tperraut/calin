package server

import (
	"log/slog"
	"strings"

	"calin/internal/auth"
	"calin/internal/proto"
)

func refused(err error) response {
	switch err {
	case auth.ErrMissing:
		return failure(403, "this action needs a confirmation from the web app")
	case auth.ErrExpired:
		return failure(403, "the confirmation expired: click again")
	case auth.ErrUnknown, auth.ErrOtherHolder, auth.ErrOtherAction:
		slog.Warn("a confirmed action was refused", "refusal", err)
		return failure(403, "this confirmation is not valid for this action")
	case auth.ErrNotPaired:
		return failure(403, "this browser is not paired with Calin: pair it in Settings, This browser")
	case auth.ErrAlreadyPaired:
		return failure(403, "another browser is paired: enter a pairing code from it")
	case auth.ErrCodeRequired:
		return failure(403, "this browser pairs with a code: make one in Settings, This browser, in a browser that is paired already")
	case auth.ErrWrongCode:
		return failure(403, "the pairing code is wrong or expired")
	case auth.ErrTooManyBrowsers:
		return failure(403, "too many browsers are paired")
	case auth.ErrUnknownBrowser:
		return failure(404, "no such paired browser")
	case auth.ErrLastBrowser:
		return failure(409, "this is the only paired browser: pair another one before you revoke it")
	case auth.ErrLocked:
		return failure(409, "the file of paired browsers (browsers.json) could not be read: fix it, or delete it with the server stopped, then start the server")
	}
	slog.Error("a confirmation could not be made", "refusal", err)
	return failure(500, "internal error")
}

func (r *request) fromApp() bool {
	scheme, host, ok := strings.Cut(headerASCII(r.Header.Get("Origin")), "://")
	return ok && (scheme == "http" || scheme == "https") && strings.EqualFold(host, r.Host)
}

func (r *request) holder() (auth.Holder, response) {
	if r.who != nil {
		if r.who.Device {
			return auth.Holder{}, failure(403, "a device token cannot confirm this action: it is taken from the web app only")
		}
		return auth.SessionHolder(r.who.ID), response{}
	}
	if r.app.public != nil {
		return auth.Holder{}, failure(403, "sign-in is required")
	}
	h := r.app.browsers.Holder(r.browserSecret())
	if h == nil {
		return auth.Holder{}, refused(auth.ErrNotPaired)
	}
	return *h, response{}
}

func (r *request) confirm() response {
	action, bad := readJSON[proto.ConfirmAction](r.Request)
	if bad.code != 0 {
		return bad
	}
	if !r.fromApp() {
		return failure(403, "a confirmation is only given to the web app")
	}
	holder, bad := r.holder()
	if bad.code != 0 {
		return bad
	}
	data, err := proto.Marshal(action)
	if err != nil {
		return refused(err)
	}
	issued, err := r.app.confirmations.Issue(holder, string(data))
	if err != nil {
		return refused(err)
	}
	return jsonResponse(201, &proto.Confirmation{Token: issued.Token.Reveal(), ExpiresAt: millis(issued.ExpiresAt)})
}

func (r *request) redeem(action proto.ConfirmAction) response {
	holder, bad := r.holder()
	if bad.code != 0 {
		return bad
	}
	data, err := proto.Marshal(action)
	if err != nil {
		return refused(err)
	}
	token := r.Header.Get(proto.ConfirmHeader)
	if len(r.Header.Values(proto.ConfirmHeader)) == 0 || headerASCII(token) != token {
		return refused(auth.ErrMissing)
	}
	if err := r.app.confirmations.Redeem(&token, holder, string(data)); err != nil {
		return refused(err)
	}
	return response{}
}

func (r *request) browserStatus() response {
	public := r.app.public != nil
	private := r.through != nil
	return jsonResponse(200, &proto.BrowserStatus{
		Public: public, PrivateOrigin: private,
		Paired: !public && r.app.browsers.Holder(r.browserSecret()) != nil,
		First:  !public && !private && r.app.browsers.NonePaired(),
	})
}

func publicMode() response {
	return failure(409, "in public mode the browser session is what confirms: there is nothing to pair")
}

func (r *request) pairBrowser() response {
	body, bad := readJSON[proto.PairBrowserRequest](r.Request)
	if bad.code != 0 {
		return bad
	}
	a := r.app
	if a.public != nil {
		return publicMode()
	}
	if !r.fromApp() {
		return failure(403, "a browser is only paired from the web app")
	}
	if a.browsers.Holder(r.browserSecret()) != nil {
		return response{code: 204}
	}
	var secret *auth.BrowserSecret
	var err error
	agent := headerASCII(r.UserAgent())
	if r.through == nil {
		secret, err = a.browsers.Pair(body.Code, agent)
	} else {
		client := r.client()
		if !client.IsValid() {
			return failure(500, "internal error")
		}
		attempt, limited := a.attempts.Begin(client)
		if limited != nil {
			slog.Warn("pairing attempts from one address are over the limit")
			return failure(429, "too many pairing attempts from this address: try again in a few minutes")
		}
		secret, err = a.browsers.PairWithCode(body.Code, agent)
		if err == nil {
			attempt.Succeeded()
		}
	}
	if err != nil {
		return refused(err)
	}
	r.out.Add("Set-Cookie", a.cookies.SetBrowser(secret, r.through != nil && r.through.IsHTTPS()))
	slog.Info("a browser was paired")
	return jsonResponse(201, &proto.BrowserKey{Key: secret.Key.Reveal()})
}

func (r *request) pairingCode() response {
	if r.app.public != nil {
		return publicMode()
	}
	if !r.fromApp() {
		return failure(403, "a pairing code is only given to the web app")
	}
	issued, err := r.app.browsers.NewCode(r.browserSecret())
	if err != nil {
		return refused(err)
	}
	return jsonResponse(201, &proto.PairingCode{Code: issued.Code.Reveal(), ExpiresAt: millis(issued.ExpiresAt)})
}

func (r *request) listBrowsers() response {
	if r.app.public != nil {
		return publicMode()
	}
	var list []*proto.PairedBrowserInfo
	for _, b := range r.app.browsers.List(r.pairedBy) {
		list = append(list, &proto.PairedBrowserInfo{ID: b.ID, PairedWith: b.PairedWith, UserAgent: b.UserAgent, PairedAt: millis(b.PairedAt), LastSeenAt: optionalMillis(b.LastSeen), Current: b.Current})
	}
	return jsonList(list)
}

func (r *request) revokeBrowser() response {
	if r.app.public != nil {
		return publicMode()
	}
	if !r.fromApp() {
		return failure(403, "a browser is only revoked from the web app")
	}
	itself, err := r.app.browsers.Revoke(r.PathValue("id"), r.pairedBy)
	if err == nil || err == auth.ErrNotSaved {
		r.app.revoked.signal()
		slog.Info("a paired browser was revoked")
	}
	if err == auth.ErrNotSaved {
		slog.Error("a revoked browser is not out of browsers.json yet")
		return failure(500, "revoked, but browsers.json could not be written: a restart of the server could bring it back")
	}
	if err != nil {
		return refused(err)
	}
	if itself {
		r.out.Add("Set-Cookie", r.app.cookies.ClearBrowser())
	}
	return response{code: 204}
}
