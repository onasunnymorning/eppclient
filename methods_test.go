package epp

import (
	"bytes"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

// newScriptedConn returns a Conn talking to a scriptedServer.
func newScriptedConn(t *testing.T, replies ...string) (*Conn, func() []string) {
	t.Helper()
	nc, requests := scriptedServer(t, replies...)
	c, err := NewTimeoutConn(nc, 5*time.Second)
	if err != nil {
		t.Fatalf("NewConn: %v", err)
	}
	return c, requests
}

func wantContains(t *testing.T, got string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(got, w) {
			t.Errorf("missing %q in:\n%s", w, got)
		}
	}
}

func TestLogin(t *testing.T) {
	c, requests := newScriptedConn(t, eppResponse(1000, ""))
	res, err := c.Login("reg-a", "p<w", "new&pw")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if res.Code != 1000 {
		t.Errorf("code = %d, want 1000", res.Code)
	}
	c.Conn.Close()
	req := requests()[0]
	// Version, language and services come from the greeting.
	wantContains(t, req,
		"<clID>reg-a</clID>", "<pw>p&lt;w</pw>", "<newPW>new&amp;pw</newPW>",
		"<version>1.0</version>", "<lang>en</lang>",
		"<objURI>urn:ietf:params:xml:ns:obj1</objURI><objURI>urn:ietf:params:xml:ns:obj2</objURI>",
		"<svcExtension><extURI>http://custom/obj1ext-1.0</extURI>")
}

func TestLoginDefaultsWithoutGreetingServices(t *testing.T) {
	c, requests := newScriptedConn(t, eppResponse(1000, ""))
	c.Greeting = Greeting{} // a server that advertised nothing
	if _, err := c.Login("reg-a", "pw", ""); err != nil {
		t.Fatalf("Login: %v", err)
	}
	c.Conn.Close()
	req := requests()[0]
	wantContains(t, req, "<version>1.0</version>", "<lang>en</lang>")
	if strings.Contains(req, "<newPW>") || strings.Contains(req, "<svcExtension>") {
		t.Errorf("unexpected newPW or svcExtension:\n%s", req)
	}
}

func TestLoginFailureReturnsResult(t *testing.T) {
	c, _ := newScriptedConn(t, eppResponse(2200, ""))
	res, err := c.Login("reg-a", "wrong", "")
	var r *Result
	if !errors.As(err, &r) {
		t.Fatalf("err = %v (%T), want *Result", err, err)
	}
	if r.Code != 2200 || !r.IsError() || r.IsFatal() {
		t.Errorf("result = %+v", r)
	}
	if got, want := err.Error(), "EPP result code 2200: result 2200"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	if res.Code != 0 {
		t.Errorf("Login returned result %+v alongside the error", res)
	}
}

func TestPollAck(t *testing.T) {
	c, requests := newScriptedConn(t, eppResponse(1000, `<msgQ count="4" id="13"/>`))
	res, err := c.PollAck("12")
	if err != nil {
		t.Fatalf("PollAck: %v", err)
	}
	if res.Count != 4 || res.ID != "13" {
		t.Errorf("response = %+v, want count 4, id 13", res)
	}
	c.Conn.Close()
	wantContains(t, requests()[0], `<poll op="ack" msgID="12"/>`)
}

func TestPollReqEmptyQueue(t *testing.T) {
	c, _ := newScriptedConn(t, eppResponse(1300, ""))
	res, err := c.PollReq()
	if err != nil {
		t.Fatalf("PollReq: %v", err)
	}
	if res.Count != 0 || res.ID != "" || res.Message != "" {
		t.Errorf("empty queue returned %+v", res)
	}
}

