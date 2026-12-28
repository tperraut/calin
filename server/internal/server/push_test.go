package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"calin/internal/proto"
	"calin/internal/push/pushtest"
)

func TestVAPIDSubject(t *testing.T) {
	for _, bad := range []string{"ops@example.com", "mailto:", "mailto:ops", "mailto:@example.com", "mailto:ops@", "mailto:o ps@example.com", site} {
		_, err := VAPIDSubject(site, &bad)
		if err == nil || !strings.Contains(err.Error(), "mailto:") {
			t.Error(bad)
		}
	}
	s, err := VAPIDSubject(site, nil)
	check(t, err)
	equal(t, s, site)
	s, err = VAPIDSubject(site, new("mailto:ops@example.com"))
	check(t, err)
	equal(t, s, "mailto:ops@example.com")
	s, err = VAPIDSubject("http://"+local, nil)
	check(t, err)
	equal(t, s, "mailto:calin@localhost.invalid")
}
func TestViewers(t *testing.T) {
	var v viewers
	stop := v.watch("alice", "1")
	stop2 := v.watch("alice", "1")
	equal(t, v.viewing("alice", "1"), true)
	equal(t, v.viewing("bob", "1"), false)
	equal(t, v.viewing("alice", "2"), false)
	stop()
	equal(t, v.viewing("alice", "1"), true)
	stop2()
	equal(t, v.viewing("alice", "1"), false)
}
func TestLocalPush(t *testing.T) {
	c := config(t, nil)
	a := open(t, c)
	for _, row := range routes {
		if strings.HasPrefix(row.path, apiRoot+"/push/") {
			status(t, call(a, row.method, strings.Replace(row.path, "{id}", "x", 1), ""), 409)
		}
	}
	for _, file := range []string{PushKeyFile, PushSubscriptionsFile} {
		if _, err := os.Stat(filepath.Join(c.Home, file)); !os.IsNotExist(err) {
			t.Fatal(file)
		}
	}
}
func TestPushKeys(t *testing.T) {
	c := config(t, publicEnv())
	a := open(t, c)
	cookie := session(t, a, "alice@example.com")
	get := func(a *App) string {
		return read[proto.PushKey](t, call(a, "GET", "/api/v1/push/key", "", "Cookie", cookie), 200).PublicKey
	}
	k := get(a)
	if k == "" {
		t.Fatal("empty key")
	}
	equal(t, get(open(t, c)), k)
	check(t, os.WriteFile(filepath.Join(c.Home, PushKeyFile), []byte("bad"), 0600))
	if _, err := New(c); err == nil || !strings.Contains(err.Error(), PushKeyFile) {
		t.Fatal("bad key not reported")
	}
}
func TestPush(t *testing.T) {
	fake := pushtest.Start()
	defer fake.Close()
	c := config(t, publicEnv())
	c.Dev = true
	a := open(t, c)
	alice := session(t, a, "alice@example.com")
	bob := session(t, a, "bob@example.com")
	const subs = "/api/v1/push/subscriptions"
	const prefs = "/api/v1/push/preferences"
	sub := fake.Subscription("phone")
	data, err := proto.Marshal(&sub)
	check(t, err)
	d := token(t, a, alice)
	bearer := "Bearer " + d.Token
	for _, path := range []string{prefs, subs, "/api/v1/push/key"} {
		status(t, call(a, "GET", path, "", "Authorization", bearer), 200)
	}
	status(t, call(a, "POST", subs, string(data), "Authorization", bearer), 403)
	status(t, call(a, "POST", subs, `{"endpoint":"http://bad","auth":"","p256dh":""}`, "Cookie", alice), 400)
	info := read[proto.PushSubscriptionInfo](t, call(a, "POST", subs, string(data), "Cookie", alice), 201)
	equal(t, info.Label, "phone")
	equal(t, len(info.EndpointSHA256), 64)
	equal(t, info.LastSentAt, nil)
	equal(t, call(a, "GET", subs, "", "Cookie", bob).Body.String(), "[]")
	status(t, call(a, "DELETE", subs+"/"+info.ID, "", "Cookie", bob), 404)
	p := proto.DefaultPushPreferences()
	p.Review = false
	data, err = proto.Marshal(&p)
	check(t, err)
	equal(t, read[proto.PushPreferences](t, call(a, "PUT", prefs, string(data), "Cookie", alice), 200), p)
	equal(t, read[proto.PushPreferences](t, call(a, "GET", prefs, "", "Cookie", bob), 200), proto.DefaultPushPreferences())
	status(t, call(a, "POST", "/api/v1/push/test", "", "Cookie", alice), 202)
	received := fake.WaitFor(1, 5*time.Second)
	equal(t, len(received), 1)
	equal(t, received[0].Device, "phone")
	equal(t, received[0].Payload, proto.PushPayload{Kind: proto.PushKindTest, Title: "Calin", Body: "Notifications work on this device.", Path: "/settings"})
	check(t, a.Close())
	a = open(t, c)
	list, err := proto.UnmarshalList[proto.PushSubscriptionInfo](call(a, "GET", subs, "", "Cookie", alice).Body.Bytes())
	check(t, err)
	equal(t, len(list), 1)
	equal(t, list[0].ID, info.ID)
	if list[0].LastSentAt == nil {
		t.Fatal("last delivery not flushed")
	}
	equal(t, read[proto.PushPreferences](t, call(a, "GET", prefs, "", "Cookie", alice), 200), p)
	status(t, call(a, "DELETE", subs+"/"+info.ID, "", "Cookie", alice), 204)
	status(t, call(a, "DELETE", subs+"/"+info.ID, "", "Cookie", alice), 404)
}
