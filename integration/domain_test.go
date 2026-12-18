//go:build integration

package integration

import (
	"testing"
)

func TestDomainCheckReflectsRegistryState(t *testing.T) {
	srv := newSim(t)
	c := connect(t, srv, regA)
	createContact(t, c, "chk-reg")
	createDomain(t, c, "taken.example", "chk-reg", "dom-pw-1")

	res, err := c.CheckDomain("taken.example", "free.example")
	must(t, err, "check")
	if len(res.Checks) != 2 {
		t.Fatalf("got %d checks, want 2: %+v", len(res.Checks), res.Checks)
	}
	got := map[string]bool{}
	for _, ch := range res.Checks {
		got[ch.Domain] = ch.Available
	}
	if got["taken.example"] {
		t.Error("taken.example reported available")
	}
	if !got["free.example"] {
		t.Error("free.example reported unavailable")
	}
}

func TestDomainLifecycle(t *testing.T) {
	srv := newSim(t)
	c := connect(t, srv, regA)
	createContact(t, c, "life-reg")
	createContact(t, c, "life-adm")

	// create
	cr := createDomain(t, c, "life.example", "life-reg", "dom-pw-1")
	if cr.Domain != "life.example" {
		t.Errorf("create name = %q", cr.Domain)
	}
	if !cr.CrDate.Equal(clockStart) {
		t.Errorf("crDate = %v, want %v", cr.CrDate, clockStart)
	}
	if want := clockStart.AddDate(1, 0, 0); !cr.ExDate.Equal(want) {
		t.Errorf("exDate = %v, want %v", cr.ExDate, want)
	}

	// info
	info, err := c.DomainInfo("life.example", nil)
	must(t, err, "info")
	if info.Domain != "life.example" || info.ClID != regA || info.ID == "" {
		t.Errorf("info = %+v", info)
	}
	if !info.ExDate.Equal(cr.ExDate) {
		t.Errorf("info exDate %v != create exDate %v", info.ExDate, cr.ExDate)
	}
	if !hasStatus(info.Status, "inactive") {
		t.Errorf("domain without nameservers should be inactive, got %v", info.Status)
	}

	// update: add a status and a contact, change the registrant
	err = c.UpdateDomain("life.example",
		map[string]interface{}{
			"status":   map[string]string{"clientHold": "billing"},
			"contacts": map[string]string{"billing": "life-adm"},
		},
		nil,
		map[string]string{"registrant": "life-adm"})
	must(t, err, "update")
	info, err = c.DomainInfo("life.example", nil)
	must(t, err, "info after update")
	if !hasStatus(info.Status, "clientHold") {
		t.Errorf("status after update = %v, want clientHold", info.Status)
	}
	if info.UpID != regA || info.UpDate.IsZero() {
		t.Errorf("upID/upDate not set after update: %+v", info)
	}

	// update: remove the status again
	err = c.UpdateDomain("life.example",
		nil, map[string]interface{}{"status": map[string]string{"clientHold": ""}}, nil)
	must(t, err, "remove status")
	info, err = c.DomainInfo("life.example", nil)
	must(t, err, "info after rem")
	if hasStatus(info.Status, "clientHold") {
		t.Errorf("clientHold still present: %v", info.Status)
	}

	// renew
	rn, err := c.RenewDomain("life.example", info.ExDate, 2, "y", nil)
	must(t, err, "renew")
	if want := info.ExDate.AddDate(2, 0, 0); !rn.ExDate.Equal(want) {
		t.Errorf("renew exDate = %v, want %v", rn.ExDate, want)
	}
	if rn.Domain != "life.example" {
		t.Errorf("renew name = %q", rn.Domain)
	}

	// delete
	must(t, c.DeleteDomain("life.example", nil), "delete")
	_, err = c.DomainInfo("life.example", nil)
	wantCode(t, err, 2303)
	res, err := c.CheckDomain("life.example")
	must(t, err, "check after delete")
	if !res.Checks[0].Available {
		t.Error("deleted domain is not available again")
	}
}