func TestUpdateContact(t *testing.T) {
	c, requests := newScriptedConn(t, eppResponse(1000, ""))
	err := c.UpdateContact("c1",
		map[string]interface{}{"status": map[string]string{"clientDeleteProhibited": ""}},
		map[string]interface{}{"status": map[string]string{"clientUpdateProhibited": ""}},
		map[string]interface{}{
			"postal": PostalInfo{Name: "N", City: "C", CC: "DE"},
			"voice":  "+49.1", "fax": "+49.2", "email": "e@example.com", "auth": "pw",
		})
	if err != nil {
		t.Fatalf("UpdateContact: %v", err)
	}
	c.Conn.Close()
	wantContains(t, requests()[0],
		"<contact:id>c1</contact:id>",
		`<contact:add><contact:status s="clientDeleteProhibited">`,
		`<contact:rem><contact:status s="clientUpdateProhibited">`,
		"<contact:chg><contact:postalInfo",
		"<contact:voice>+49.1</contact:voice>", "<contact:fax>+49.2</contact:fax>",
		"<contact:email>e@example.com</contact:email>",
		"<contact:authInfo><contact:pw>pw</contact:pw></contact:authInfo>")
}

func TestUpdateHost(t *testing.T) {
	c, requests := newScriptedConn(t, eppResponse(1000, ""))
	err := c.UpdateHost("ns1.example.com",
		map[string]interface{}{"ips": []string{"192.0.2.2"}, "status": map[string]string{"clientUpdateProhibited": ""}},
		map[string]interface{}{"v6": []string{"2001:db8::1"}},
		map[string]interface{}{"name": "ns2.example.com"})
	if err != nil {
		t.Fatalf("UpdateHost: %v", err)
	}
	c.Conn.Close()
	wantContains(t, requests()[0],
		"<host:name>ns1.example.com</host:name>",
		`<host:add><host:addr ip="v4">192.0.2.2</host:addr><host:status s="clientUpdateProhibited">`,
		`<host:rem><host:addr ip="v6">2001:db8::1</host:addr></host:rem>`,
		"<host:chg><host:name>ns2.example.com</host:name></host:chg>")
}

func TestDeleteHost(t *testing.T) {
	c, requests := newScriptedConn(t, eppResponse(1000, ""))
	if err := c.DeleteHost("ns1.example.com"); err != nil {
		t.Fatalf("DeleteHost: %v", err)
	}
	c.Conn.Close()
	wantContains(t, requests()[0], `<host:delete xmlns:host="urn:ietf:params:xml:ns:host-1.0"><host:name>ns1.example.com</host:name></host:delete>`)
}

func TestReadRaw(t *testing.T) {
	// A server that pushes an unsolicited frame after the greeting.
	pushed := eppResponse(1000, "")
	nc := fakeServer(t, func(srv net.Conn) {
		if writeDataUnit(srv, []byte(testXMLGreeting)) == nil {
			writeDataUnit(srv, []byte(pushed))
		}
	})
	c, err := NewTimeoutConn(nc, 5*time.Second)
	if err != nil {
		t.Fatalf("NewConn: %v", err)
	}
	got, err := c.ReadRaw()
	if err != nil {
		t.Fatalf("ReadRaw: %v", err)
	}
	if string(got) != pushed {
		t.Errorf("ReadRaw = %q, want %q", got, pushed)
	}
}

// TestCommandsReturnEPPErrors: every command method must surface an EPP
// error result (code >= 2000) as a *Result error. Raw is excluded: it returns
// the response bytes without interpreting them.
func TestCommandsReturnEPPErrors(t *testing.T) {
	exp := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	for name, run := range commandsUnderTest(exp) {
		if name == "Raw" {
			continue
		}
		t.Run(name, func(t *testing.T) {
			c, _ := newScriptedConn(t, eppResponse(2303, ""))
			err := run(c)
			var r *Result
			if !errors.As(err, &r) || r.Code != 2303 {
				t.Fatalf("err = %v, want EPP result 2303", err)
			}
		})
	}
}

// TestCommandsReturnTransportErrors: every command method must return an
// error, not panic or hang, when the connection is gone.
func TestCommandsReturnTransportErrors(t *testing.T) {
	exp := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	for name, run := range commandsUnderTest(exp) {
		t.Run(name, func(t *testing.T) {
			c, _ := newScriptedConn(t)
			c.Conn.Close()
			if err := run(c); err == nil {
				t.Fatal("command on a closed connection succeeded")
			}
		})
	}
}

