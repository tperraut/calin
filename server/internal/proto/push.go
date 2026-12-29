package proto

// Notifications to an installed web app through Web Push. The rules are in
// `docs/specs/2026-11-27-remote-access.md`, section 6.

// `GET /api/v1/push/key`.
type PushKey struct {
	// The server's VAPID public key, base64url without padding: what a
	// browser passes as `applicationServerKey` when it subscribes.
	PublicKey string `json:"public_key"`
}

// A browser's push subscription, as `PushSubscription.toJSON()` gives it.
type PushSubscriptionRequest struct {
	// The push service URL for this browser. Must be `https`.
	Endpoint string `json:"endpoint"`

	// The subscription's public key (`keys.p256dh`), base64url.
	P256dh string `json:"p256dh"`

	// The subscription's authentication secret (`keys.auth`), base64url.
	Auth string `json:"auth"`

	// What the user calls this device. Derived from the user agent when absent.
	Label *string `json:"label" ts:"optional"`
}

// A device that receives notifications for the signed-in identity.
type PushSubscriptionInfo struct {
	ID    string `json:"id"`
	Label string `json:"label"`

	// Lowercase hex SHA-256 of the endpoint URL, so a browser can recognize
	// its own subscription without the server listing endpoints.
	EndpointSHA256 string `json:"endpoint_sha256"`

	// The push service's host name, for example `fcm.googleapis.com`.
	Service string `json:"service"`

	// Unix time in milliseconds.
	CreatedAt int64 `json:"created_at"`

	// When a notification was last accepted by the push service.
	LastSentAt *int64 `json:"last_sent_at"`
}

// Which events notify. All true by default.
type PushPreferences struct {
	// A session started waiting: a permission request, a question or a gate.
	Waiting bool `json:"waiting"`

	// A session reached review.
	Review bool `json:"review"`

	// A session failed.
	Failed bool `json:"failed"`

	// Every pull request of a session was merged.
	Merged bool `json:"merged"`
}

type PushKind string

const (
	PushKindWaiting PushKind = "waiting"
	PushKindReview  PushKind = "review"
	PushKindFailed  PushKind = "failed"
	PushKindMerged  PushKind = "merged"

	// Sent by `POST /api/v1/push/test`.
	PushKindTest PushKind = "test"
)

// The decrypted content of a push message: what the app's service worker receives.
type PushPayload struct {
	Kind PushKind `json:"kind"`

	// The session's title, or the product name for a test.
	Title string `json:"title"`

	// One line saying why the user is needed.
	Body string `json:"body"`

	// The path to open, for example `/tasks/<id>`.
	Path string `json:"path"`

	// Absent for a test.
	SessionID *string `json:"session_id"`
}

// DefaultPushPreferences notifies about every event.
func DefaultPushPreferences() PushPreferences {
	return PushPreferences{Waiting: true, Review: true, Failed: true, Merged: true}
}
