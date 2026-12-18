//go:build integration

package integration

import (
	"testing"

	epp "github.com/onasunnymorning/eppclient"
)

func TestContactLifecycle(t *testing.T) {
	srv := newSim(t)
	c := connect(t, srv, regA)

	res, err := c.CreateContact("ct-life", "life@example.com", testPostal, "+49.301234567", "contact-pw-1", nil)
	must(t, err, "create")
	if res.ID != "ct-life" {
		t.Errorf("create id = %q", res.ID)
	}
	if !res.CrDate.Equal(clockStart) {
		t.Errorf("create crDate = %v, want %v", res.CrDate, clockStart)
	}

	info, err := c.ContactInfo("ct-life", "", nil)
	must(t, err, "info")
	if info.ID != "ct-life" || info.ROID == "" {
		t.Errorf("info id/roid = %q/%q", info.ID, info.ROID)
	}
	if info.Email != "life@example.com" {
		t.Errorf("email = %q", info.Email)
	}
	if !info.CrDate.Equal(clockStart) {
		t.Errorf("crDate = %v", info.CrDate)
	}
	if !hasStatus(info.Status, "ok") {
		t.Errorf("status = %v, want ok", info.Status)
	}

	// update: change email and voice, add a client status
	err = c.UpdateContact("ct-life",
		map[string]interface{}{"status": map[string]string{"clientDeleteProhibited": ""}},
		nil,
		map[string]interface{}{"email": "new@example.com", "voice": "+49.309999999"})
	must(t, err, "update")
	info, err = c.ContactInfo("ct-life", "", nil)
	must(t, err, "info after update")
	if info.Email != "new@example.com" {
		t.Errorf("email after update = %q", info.Email)
	}
	if !hasStatus(info.Status, "clientDeleteProhibited") {
		t.Errorf("status after update = %v", info.Status)
	}
	wantCode(t, c.DeleteContact("ct-life", nil), 2304)

	must(t, c.UpdateContact("ct-life", nil,
		map[string]interface{}{"status": map[string]string{"clientDeleteProhibited": ""}}, nil), "unlock")
	must(t, c.DeleteContact("ct-life", nil), "delete")
	_, err = c.ContactInfo("ct-life", "", nil)
	wantCode(t, err, 2303)
}

// TestContactInfoParsesAllFields checks every ContactInfoResponse field the
// server returns. The simulator sends postalInfo, voice, clID, crID and upID,
// so each must come back populated.
func TestContactInfoParsesAllFields(t *testing.T) {
	srv := newSim(t)
	c := connect(t, srv, regA)
	createContact(t, c, "ct-full")
	must(t, c.UpdateContact("ct-full", nil, nil, map[string]interface{}{"email": "full@example.com"}), "update")

	info, err := c.ContactInfo("ct-full", "", nil)
	must(t, err, "info")

	if info.Voice != "+49.301234567" {
		t.Errorf("Voice = %q, want +49.301234567", info.Voice)
	}
	if info.ClID != regA {
		t.Errorf("ClID = %q, want %q", info.ClID, regA)
	}
	if info.CrID != regA {
		t.Errorf("CrID = %q, want %q", info.CrID, regA)
	}
	if info.UpID != regA {
		t.Errorf("UpID = %q, want %q", info.UpID, regA)
	}
	if info.UpDate.IsZero() {
		t.Error("UpDate is zero after an update")
	}
	if len(info.Postal) != 1 {
		t.Fatalf("Postal = %+v, want one entry", info.Postal)
	}
	if got := info.Postal[0]; got != testPostal {
		t.Errorf("Postal[0] = %+v, want %+v", got, testPostal)
	}
}

func TestContactUpdatePostalInfo(t *testing.T) {
	srv := newSim(t)
	c := connect(t, srv, regA)
	createContact(t, c, "ct-move")

	moved := epp.PostalInfo{Name: "Max Mustermann", Street: "Ring 2", City: "Wien", PC: "1010", CC: "AT"}
	must(t, c.UpdateContact("ct-move", nil, nil, map[string]interface{}{"postal": moved}), "update postal")

	info, err := c.ContactInfo("ct-move", "", nil)
	must(t, err, "info")
	// Only the fields sent are compared: the mock keeps an org that the
	// update leaves out.
	if len(info.Postal) != 1 {
		t.Fatalf("postalInfo after update = %+v, want one entry", info.Postal)
	}
	got := info.Postal[0]
	if got.Name != moved.Name || got.Street != moved.Street || got.City != moved.City || got.PC != moved.PC || got.CC != moved.CC {
		t.Fatalf("postalInfo after update = %+v, want %+v", got, moved)
	}
}

