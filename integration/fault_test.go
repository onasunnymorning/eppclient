//go:build integration

package integration

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// isTransportError reports whether err is a connection-level failure (EOF,
// reset, closed, timeout) rather than an EPP result.
func isTransportError(err error) bool {
	if err == nil || resultCode(err) != 0 {
		return false
	}
	var ne net.Error
	return errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, net.ErrClosed) ||
		errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, os.ErrDeadlineExceeded) ||
		errors.As(err, &ne)
}

func TestFaultLoginAlwaysFails(t *testing.T) {
	srv := faultServer(t, "LOGIN_ALWAYS")
	c, err := dialTLS(t, srv, 5*time.Second)
	must(t, err, "dial")
	defer c.Conn.Close()
	_, err = c.Login(regA, "secret", "")
	wantCode(t, err, 2200)
}

func TestFaultLoginFlapThenSucceeds(t *testing.T) {
	srv := faultServer(t, "LOGIN_FLAP") // fails the first 2 logins per connection

	// The fault engine counts login attempts per connection, so retry on the
	// same Conn: a 2200 must leave it usable for another attempt.
	c, err := dialTLS(t, srv, 5*time.Second)
	must(t, err, "dial")
	defer c.Close()
	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		_, lastErr = c.Login(regA, "secret", "")
		if lastErr == nil {
			if attempt != 3 {
				t.Errorf("login succeeded on attempt %d, want 3", attempt)
			}
			_, err := c.CheckDomain("after-flap.example")
			must(t, err, "command after a successful retry")
			return
		}
		wantCode(t, lastErr, 2200)
	}
	t.Fatalf("login never succeeded: %v", lastErr)
}

func TestFaultLoginHangHitsTimeout(t *testing.T) {
	srv := faultServer(t, "LOGIN_HANG")
	c, err := dialTLS(t, srv, 300*time.Millisecond)
	must(t, err, "dial")
	defer c.Conn.Close()

	start := time.Now()
	_, err = c.Login(regA, "secret", "")
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("login err = %v, want a deadline error", err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("login took %v; the connection timeout was not applied", d)
	}
}

func TestFaultLoginDisconnect(t *testing.T) {
	srv := faultServer(t, "LOGIN_DISCONNECT")
	c, err := dialTLS(t, srv, 2*time.Second)
	must(t, err, "dial")
	defer c.Conn.Close()
	_, err = c.Login(regA, "secret", "")
	if !isTransportError(err) {
		t.Fatalf("login err = %v, want a transport error", err)
	}
}

func TestFaultDisconnectAfterOperations(t *testing.T) {
	srv := faultServer(t, "DISCONNECT_AFTER_2")
	c := connect(t, srv, regA)

	for i := 1; i <= 2; i++ {
		_, err := c.CheckDomain(fmt.Sprintf("op%d.example", i))
		must(t, err, fmt.Sprintf("check %d", i))
	}
	_, err := c.CheckDomain("op3.example")
	if !isTransportError(err) {
		t.Fatalf("third op err = %v, want a transport error after the server hung up", err)
	}
}

func TestFaultMalformedFrames(t *testing.T) {
	for _, kind := range []string{"invalid_xml", "garbage", "length_overflow"} {
		t.Run(kind, func(t *testing.T) {
			srv := faultServer(t, "MALFORMED_"+strings.ToUpper(kind))
			// The fault fires once per connection, on the first response the
			// fault engine sees. Wherever it lands (login or the next command),
			// the client must return an error instead of panicking, hanging past
			// its timeout, or reporting success.
			c, err := dialTLS(t, srv, time.Second)
			if err != nil {
				return // corrupted greeting: rejected at handshake, which is fine
			}
			defer c.Conn.Close()

			done := make(chan error, 1)
			go func() {
				if _, err := c.Login(regA, "secret", ""); err != nil {
					done <- err
					return
				}
				_, err := c.CheckDomain("broken.example")
				done <- err
			}()
			select {
			case err := <-done:
				if err == nil {
					t.Fatal("malformed response was accepted as success")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("client hung on a malformed frame despite a 1s timeout")
			}
		})
	}
}

func TestFaultMismatchedResponse(t *testing.T) {
	srv := faultServer(t, "MISMATCH_INFO")
	c := connect(t, srv, regA)
	// This mock has no admin API to reset it, so use names unique to this run.
	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	createContact(t, c, "mm"+suffix[len(suffix)-8:])
	asked := "asked-" + suffix + ".example"
	createDomain(t, c, asked, "mm"+suffix[len(suffix)-8:], "dom-pw-1")

	// The server answers 1000 but about a different object. The library does
	// not validate this, so callers must compare the returned name.
	info, err := c.DomainInfo(asked, nil)
	must(t, err, "info")
	if info.Domain == asked {
		t.Fatalf("fault not applied: got the requested domain back")
	}
	t.Logf("server answered about %q when asked for %s", info.Domain, asked)
}

// The SLOW mock delays every response by 1s (mock.sh: --response-delay 1s).

func TestFaultSlowResponseWithinTimeout(t *testing.T) {
	srv := faultServer(t, "SLOW")
	c, err := dialTLS(t, srv, 5*time.Second)
	must(t, err, "dial")
	defer c.Close()
	_, err = c.Login(regA, "secret", "")
	must(t, err, "login")
	_, err = c.CheckDomain("slow.example")
	must(t, err, "check under a 1s delay with a 5s timeout")
}

func TestFaultSlowResponseExceedsTimeout(t *testing.T) {
	srv := faultServer(t, "SLOW")
	c, err := dialTLS(t, srv, 300*time.Millisecond)
	must(t, err, "dial")
	defer c.Conn.Close()
	// The delay applies to command responses, not to the greeting or login.
	_, err = c.Login(regA, "secret", "")
	must(t, err, "login")

	start := time.Now()
	_, err = c.CheckDomain("slow.example")
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("err = %v, want a deadline error", err)
	}
	if d := time.Since(start); d > 900*time.Millisecond {
		t.Errorf("gave up after %v; the 300ms timeout was not applied", d)
	}
}

