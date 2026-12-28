package proto

// Sign-in, sessions and device tokens. The rules are in
// `docs/specs/2026-11-27-remote-access.md`.

type AuthModeKind string

const (

	// Loopback only; nobody signs in.
	AuthModeKindLocal AuthModeKind = "local"

	// Reached through a public URL; sign-in is required.
	AuthModeKindPublic AuthModeKind = "public"
)

// Who is calling. `GET /api/v1/me`.
type Me struct {
	Mode AuthModeKind `json:"mode"`

	// The signed-in identity: an email address, or `sub:<subject>`. Absent in local mode.
	Identity *string `json:"identity"`

	// True when the call was authenticated by a device token rather than a browser session.
	DeviceToken bool `json:"device_token" wire:"default"`
}

// What `GET /api/v1/health` returns to a caller that is not signed in, in public mode.
type PublicHealth struct {
	// Always `calin`.
	Name string `json:"name"`

	// Always `required`.
	Auth string `json:"auth"`
}

// A browser session of the signed-in identity.
type AuthSessionInfo struct {
	// Identifies the session for revocation. It is not the session's secret.
	ID        string  `json:"id"`
	UserAgent *string `json:"user_agent"`

	// Unix time in milliseconds.
	CreatedAt  int64 `json:"created_at"`
	LastUsedAt int64 `json:"last_used_at"`

	// True for the session making this request.
	Current bool `json:"current"`
}

// A device token of the signed-in identity. Its secret is never listed.
type DeviceTokenInfo struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	CreatedAt  int64  `json:"created_at"`
	LastUsedAt *int64 `json:"last_used_at"`
}

type CreateDeviceTokenRequest struct {
	// What the token is for, 1 to 80 characters.
	Name string `json:"name"`
}

type CreatedDeviceToken struct {
	Info DeviceTokenInfo `json:"info"`

	// The secret, shown this once. It starts with `calin_`.
	Token string `json:"token"`
}
