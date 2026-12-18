//go:build integration

package integration

import (
	"strings"
	"testing"
)

// setupTransfer creates xfer.example owned by reg-a and returns sessions for
// the losing (a) and gaining (b) registrars.
func setupTransfer(t *testing.T) (srv *mockServer, a, b connPair) {
	t.Helper()
	srv = newSim(t)
	a = connPair{connect(t, srv, regA)}
	b = connPair{connect(t, srv, regB)}
	createContact(t, a.Conn, "xfer-reg")
	createDomain(t, a.Conn, "xfer.example", "xfer-reg", "xfer-pw-1")
	return srv, a, b
}

func TestTransferApprove(t *testing.T) {
	_, a, b := setupTransfer(t)

	req, err := b.TransferDomain("request", "xfer.example", 1, "y", "xfer-pw-1", nil)
	must(t, err, "request")
	if req.Status != "pending" || req.Domain != "xfer.example" {
		t.Fatalf("request = %+v, want pending xfer.example", req)
	}
	if req.REID != regB || req.ACID != regA {
		t.Errorf("reID/acID = %q/%q, want %q/%q", req.REID, req.ACID, regB, regA)
	}
	if !req.REDate.Equal(clockStart) || req.ACDate.IsZero() {
		t.Errorf("reDate/acDate = %v/%v", req.REDate, req.ACDate)
	}

	info, err := a.DomainInfo("xfer.example", nil)
	must(t, err, "info while pending")
	if !hasStatus(info.Status, "pendingTransfer") {
		t.Errorf("status = %v, want pendingTransfer", info.Status)
	}
	// Changes are blocked while the transfer is pending.
	wantCode(t, a.UpdateDomain("xfer.example", nil, nil, map[string]string{"auth": "x-pw-2"}), 2304)

	// Either side can query.
	q, err := a.TransferDomain("query", "xfer.example", 0, "", "", nil)
	must(t, err, "query by losing registrar")
	if q.Status != "pending" {
		t.Errorf("query status = %q", q.Status)
	}

	ap, err := a.TransferDomain("approve", "xfer.example", 0, "", "", nil)
	must(t, err, "approve")
	if ap.Status != "clientApproved" {
		t.Errorf("approve status = %q, want clientApproved", ap.Status)
	}
	if want := clockStart.AddDate(2, 0, 0); !ap.ExDate.Equal(want) {
		t.Errorf("exDate after transfer = %v, want %v (1y added)", ap.ExDate, want)
	}

	info, err = b.DomainInfo("xfer.example", nil)
	must(t, err, "info by new sponsor")
	if info.ClID != regB {
		t.Errorf("clID after approve = %q, want %q", info.ClID, regB)
	}
	if info.TrDate.IsZero() {
		t.Error("trDate not set after transfer")
	}
	// The old sponsor has lost control.
	wantCode(t, a.DeleteDomain("xfer.example", nil), 2201)
}

func TestTransferRejectAndCancel(t *testing.T) {
	_, a, b := setupTransfer(t)

	_, err := b.TransferDomain("request", "xfer.example", 1, "y", "xfer-pw-1", nil)
	must(t, err, "first request")
	rj, err := a.TransferDomain("reject", "xfer.example", 0, "", "", nil)
	must(t, err, "reject")
	if rj.Status != "clientRejected" {
		t.Errorf("reject status = %q", rj.Status)
	}

	_, err = b.TransferDomain("request", "xfer.example", 1, "y", "xfer-pw-1", nil)
	must(t, err, "second request")
	cn, err := b.TransferDomain("cancel", "xfer.example", 0, "", "", nil)
	must(t, err, "cancel")
	if cn.Status != "clientCancelled" {
		t.Errorf("cancel status = %q", cn.Status)
	}

	info, err := a.DomainInfo("xfer.example", nil)
	must(t, err, "info")
	if info.ClID != regA {
		t.Errorf("clID = %q, want domain to stay with %q", info.ClID, regA)
	}
}

func TestTransferAutoApprovesAfterWindow(t *testing.T) {
	// mock.sh starts the main mock with --transfer-window 120h. The clock is
	// frozen, so other tests' transfers stay pending until they act.
	srv, _, b := setupTransfer(t)
	_, err := b.TransferDomain("request", "xfer.example", 1, "y", "xfer-pw-1", nil)
	must(t, err, "request")

	_, err = srv.AdvanceBy("+6d")
	must(t, err, "advance clock")
	q, err := b.TransferDomain("query", "xfer.example", 0, "", "", nil)
	must(t, err, "query")
	if q.Status != "serverApproved" {
		t.Errorf("status after window = %q, want serverApproved", q.Status)
	}
	info, err := b.DomainInfo("xfer.example", nil)
	must(t, err, "info")
	if info.ClID != regB {
		t.Errorf("clID = %q, want %q", info.ClID, regB)
	}
}