func TestResetClosesSessions(t *testing.T) {
	srv := newSim(t)
	c, err := dialTLS(t, srv, 2*time.Second)
	must(t, err, "dial")
	defer c.Conn.Close()
	_, err = c.Login(regA, "secret", "")
	must(t, err, "login")
	createContact(t, c, "reset-reg")

	must(t, srv.Reset(), "reset")
	_, err = c.CheckDomain("after-reset.example")
	if !isTransportError(err) {
		t.Fatalf("err = %v, want a transport error after reset", err)
	}

	// A fresh session sees the empty starting registry again.
	c2 := connect(t, srv, regA)
	_, err = c2.ContactInfo("reset-reg", "", nil)
	wantCode(t, err, 2303)
}

// TestSequentialSessionsShareState checks that state is global across
// sessions of different registrars, as a real registry's is.
func TestSequentialSessionsShareState(t *testing.T) {
	srv := newSim(t)
	a := connect(t, srv, regA)
	createContact(t, a, "shared-reg")
	createDomain(t, a, "shared.example", "shared-reg", "dom-pw-1")
	must(t, a.Close(), "close a")

	b := connect(t, srv, regB)
	res, err := b.CheckDomain("shared.example")
	must(t, err, "check")
	if res.Checks[0].Available {
		t.Error("domain created in another session is reported available")
	}
}

// TestParallelSessions runs one session per goroutine, the supported way to
// use the library concurrently, and checks every result lands where expected.
func TestParallelSessions(t *testing.T) {
	srv := newSim(t)
	setup := connect(t, srv, regA)
	createContact(t, setup, "par-reg")

	const n = 8
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := dialTLS(t, srv, 5*time.Second)
			if err != nil {
				errs <- err
				return
			}
			defer c.Close()
			if _, err := c.Login(regA, "secret", ""); err != nil {
				errs <- err
				return
			}
			name := fmt.Sprintf("par%d.example", i)
			if _, err := c.CreateDomain(name, 1, "y", "dom-pw-1", "par-reg", nil, nil, nil); err != nil {
				errs <- fmt.Errorf("create %s: %w", name, err)
				return
			}
			info, err := c.DomainInfo(name, nil)
			if err != nil {
				errs <- fmt.Errorf("info %s: %w", name, err)
				return
			}
			if info.Domain != name {
				errs <- fmt.Errorf("info %s returned %s", name, info.Domain)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

// TestConcurrentCommandsOnOneConn checks that a Conn is safe for concurrent
// use: many goroutines issue info commands on one connection and each must
// get the response to its own request, not another goroutine's.
func TestConcurrentCommandsOnOneConn(t *testing.T) {
	srv := newSim(t)
	c := connect(t, srv, regA)
	createContact(t, c, "cc-reg")
	const n, rounds = 16, 100
	for i := range n {
		createDomain(t, c, fmt.Sprintf("cc%d.example", i), "cc-reg", "dom-pw-1")
	}

	var (
		wg         sync.WaitGroup
		mu         sync.Mutex
		mismatches []string
	)
	for range rounds {
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				want := fmt.Sprintf("cc%d.example", i)
				info, err := c.DomainInfo(want, nil)
				mu.Lock()
				defer mu.Unlock()
				switch {
				case err != nil:
					mismatches = append(mismatches, fmt.Sprintf("%s: %v", want, err))
				case info.Domain != want:
					mismatches = append(mismatches, fmt.Sprintf("asked for %s, got %s", want, info.Domain))
				}
			}()
		}
		wg.Wait()
	}
	if len(mismatches) > 0 {
		t.Errorf("%d of %d concurrent requests got the wrong response; first: %s",
			len(mismatches), rounds*n, mismatches[0])
	}
}