func TestDomainCreateWithNameservers(t *testing.T) {
	srv := newSim(t)
	c := connect(t, srv, regA)
	createContact(t, c, "ns-reg")
	_, err := c.CreateHost("ns1.dns.test", nil, nil)
	must(t, err, "create ns1")
	_, err = c.CreateHost("ns2.dns.test", nil, nil)
	must(t, err, "create ns2")

	createDomain(t, c, "withns.example", "ns-reg", "dom-pw-1", "ns1.dns.test", "ns2.dns.test")
	info, err := c.DomainInfo("withns.example", nil)
	must(t, err, "info")
	if hasStatus(info.Status, "inactive") {
		t.Errorf("domain with nameservers is inactive: %v", info.Status)
	}

	// Swap ns2 for ns3 in one update.
	_, err = c.CreateHost("ns3.dns.test", nil, nil)
	must(t, err, "create ns3")
	err = c.UpdateDomain("withns.example",
		map[string]interface{}{"ns": []string{"ns3.dns.test"}},
		map[string]interface{}{"ns": []string{"ns2.dns.test"}},
		nil)
	must(t, err, "swap nameserver")

	// A host in use by a domain cannot be deleted.
	wantCode(t, c.DeleteHost("ns1.dns.test"), 2305)
	// ns2 is no longer referenced, so it can be.
	must(t, c.DeleteHost("ns2.dns.test"), "delete unreferenced host")
}

func TestDomainCreateWithMonthPeriod(t *testing.T) {
	srv := newSim(t)
	c := connect(t, srv, regA)
	createContact(t, c, "mon-reg")
	res, err := c.CreateDomain("months.example", 18, "m", "dom-pw-1", "mon-reg", nil, nil, nil)
	must(t, err, "create")
	if want := clockStart.AddDate(0, 18, 0); !res.ExDate.Equal(want) {
		t.Errorf("exDate = %v, want %v", res.ExDate, want)
	}
}

