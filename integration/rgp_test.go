//go:build integration

package integration

import (
	"testing"
)

func TestDeleteWithRGPEntersRedemption(t *testing.T) {
	srv := rgpSim(t)
	c := connect(t, srv, regA)
	createContact(t, c, "rgp-reg")
	createDomain(t, c, "redeem.example", "rgp-reg", "dom-pw-1")

	// 1001 (action pending) is a success code, so DeleteDomain returns nil.
	must(t, c.DeleteDomain("redeem.example", nil), "delete")

	info, err := c.DomainInfo("redeem.example", nil)
	must(t, err, "info in redemption")
	if !hasStatus(info.Status, "pendingDelete") {
		t.Errorf("status = %v, want pendingDelete", info.Status)
	}
	// The name is not available while in redemption.
	res, err := c.CheckDomain("redeem.example")
	must(t, err, "check")
	if res.Checks[0].Available {
		t.Error("domain in redemption reported available")
	}
	// No updates on a pendingDelete domain.
	wantCode(t, c.UpdateDomain("redeem.example", nil, nil, map[string]string{"auth": "x-pw-2"}), 2304)

	_, err = c.RestoreDomain("redeem.example", nil)
	must(t, err, "restore request")

	// Restoring twice is not allowed: the domain is now pendingRestore.
	_, err = c.RestoreDomain("redeem.example", nil)
	wantCode(t, err, 2304)
}

func TestRestoreErrors(t *testing.T) {
	srv := rgpSim(t)
	a := connect(t, srv, regA)
	b := connect(t, srv, regB)
	createContact(t, a, "rgp-err")
	createDomain(t, a, "active.example", "rgp-err", "dom-pw-1")
	createDomain(t, a, "gone.example", "rgp-err", "dom-pw-1")
	must(t, a.DeleteDomain("gone.example", nil), "delete")

	t.Run("unknown domain", func(t *testing.T) {
		_, err := a.RestoreDomain("never.example", nil)
		wantCode(t, err, 2303)
	})
	t.Run("domain not in redemption", func(t *testing.T) {
		_, err := a.RestoreDomain("active.example", nil)
		wantCode(t, err, 2304)
	})
	t.Run("non-sponsor", func(t *testing.T) {
		_, err := b.RestoreDomain("gone.example", nil)
		wantCode(t, err, 2201)
	})
}

func TestRedemptionExpiresAndPurges(t *testing.T) {
	srv := rgpSim(t)
	c := connect(t, srv, regA)
	createContact(t, c, "purge-reg")
	createDomain(t, c, "purge.example", "purge-reg", "dom-pw-1")
	must(t, c.DeleteDomain("purge.example", nil), "delete")

	// 30d redemption + 5d pendingDelete, then the name is released.
	_, err := srv.AdvanceBy("+36d")
	must(t, err, "advance clock")
	_, err = c.RestoreDomain("purge.example", nil)
	wantCode(t, err, 2303)
	res, err := c.CheckDomain("purge.example")
	must(t, err, "check")
	if !res.Checks[0].Available {
		t.Error("purged domain is not available")
	}
}
