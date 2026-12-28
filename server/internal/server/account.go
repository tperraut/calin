package server

import (
	"errors"
	"log/slog"
	"math"
	"slices"

	"calin/internal/auth"
	"calin/internal/proto"
)

func millis(sec uint64) int64 {
	if sec > math.MaxInt64/1000 {
		return math.MaxInt64
	}
	return int64(sec) * 1000
}

func optionalMillis(sec *uint64) *int64 {
	if sec == nil {
		return nil
	}
	return new(millis(*sec))
}

func jsonList[T proto.Message](items []T) response {
	data, err := proto.MarshalList(items)
	return encodedResponse(200, data, err)
}

func localMode() response { return failure(409, "this server runs in local mode: nobody signs in") }

func (r *request) me() response {
	if r.who == nil {
		return jsonResponse(200, &proto.Me{Mode: proto.AuthModeKindLocal})
	}
	return jsonResponse(200, &proto.Me{Mode: proto.AuthModeKindPublic, Identity: new(r.who.Identity.String()), DeviceToken: r.who.Device})
}

func (r *request) sessions() response {
	if r.who == nil {
		return localMode()
	}
	var list []*proto.AuthSessionInfo
	for _, s := range r.app.store.ListSessions(r.who.Identity) {
		info := &proto.AuthSessionInfo{ID: s.ID, Current: !r.who.Device && r.who.ID == s.ID, CreatedAt: millis(s.Created), LastUsedAt: millis(s.LastUsed)}
		if s.UserAgent != "" {
			info.UserAgent = &s.UserAgent
		}
		list = append(list, info)
	}
	slices.SortStableFunc(list, func(a, b *proto.AuthSessionInfo) int {
		if a.Current == b.Current {
			return 0
		}
		if a.Current {
			return -1
		}
		return 1
	})
	return jsonList(list)
}

func (r *request) revocation(revoked bool, err error, missing string) response {
	r.app.revoked.signal()
	if err != nil {
		slog.Error("a revocation is not on disk yet", "error", err)
		return failure(500, "revoked, but not yet saved: try again")
	}
	if !revoked {
		return failure(404, missing)
	}
	return response{code: 204}
}

func (r *request) revokeSession() response {
	if r.who == nil {
		return localMode()
	}
	id := r.PathValue("id")
	revoked, err := r.app.store.RevokeSession(r.who.Identity, id)
	res := r.revocation(revoked, err, "no such session")
	if res.code == 204 && !r.who.Device && id == r.who.ID {
		r.out.Add("Set-Cookie", r.app.cookies.ClearSession())
	}
	return res
}

func tokenInfo(s auth.DeviceTokenInfo) proto.DeviceTokenInfo {
	return proto.DeviceTokenInfo{ID: s.ID, Name: s.Name, CreatedAt: millis(s.Created), LastUsedAt: optionalMillis(s.LastUsed)}
}

func (r *request) tokens() response {
	if r.who == nil {
		return localMode()
	}
	var list []*proto.DeviceTokenInfo
	for _, s := range r.app.store.ListDeviceTokens(r.who.Identity) {
		list = append(list, new(tokenInfo(s)))
	}
	slices.Reverse(list)
	return jsonList(list)
}

func (r *request) createToken() response {
	body, bad := readJSON[proto.CreateDeviceTokenRequest](r.Request)
	if bad.code != 0 {
		return bad
	}
	if r.who == nil {
		return localMode()
	}
	if r.who.Device {
		return failure(403, "a device token cannot create device tokens: sign in with a browser")
	}
	created, err := r.app.store.CreateDeviceToken(r.who.Identity, body.Name)
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrInvalidName):
			return failure(400, "the name must be 1 to 80 characters, without control characters")
		case errors.Is(err, auth.ErrTooManyDeviceTokens):
			return failure(409, err.Error())
		case !r.app.public.AllowList.Allows(r.who.Identity):
			return failure(401, "sign-in is required")
		}
		return internalError("could not create a device token", err)
	}
	return jsonResponse(201, &proto.CreatedDeviceToken{Token: created.Token.Reveal(), Info: tokenInfo(created.Info)})
}

func (r *request) revokeToken() response {
	if r.who == nil {
		return localMode()
	}
	revoked, err := r.app.store.RevokeDeviceToken(r.who.Identity, r.PathValue("id"))
	return r.revocation(revoked, err, "no such device token")
}