// commandsUnderTest lists every command method with valid arguments.
func commandsUnderTest(exp time.Time) map[string]func(*Conn) error {
	ignore := func(_ any, err error) error { return err }
	return map[string]func(*Conn) error{
		"Hello":          func(c *Conn) error { return c.Hello() },
		"Login":          func(c *Conn) error { return ignore(c.Login("u", "p", "")) },
		"Logout":         func(c *Conn) error { return c.Logout() },
		"Raw":            func(c *Conn) error { return ignore(c.Raw([]byte(xmlHello))) },
		"CheckDomain":    func(c *Conn) error { return ignore(c.CheckDomain("a.example")) },
		"DomainInfo":     func(c *Conn) error { return ignore(c.DomainInfo("a.example", nil)) },
		"ContactInfo":    func(c *Conn) error { return ignore(c.ContactInfo("c1", "", nil)) },
		"CreateDomain":   func(c *Conn) error { return ignore(c.CreateDomain("a.example", 1, "y", "pw", "c1", nil, nil, nil)) },
		"CreateContact":  func(c *Conn) error { return ignore(c.CreateContact("c1", "e@example.com", PostalInfo{}, "", "pw", nil)) },
		"CreateHost":     func(c *Conn) error { return ignore(c.CreateHost("ns1.a.example", nil, nil)) },
		"RenewDomain":    func(c *Conn) error { return ignore(c.RenewDomain("a.example", exp, 1, "y", nil)) },
		"TransferDomain": func(c *Conn) error { return ignore(c.TransferDomain("query", "a.example", 0, "", "", nil)) },
		"RestoreDomain":  func(c *Conn) error { return ignore(c.RestoreDomain("a.example", nil)) },
		"UpdateDomain":   func(c *Conn) error { return c.UpdateDomain("a.example", nil, nil, map[string]string{"auth": "pw"}) },
		"UpdateContact":  func(c *Conn) error { return c.UpdateContact("c1", nil, nil, map[string]interface{}{"email": "e@example.com"}) },
		"UpdateHost":     func(c *Conn) error { return c.UpdateHost("ns1.a.example", nil, nil, map[string]interface{}{"name": "ns2.a.example"}) },
		"DeleteDomain":   func(c *Conn) error { return c.DeleteDomain("a.example", nil) },
		"DeleteContact":  func(c *Conn) error { return c.DeleteContact("c1", nil) },
		"DeleteHost":     func(c *Conn) error { return c.DeleteHost("ns1.a.example") },
		"PollReq":        func(c *Conn) error { return ignore(c.PollReq()) },
		"PollAck":        func(c *Conn) error { return ignore(c.PollAck("1")) },
	}
}

func TestIgnoreEOF(t *testing.T) {
	if err := IgnoreEOF(io.EOF); err != nil {
		t.Errorf("IgnoreEOF(io.EOF) = %v, want nil", err)
	}
	if err := IgnoreEOF(nil); err != nil {
		t.Errorf("IgnoreEOF(nil) = %v, want nil", err)
	}
	other := errors.New("boom")
	if err := IgnoreEOF(other); err != other {
		t.Errorf("IgnoreEOF(other) = %v, want it unchanged", err)
	}
}

func TestParseStatus(t *testing.T) {
	cases := []struct {
		in   []string
		want Status
	}{
		{nil, StatusUnknown},
		{[]string{"ok"}, StatusOK},
		{[]string{"clientHold", "serverHold"}, StatusClientHold | StatusServerHold},
		{[]string{"client update prohibited"}, StatusClientUpdateProhibited},
		{[]string{"clientUpdateProhibited", "client update prohibited"}, StatusClientUpdateProhibited},
		{[]string{"no-such-status"}, StatusUnknown},
	}
	for _, tc := range cases {
		if got := ParseStatus(tc.in...); got != tc.want {
			t.Errorf("ParseStatus(%q) = %b, want %b", tc.in, got, tc.want)
		}
	}
}

func TestGreetingSupportsOnNilGreeting(t *testing.T) {
	var g *Greeting
	if g.SupportsObject(ObjDomain) || g.SupportsExtension(ExtRGP) {
		t.Error("a nil greeting reports support")
	}
}