func TestTransferErrors(t *testing.T) {
	srv, a, b := setupTransfer(t)
	c := connPair{connect(t, srv, "reg-c")}

	wantTransfer := func(t *testing.T, p connPair, op, auth string, code int) {
		t.Helper()
		_, err := p.TransferDomain(op, "xfer.example", 1, "y", auth, nil)
		wantCode(t, err, code)
	}

	t.Run("request by current sponsor", func(t *testing.T) { wantTransfer(t, a, "request", "xfer-pw-1", 2106) })
	t.Run("request with wrong authInfo", func(t *testing.T) { wantTransfer(t, b, "request", "wrong-pw", 2202) })
	t.Run("request without authInfo", func(t *testing.T) { wantTransfer(t, b, "request", "", 2003) })
	t.Run("approve with nothing pending", func(t *testing.T) { wantTransfer(t, a, "approve", "", 2301) })
	t.Run("unknown op", func(t *testing.T) { wantTransfer(t, b, "steal", "xfer-pw-1", 2001) })

	_, err := b.TransferDomain("request", "xfer.example", 1, "y", "xfer-pw-1", nil)
	must(t, err, "request")
	t.Run("second request while pending", func(t *testing.T) { wantTransfer(t, c, "request", "xfer-pw-1", 2300) })
	t.Run("approve by unrelated registrar", func(t *testing.T) { wantTransfer(t, c, "approve", "", 2201) })
}

func TestTransferProhibited(t *testing.T) {
	_, a, b := setupTransfer(t)
	must(t, a.UpdateDomain("xfer.example",
		map[string]interface{}{"status": map[string]string{"clientTransferProhibited": ""}}, nil, nil), "lock")
	_, err := b.TransferDomain("request", "xfer.example", 1, "y", "xfer-pw-1", nil)
	wantCode(t, err, 2304)
}

func TestTransferCreatesPollMessages(t *testing.T) {
	_, a, b := setupTransfer(t)

	empty, err := a.PollReq()
	must(t, err, "poll before transfer")
	if empty.Count != 0 {
		t.Fatalf("queue not empty before transfer: %+v", empty)
	}

	_, err = b.TransferDomain("request", "xfer.example", 1, "y", "xfer-pw-1", nil)
	must(t, err, "request")

	msg, err := a.PollReq()
	must(t, err, "poll after transfer request")
	if msg.Count < 1 || msg.ID == "" {
		t.Fatalf("losing registrar got no poll message: %+v", msg)
	}
	if !strings.Contains(strings.ToLower(msg.Message), "transfer") {
		t.Errorf("message = %q, want it to mention the transfer", msg.Message)
	}
}

func TestPollQueue(t *testing.T) {
	srv := newSim(t)
	c := connect(t, srv, regA)

	// Empty queue: 1300 is a success code, so no error and no message.
	res, err := c.PollReq()
	must(t, err, "poll empty")
	if res.Count != 0 || res.ID != "" {
		t.Errorf("empty queue returned %+v", res)
	}

	m1, err := srv.Enqueue(regA, "first message")
	must(t, err, "enqueue 1")
	_, err = srv.AdvanceBy("+1h")
	must(t, err, "advance")
	_, err = srv.Enqueue(regA, "second message")
	must(t, err, "enqueue 2")
	_, err = srv.Enqueue(regB, "for someone else")
	must(t, err, "enqueue other")

	head, err := c.PollReq()
	must(t, err, "poll 1")
	if head.Count != 2 {
		t.Errorf("count = %d, want 2 (reg-b's message must not be visible)", head.Count)
	}
	if head.Message != "first message" {
		t.Errorf("message = %q, want oldest first", head.Message)
	}
	if !head.Date.Equal(clockStart) {
		t.Errorf("qDate = %v, want %v", head.Date, clockStart)
	}
	if head.ID != m1.ID {
		t.Errorf("id = %q, want %q", head.ID, m1.ID)
	}

	// Polling again without ack returns the same head message.
	again, err := c.PollReq()
	must(t, err, "poll again")
	if again.ID != head.ID {
		t.Errorf("unacked poll moved on: %q -> %q", head.ID, again.ID)
	}

	ack, err := c.PollAck(head.ID)
	must(t, err, "ack 1")
	if ack.Count != 1 {
		t.Errorf("count after ack = %d, want 1", ack.Count)
	}

	next, err := c.PollReq()
	must(t, err, "poll 2")
	if next.Message != "second message" {
		t.Errorf("message = %q", next.Message)
	}

	// Acking something other than the head is refused.
	_, err = c.PollAck("999999")
	wantCode(t, err, 2303)

	_, err = c.PollAck(next.ID)
	must(t, err, "ack 2")
	res, err = c.PollReq()
	must(t, err, "poll drained")
	if res.Count != 0 {
		t.Errorf("queue not drained: %+v", res)
	}
}

func TestPollMessageWithXMLSpecialCharacters(t *testing.T) {
	srv := newSim(t)
	c := connect(t, srv, regA)
	const text = `Domain <a&b> "renewed"`
	_, err := srv.Enqueue(regA, text)
	must(t, err, "enqueue")
	msg, err := c.PollReq()
	must(t, err, "poll")
	if msg.Message != text {
		t.Errorf("message = %q, want %q", msg.Message, text)
	}
}