func TestContactErrors(t *testing.T) {
	srv := newSim(t)
	a := connect(t, srv, regA)
	b := connect(t, srv, regB)
	createContact(t, a, "ct-err")

	cases := []struct {
		name string
		code int
		run  func() error
	}{
		{"duplicate id", 2302, func() error {
			_, err := a.CreateContact("ct-err", "x@example.com", testPostal, "", "pw-123", nil)
			return err
		}},
		{"id too short", 2005, func() error {
			_, err := a.CreateContact("ab", "x@example.com", testPostal, "", "pw-123", nil)
			return err
		}},
		{"email without @", 2005, func() error {
			_, err := a.CreateContact("ct-bad-mail", "not-an-email", testPostal, "", "pw-123", nil)
			return err
		}},
		{"voice not in +CC.number form", 2005, func() error {
			_, err := a.CreateContact("ct-bad-voice", "x@example.com", testPostal, "030 1234567", "pw-123", nil)
			return err
		}},
		{"country code not two letters", 2005, func() error {
			pi := testPostal
			pi.CC = "DEU"
			_, err := a.CreateContact("ct-bad-cc", "x@example.com", pi, "", "pw-123", nil)
			return err
		}},
		{"missing city", 2003, func() error {
			pi := testPostal
			pi.City = ""
			_, err := a.CreateContact("ct-no-city", "x@example.com", pi, "", "pw-123", nil)
			return err
		}},
		{"info by non-sponsor with wrong authInfo", 2202, func() error {
			_, err := b.ContactInfo("ct-err", "wrong-pw", nil)
			return err
		}},
		{"update by non-sponsor", 2201, func() error {
			return b.UpdateContact("ct-err", nil, nil, map[string]interface{}{"email": "evil@example.com"})
		}},
		{"delete by non-sponsor", 2201, func() error {
			return b.DeleteContact("ct-err", nil)
		}},
		{"delete unknown", 2303, func() error {
			return a.DeleteContact("ct-missing", nil)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { wantCode(t, tc.run(), tc.code) })
	}
}

func TestContactInfoByNonSponsorWithAuthInfo(t *testing.T) {
	srv := newSim(t)
	a := connect(t, srv, regA)
	b := connect(t, srv, regB)
	createContact(t, a, "ct-shared") // authInfo contact-pw-1

	info, err := b.ContactInfo("ct-shared", "contact-pw-1", nil)
	must(t, err, "info with authInfo")
	if info.ID != "ct-shared" {
		t.Errorf("id = %q", info.ID)
	}
}

func TestContactLinkedToDomainCannotBeDeleted(t *testing.T) {
	srv := newSim(t)
	c := connect(t, srv, regA)
	createContact(t, c, "ct-linked")
	createDomain(t, c, "linked.example", "ct-linked", "dom-pw-1")

	info, err := c.ContactInfo("ct-linked", "", nil)
	must(t, err, "info")
	if !hasStatus(info.Status, "linked") {
		t.Errorf("status = %v, want linked", info.Status)
	}
	wantCode(t, c.DeleteContact("ct-linked", nil), 2305)

	must(t, c.DeleteDomain("linked.example", nil), "delete domain")
	must(t, c.DeleteContact("ct-linked", nil), "delete contact once unlinked")
}

func TestHostLifecycle(t *testing.T) {
	srv := newSim(t)
	c := connect(t, srv, regA)
	createContact(t, c, "host-reg")
	createDomain(t, c, "parent.example", "host-reg", "dom-pw-1")

	// Subordinate host: needs glue addresses.
	res, err := c.CreateHost("ns1.parent.example", []string{"192.0.2.1"}, []string{"2001:db8::1"})
	must(t, err, "create subordinate host")
	if res.Host != "ns1.parent.example" {
		t.Errorf("create name = %q", res.Host)
	}
	if !res.CrDate.Equal(clockStart) {
		t.Errorf("create crDate = %v", res.CrDate)
	}

	// Add an address and remove another.
	must(t, c.UpdateHost("ns1.parent.example",
		map[string]interface{}{"ips": []string{"192.0.2.2"}},
		map[string]interface{}{"v6": []string{"2001:db8::1"}},
		nil), "update addresses")

	// Rename the host within the same parent domain.
	must(t, c.UpdateHost("ns1.parent.example", nil, nil,
		map[string]interface{}{"name": "ns-a.parent.example"}), "rename")

	// The parent domain cannot be deleted while it has a subordinate host.
	wantCode(t, c.DeleteDomain("parent.example", nil), 2305)

	must(t, c.DeleteHost("ns-a.parent.example"), "delete host")
	wantCode(t, c.DeleteHost("ns-a.parent.example"), 2303)
	must(t, c.DeleteDomain("parent.example", nil), "delete parent once host is gone")
}

func TestHostErrors(t *testing.T) {
	srv := newSim(t)
	a := connect(t, srv, regA)
	b := connect(t, srv, regB)
	createContact(t, a, "herr-reg")
	createDomain(t, a, "hosts.example", "herr-reg", "dom-pw-1")
	_, err := a.CreateHost("ns1.hosts.example", []string{"192.0.2.10"}, nil)
	must(t, err, "seed host")

	cases := []struct {
		name string
		code int
		run  func() error
	}{
		{"duplicate host", 2302, func() error {
			_, err := a.CreateHost("ns1.hosts.example", []string{"192.0.2.11"}, nil)
			return err
		}},
		{"subordinate host without address", 2003, func() error {
			_, err := a.CreateHost("ns2.hosts.example", nil, nil)
			return err
		}},
		{"invalid IPv4 address", 2005, func() error {
			_, err := a.CreateHost("ns3.hosts.example", []string{"999.1.1.1"}, nil)
			return err
		}},
		{"IPv6 address sent as v4", 2005, func() error {
			_, err := a.CreateHost("ns4.hosts.example", []string{"2001:db8::2"}, nil)
			return err
		}},
		{"host under a served zone with no parent domain", 2303, func() error {
			_, err := a.CreateHost("ns1.nonexistent.example", []string{"192.0.2.12"}, nil)
			return err
		}},
		{"subordinate host by non-sponsor of parent", 2201, func() error {
			_, err := b.CreateHost("ns9.hosts.example", []string{"192.0.2.13"}, nil)
			return err
		}},
		{"remove last address of subordinate host", 2305, func() error {
			return a.UpdateHost("ns1.hosts.example", nil, map[string]interface{}{"ips": []string{"192.0.2.10"}}, nil)
		}},
		{"update by non-sponsor", 2201, func() error {
			return b.UpdateHost("ns1.hosts.example", map[string]interface{}{"ips": []string{"192.0.2.14"}}, nil, nil)
		}},
		{"delete by non-sponsor", 2201, func() error {
			return b.DeleteHost("ns1.hosts.example")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { wantCode(t, tc.run(), tc.code) })
	}
}