func TestDomainErrors(t *testing.T) {
	srv := newSim(t)
	a := connect(t, srv, regA)
	b := connect(t, srv, regB)
	createContact(t, a, "err-reg")
	createDomain(t, a, "owned.example", "err-reg", "dom-pw-1")

	cases := []struct {
		name string
		code int
		run  func() error
	}{
		{"duplicate create", 2302, func() error {
			_, err := a.CreateDomain("owned.example", 1, "y", "x-pw-1", "err-reg", nil, nil, nil)
			return err
		}},
		{"create with unknown registrant", 2303, func() error {
			_, err := a.CreateDomain("orphan.example", 1, "y", "x-pw-1", "no-such-contact", nil, nil, nil)
			return err
		}},
		{"create without registrant", 2003, func() error {
			_, err := a.CreateDomain("noreg.example", 1, "y", "x-pw-1", "", nil, nil, nil)
			return err
		}},
		{"create with period over 10 years", 2306, func() error {
			_, err := a.CreateDomain("long.example", 11, "y", "x-pw-1", "err-reg", nil, nil, nil)
			return err
		}},
		{"create with a single nameserver", 2306, func() error {
			_, err := a.CreateHost("lonely.dns.test", nil, nil)
			if err != nil {
				return err
			}
			_, err = a.CreateDomain("onens.example", 1, "y", "x-pw-1", "err-reg", nil, []string{"lonely.dns.test"}, nil)
			return err
		}},
		{"info on unknown domain", 2303, func() error {
			_, err := a.DomainInfo("missing.example", nil)
			return err
		}},
		{"update on unknown domain", 2303, func() error {
			return a.UpdateDomain("missing.example", nil, nil, map[string]string{"auth": "new-pw-1"})
		}},
		{"update by non-sponsor", 2201, func() error {
			return b.UpdateDomain("owned.example", nil, nil, map[string]string{"auth": "stolen-pw"})
		}},
		{"renew by non-sponsor", 2201, func() error {
			_, err := b.RenewDomain("owned.example", clockStart.AddDate(1, 0, 0), 1, "y", nil)
			return err
		}},
		{"renew with wrong curExpDate", 2306, func() error {
			_, err := a.RenewDomain("owned.example", clockStart.AddDate(3, 0, 0), 1, "y", nil)
			return err
		}},
		{"renew beyond 10 years", 2306, func() error {
			_, err := a.RenewDomain("owned.example", clockStart.AddDate(1, 0, 0), 10, "y", nil)
			return err
		}},
		{"delete by non-sponsor", 2201, func() error {
			return b.DeleteDomain("owned.example", nil)
		}},
		{"delete unknown domain", 2303, func() error {
			return a.DeleteDomain("missing.example", nil)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { wantCode(t, tc.run(), tc.code) })
	}
}

func TestDomainStatusProhibitsOperations(t *testing.T) {
	srv := newSim(t)
	c := connect(t, srv, regA)
	createContact(t, c, "lock-reg")
	createDomain(t, c, "locked.example", "lock-reg", "dom-pw-1")

	must(t, c.UpdateDomain("locked.example",
		map[string]interface{}{"status": map[string]string{
			"clientDeleteProhibited": "", "clientRenewProhibited": "", "clientUpdateProhibited": "",
		}}, nil, nil), "lock")

	wantCode(t, c.DeleteDomain("locked.example", nil), 2304)
	_, err := c.RenewDomain("locked.example", clockStart.AddDate(1, 0, 0), 1, "y", nil)
	wantCode(t, err, 2304)
	wantCode(t, c.UpdateDomain("locked.example", nil, nil, map[string]string{"auth": "new-pw-1"}), 2304)

	// Removing the client prohibition is the one update that is allowed.
	must(t, c.UpdateDomain("locked.example", nil,
		map[string]interface{}{"status": map[string]string{
			"clientDeleteProhibited": "", "clientRenewProhibited": "", "clientUpdateProhibited": "",
		}}, nil), "unlock")
	must(t, c.DeleteDomain("locked.example", nil), "delete after unlock")
}

func TestDomainServerHold(t *testing.T) {
	srv := newSim(t)
	c := connect(t, srv, regA)
	createContact(t, c, "hold-reg")
	createDomain(t, c, "held.example", "hold-reg", "dom-pw-1")

	must(t, srv.SetServerStatus(regA, "held.example", "serverUpdateProhibited"), "set server status")
	info, err := c.DomainInfo("held.example", nil)
	must(t, err, "info")
	if !hasStatus(info.Status, "serverUpdateProhibited") {
		t.Fatalf("status = %v, want serverUpdateProhibited", info.Status)
	}
	wantCode(t, c.UpdateDomain("held.example", nil, nil, map[string]string{"auth": "new-pw-1"}), 2304)

	// A client cannot remove a server status itself.
	wantCode(t, c.UpdateDomain("held.example", nil,
		map[string]interface{}{"status": map[string]string{"serverUpdateProhibited": ""}}, nil), 2304)

	must(t, srv.ClearServerStatus(regA, "held.example", "serverUpdateProhibited"), "clear server status")
	must(t, c.UpdateDomain("held.example", nil, nil, map[string]string{"auth": "new-pw-1"}), "update after clear")
}

func TestDomainInfoTimestampsFollowVirtualClock(t *testing.T) {
	srv := newSim(t)
	c := connect(t, srv, regA)
	createContact(t, c, "clk-reg")
	createDomain(t, c, "clock.example", "clk-reg", "dom-pw-1")

	later, err := srv.AdvanceBy("+40d")
	must(t, err, "advance clock")
	must(t, c.UpdateDomain("clock.example", nil, nil, map[string]string{"auth": "new-pw-1"}), "update")

	info, err := c.DomainInfo("clock.example", nil)
	must(t, err, "info")
	if !info.CrDate.Equal(clockStart) {
		t.Errorf("crDate = %v, want %v", info.CrDate, clockStart)
	}
	if !info.UpDate.Equal(later) {
		t.Errorf("upDate = %v, want %v", info.UpDate, later)
	}
}

func TestIDNDomainRoundTrip(t *testing.T) {
	srv := newSim(t)
	c := connect(t, srv, regA)
	createContact(t, c, "idn-reg")
	// A-label for "bücher.example".
	createDomain(t, c, "xn--bcher-kva.example", "idn-reg", "dom-pw-1")
	info, err := c.DomainInfo("xn--bcher-kva.example", nil)
	must(t, err, "info")
	if info.Domain != "xn--bcher-kva.example" {
		t.Errorf("name = %q", info.Domain)
	}
}

func TestAuthInfoWithXMLSpecialCharacters(t *testing.T) {
	srv := newSim(t)
	a := connect(t, srv, regA)
	b := connect(t, srv, regB)
	createContact(t, a, "esc-reg")
	// The client must escape these; a raw "<" or "&" would be a syntax error.
	const pw = `p<w>&"'1`
	createDomain(t, a, "escape.example", "esc-reg", pw)

	_, err := b.TransferDomain("request", "escape.example", 1, "y", pw, nil)
	must(t, err, "transfer with escaped authInfo")
}
