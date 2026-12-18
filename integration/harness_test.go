//go:build integration

// Package integration runs the eppclient library against a real EPP server:
// the stateful mock from github.com/riftcell/epp-test, run from its Docker
// image (riftcell/epp-mock). The mock keeps registry state (domains,
// contacts, hosts, transfers, poll queue, RGP) and can inject faults, so
// these tests check real round trips rather than scripted replies.
//
// The tests are opt-in: they build only with -tags integration, and they skip
// unless EPP_MOCK_ADDR is set. integration/mock.sh starts the containers and
// prints the environment the tests read:
//
//	make test-integration
//
// The library's go.mod does not depend on epp-test; the tests talk to the
// mock over the network only.
package integration

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	epp "github.com/onasunnymorning/eppclient"
)

// Registrar IDs used throughout the tests. The main mock accepts any
// credentials; the strict-auth mock accepts only the users mock.sh configures.
const (
	regA = "reg-a"
	regB = "reg-b"
)

// clockStart is the virtual clock start mock.sh passes to the main mock. The
// clock is frozen and every test resets it, so dates are deterministic.
var clockStart = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// mockServer is one running mock container. admin is empty for containers
// started without the admin API (the fault and strict-auth servers).
type mockServer struct {
	addr  string
	admin string
	token string
}

// envAddr returns the value of the environment variable name. It skips the
// test when the integration environment is not set up at all, and fails it
// when only this variable is missing.
func envAddr(t *testing.T, name string) string {
	t.Helper()
	if os.Getenv("EPP_MOCK_ADDR") == "" {
		t.Skip("EPP_MOCK_ADDR not set; run `make test-integration` to start the mock servers")
	}
	v := os.Getenv(name)
	if v == "" {
		t.Fatalf("%s not set; integration/mock.sh sets it", name)
	}
	return v
}

// newSim returns the main mock, reset to its empty starting state with the
// clock back at clockStart. Reset closes every open session.
func newSim(t *testing.T) *mockServer {
	t.Helper()
	s := &mockServer{
		addr:  envAddr(t, "EPP_MOCK_ADDR"),
		admin: envAddr(t, "EPP_MOCK_ADMIN_URL"),
		token: os.Getenv("EPP_MOCK_ADMIN_TOKEN"),
	}
	must(t, s.Reset(), "reset mock")
	return s
}

// rgpSim is newSim for the mock that runs with the redemption grace period
// (RFC 3915) on: delete puts a domain into redemption instead of removing it.
func rgpSim(t *testing.T) *mockServer {
	t.Helper()
	s := &mockServer{
		addr:  envAddr(t, "EPP_MOCK_RGP_ADDR"),
		admin: envAddr(t, "EPP_MOCK_RGP_ADMIN_URL"),
		token: os.Getenv("EPP_MOCK_ADMIN_TOKEN"),
	}
	must(t, s.Reset(), "reset rgp mock")
	return s
}

// faultServer returns the mock started with the fault that mock.sh exposes
// as EPP_MOCK_FAULT_<name>. Fault servers have no admin API.
func faultServer(t *testing.T, name string) *mockServer {
	t.Helper()
	return &mockServer{addr: envAddr(t, "EPP_MOCK_FAULT_"+name)}
}

// strictServer returns the mock that runs with --auth strict.
func strictServer(t *testing.T) *mockServer {
	t.Helper()
	return &mockServer{addr: envAddr(t, "EPP_MOCK_STRICT_ADDR")}
}

