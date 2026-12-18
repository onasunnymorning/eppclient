//go:build integration

package integration

import (
	epp "github.com/onasunnymorning/eppclient"

	"testing"
	"time"
)

func TestGreetingAdvertisesServices(t *testing.T) {
	srv := newSim(t)
	c, err := dialTLS(t, srv, 5*time.Second)
	must(t, err, "dial")
	defer c.Close()

	g := c.Greeting
	if g.ServerName == "" {
		t.Error("greeting svID is empty")
	}
	if len(g.Versions) == 0 || g.Versions[0] != "1.0" {
		t.Errorf("versions = %v, want [1.0]", g.Versions)
	}
	for _, uri := range []string{epp.ObjDomain, epp.ObjContact, epp.ObjHost} {
		if !g.SupportsObject(uri) {
			t.Errorf("greeting does not list object %s: %v", uri, g.Objects)
		}
	}
	if !g.SupportsExtension(epp.ExtSecDNS) {
		t.Errorf("greeting does not list secDNS: %v", g.Extensions)
	}
}

func TestGreetingAdvertisesRGPWhenEnabled(t *testing.T) {
	srv := rgpSim(t)
	c, err := dialTLS(t, srv, 5*time.Second)
	must(t, err, "dial")
	defer c.Close()
	if !c.Greeting.SupportsExtension(epp.ExtRGP) {
		t.Errorf("greeting does not list rgp-1.0: %v", c.Greeting.Extensions)
	}
}

func TestHelloReturnsGreeting(t *testing.T) {
	srv := newSim(t)
	c := connect(t, srv, regA)
	must(t, c.Hello(), "hello")
	// The connection must still be usable after hello.
	_, err := c.CheckDomain("after-hello.example")
	must(t, err, "check after hello")
}

func TestLoginStrictAuth(t *testing.T) {
	srv := strictServer(t) // users: reg-a/right-password

	t.Run("wrong password", func(t *testing.T) {
		c, err := dialTLS(t, srv, 5*time.Second)
		must(t, err, "dial")
		defer c.Conn.Close()
		_, err = c.Login(regA, "wrong-password", "")
		wantCode(t, err, 2200)
	})

	t.Run("unknown user", func(t *testing.T) {
		c, err := dialTLS(t, srv, 5*time.Second)
		must(t, err, "dial")
		defer c.Conn.Close()
		_, err = c.Login("nobody", "right-password", "")
		wantCode(t, err, 2200)
	})

	t.Run("right password", func(t *testing.T) {
		c, err := dialTLS(t, srv, 5*time.Second)
		must(t, err, "dial")
		defer c.Close()
		res, err := c.Login(regA, "right-password", "")
		must(t, err, "login")
		if res.Code != 1000 {
			t.Fatalf("code = %d, want 1000", res.Code)
		}
	})
}

func TestLoginChangesPassword(t *testing.T) {
	// The strict mock has no admin API to reset passwords, so this test uses
	// its own user (reg-pw/old-password) and changes the password back at
	// the end, leaving the server as it found it.
	srv := strictServer(t)
	const user = "reg-pw"

	login := func(pw, newPW string) error {
		t.Helper()
		c, err := dialTLS(t, srv, 5*time.Second)
		must(t, err, "dial")
		_, err = c.Login(user, pw, newPW)
		if err != nil {
			c.Conn.Close()
			return err
		}
		return c.Close()
	}

	must(t, login("old-password", "new-password"), "login with newPW")
	t.Cleanup(func() { _ = login("new-password", "old-password") })

	wantCode(t, login("old-password", ""), 2200)
	must(t, login("new-password", ""), "login with the new password")
}

func TestLoginTwiceInOneSession(t *testing.T) {
	srv := newSim(t)
	c := connect(t, srv, regA)
	_, err := c.Login(regA, "secret", "")
	wantCode(t, err, 2002)
}

func TestCommandBeforeLogin(t *testing.T) {
	srv := newSim(t)
	c, err := dialTLS(t, srv, 5*time.Second)
	must(t, err, "dial")
	defer c.Conn.Close()
	_, err = c.CheckDomain("example.com")
	if code := resultCode(err); code < 2000 {
		t.Fatalf("check before login: err = %v, want an EPP error", err)
	}
}

func TestLogoutEndsSession(t *testing.T) {
	srv := newSim(t)
	c, err := dialTLS(t, srv, 5*time.Second)
	must(t, err, "dial")
	_, err = c.Login(regA, "secret", "")
	must(t, err, "login")
	must(t, c.Logout(), "logout")

	// The server closes the connection after 1500, so the next command fails
	// with a transport error rather than hanging.
	_, err = c.CheckDomain("example.com")
	if err == nil {
		t.Fatal("command after logout succeeded")
	}
	c.Conn.Close()
}

func TestCloseIsIdempotent(t *testing.T) {
	srv := newSim(t)
	c, err := dialTLS(t, srv, 5*time.Second)
	must(t, err, "dial")
	_, err = c.Login(regA, "secret", "")
	must(t, err, "login")
	must(t, c.Close(), "first close")
	if err := c.Close(); err == nil {
		t.Fatal("second close returned nil, want net.ErrClosed")
	}
}

func TestRawRoundTrip(t *testing.T) {
	srv := newSim(t)
	c := connect(t, srv, regA)
	req := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<epp xmlns="urn:ietf:params:xml:ns:epp-1.0"><command><check>
<domain:check xmlns:domain="urn:ietf:params:xml:ns:domain-1.0"><domain:name>raw.example</domain:name></domain:check>
</check><clTRID>raw-1</clTRID></command></epp>`)
	body, err := c.Raw(req)
	must(t, err, "raw")
	for _, want := range []string{`code="1000"`, "raw.example", "<clTRID>raw-1</clTRID>"} {
		if !contains(body, want) {
			t.Errorf("raw response missing %q:\n%s", want, body)
		}
	}
}