func TestDebugLogger(t *testing.T) {
	var buf bytes.Buffer
	DebugLogger = &buf
	defer func() { DebugLogger = nil }()

	logXML("REQUEST", []byte(`<epp><hello/></epp>`))
	wantContains(t, buf.String(), "REQUEST (pretty-printed)", "<epp>\n\t<hello></hello>\n</epp>")

	buf.Reset()
	logXML("RESPONSE", []byte(`<epp><broken`))
	wantContains(t, buf.String(), "Indentation error. Raw XML: RESPONSE", "<epp><broken")
}

func TestDebugLoggerSeesTraffic(t *testing.T) {
	var buf bytes.Buffer
	DebugLogger = &buf
	defer func() { DebugLogger = nil }()

	c, _ := newScriptedConn(t, eppResponse(1000, ""))
	if _, err := c.CheckDomain("logged.example"); err != nil {
		t.Fatalf("CheckDomain: %v", err)
	}
	wantContains(t, buf.String(), "REQUEST (pretty-printed)", "logged.example", "RESPONSE (pretty-printed)")
}

func TestEncodeVerisignDomainInfo(t *testing.T) {
	buf := bytes.NewBufferString("left over")
	if err := encodeVerisignDomainInfo(buf, "a&b.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := wellFormed(buf.Bytes()); err != nil {
		t.Fatalf("not well-formed: %v\n%s", err, buf)
	}
	wantContains(t, buf.String(), "<domain:name hosts=\"none\">a&amp;b.com</domain:name>", "<namestoreExt:subProduct>com</namestoreExt:subProduct>")
	if strings.Contains(buf.String(), "left over") {
		t.Error("buffer was not reset")
	}
}

// TestCheckDomainWithPriceExtension: when the server advertises the ARI price
// extension, availability and price come from two requests and are merged.
func TestCheckDomainWithPriceExtension(t *testing.T) {
	avail := eppResponse(1000, `<resData><domain:chkData xmlns:domain="urn:ietf:params:xml:ns:domain-1.0">`+
		`<domain:cd><domain:name avail="1">foundations.build</domain:name></domain:cd></domain:chkData></resData>`)
	price := eppResponse(1000, `<extension><chkData xmlns="urn:ar:params:xml:ns:price-1.1"><cd>`+
		`<name premium="1">foundations.build</name><period unit="y">1</period>`+
		`<createPrice>1500</createPrice><renewPrice>1500</renewPrice></cd></chkData></extension>`)
	c, requests := newScriptedConn(t, avail, price)
	c.Greeting.Extensions = append(c.Greeting.Extensions, ExtPrice)

	res, err := c.CheckDomainExtensions([]string{"foundations.build"}, nil)
	if err != nil {
		t.Fatalf("CheckDomainExtensions: %v", err)
	}
	if len(res.Checks) != 1 || !res.Checks[0].Available {
		t.Errorf("checks = %+v, want foundations.build available", res.Checks)
	}
	if len(res.Charges) != 1 || res.Charges[0].Domain != "foundations.build" || res.Charges[0].Category != "premium" {
		t.Errorf("charges = %+v, want the premium price from the second response", res.Charges)
	}
	c.Conn.Close()
	reqs := requests()
	if len(reqs) != 2 {
		t.Fatalf("got %d requests, want 2", len(reqs))
	}
	wantContains(t, reqs[1], `<price:check xmlns:price="urn:ar:params:xml:ns:price-1.1">`)
}

func TestCheckDomainPriceRequestFails(t *testing.T) {
	avail := eppResponse(1000, `<resData><domain:chkData xmlns:domain="urn:ietf:params:xml:ns:domain-1.0">`+
		`<domain:cd><domain:name avail="1">a.build</domain:name></domain:cd></domain:chkData></resData>`)
	c, _ := newScriptedConn(t, avail, eppResponse(2400, ""))
	c.Greeting.Extensions = append(c.Greeting.Extensions, ExtPrice)
	if _, err := c.CheckDomainExtensions([]string{"a.build"}, nil); err == nil {
		t.Fatal("a failed price request was ignored")
	}
}