// adminPost calls an admin API endpoint and decodes a JSON reply into out.
func (s *mockServer) adminPost(path string, body, out any) error {
	if s.admin == "" {
		return errors.New("this mock has no admin API")
	}
	var r io.Reader = http.NoBody
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(http.MethodPost, s.admin+path, r)
	if err != nil {
		return err
	}
	if s.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("admin %s: %s: %s", path, resp.Status, strings.TrimSpace(string(data)))
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

// Reset restores the starting state and clock and closes open sessions.
func (s *mockServer) Reset() error { return s.adminPost("/reset", nil, nil) }

// AdvanceBy moves the virtual clock by an offset such as "+36h" or "+1y"
// (m means months) and returns the new time.
func (s *mockServer) AdvanceBy(spec string) (time.Time, error) {
	var out struct {
		Now time.Time `json:"now"`
	}
	err := s.adminPost("/clock/advance?by="+url.QueryEscape(spec), nil, &out)
	return out.Now, err
}

// PollMessage is the admin API's reply to /poll/enqueue.
type PollMessage struct {
	ID string `json:"id"`
}

// Enqueue adds a poll message for registrar clID.
func (s *mockServer) Enqueue(clID, text string) (PollMessage, error) {
	var out PollMessage
	err := s.adminPost("/poll/enqueue", map[string]string{"registrar": clID, "msg": text}, &out)
	return out, err
}

// SetServerStatus adds a server status (such as serverHold) to a domain.
func (s *mockServer) SetServerStatus(clID, domain, status string) error {
	return s.adminPost("/status", map[string]string{"registrar": clID, "domain": domain, "status": status, "op": "set"}, nil)
}

// ClearServerStatus removes a server status from a domain.
func (s *mockServer) ClearServerStatus(clID, domain, status string) error {
	return s.adminPost("/status", map[string]string{"registrar": clID, "domain": domain, "status": status, "op": "clear"}, nil)
}

// dialTLS connects to srv and performs the EPP handshake (reads the
// greeting) without logging in. The mock's certificate is self-signed and
// regenerated on every start, so it is not verified.
func dialTLS(t *testing.T, srv *mockServer, timeout time.Duration) (*epp.Conn, error) {
	t.Helper()
	nc, err := tls.Dial("tcp", srv.addr, &tls.Config{
		InsecureSkipVerify: true, //nolint:gosec // throwaway self-signed test certificate
		MinVersion:         tls.VersionTLS12,
	})
	if err != nil {
		return nil, err
	}
	c, err := epp.NewTimeoutConn(nc, timeout)
	if err != nil {
		nc.Close()
		return nil, err
	}
	return c, nil
}

// connect dials srv and logs in as clID. The session is logged out and closed
// when the test ends.
func connect(t *testing.T, srv *mockServer, clID string) *epp.Conn {
	t.Helper()
	c, err := dialTLS(t, srv, 5*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	res, err := c.Login(clID, "secret", "")
	if err != nil {
		t.Fatalf("login as %s: %v", clID, err)
	}
	if res.Code != 1000 {
		t.Fatalf("login as %s: code %d, want 1000", clID, res.Code)
	}
	return c
}

// connPair wraps a session so helpers can take either side of a transfer.
type connPair struct{ *epp.Conn }

// resultCode returns the EPP result code carried by err, or 0 when err is not
// an EPP error result.
func resultCode(err error) int {
	var r *epp.Result
	if errors.As(err, &r) {
		return r.Code
	}
	return 0
}

// wantCode fails the test unless err is an EPP error result with the given code.
func wantCode(t *testing.T, err error, code int) {
	t.Helper()
	if err == nil {
		t.Fatalf("got success, want EPP error %d", code)
	}
	if got := resultCode(err); got != code {
		t.Fatalf("got error %v (code %d), want EPP error %d", err, got, code)
	}
}

// must fails the test on a non-nil error.
func must(t *testing.T, err error, what string) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
}

// testPostal is a postal address the mock accepts.
var testPostal = epp.PostalInfo{
	Name:   "Max Mustermann",
	Org:    "Example GmbH",
	Street: "Musterstrasse 1",
	City:   "Berlin",
	PC:     "10115",
	CC:     "DE",
}

// createContact creates a valid contact owned by the session's registrar.
func createContact(t *testing.T, c *epp.Conn, id string) {
	t.Helper()
	_, err := c.CreateContact(id, id+"@example.com", testPostal, "+49.301234567", "contact-pw-1", nil)
	must(t, err, "create contact "+id)
}

// createDomain creates name for one year with registrant as admin and tech.
func createDomain(t *testing.T, c *epp.Conn, name, registrant, auth string, ns ...string) *epp.DomainCreateResponse {
	t.Helper()
	roles := map[string]string{"admin": registrant, "tech": registrant}
	res, err := c.CreateDomain(name, 1, "y", auth, registrant, roles, ns, nil)
	must(t, err, "create domain "+name)
	return res
}

func hasStatus(statuses []string, s string) bool { return slices.Contains(statuses, s) }

func contains(b []byte, s string) bool { return bytes.Contains(b, []byte(s)) }
