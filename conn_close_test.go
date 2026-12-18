package epp

import (
	"errors"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"
)

// logoutResponse is a minimal 1500 reply to <logout>.
const logoutResponse = `<?xml version="1.0" encoding="UTF-8"?><epp xmlns="urn:ietf:params:xml:ns:epp-1.0"><response><result code="1500"><msg>ending session</msg></result></response></epp>`

// TestConcurrentClose: Close from many goroutines at once must not panic;
// exactly one call does the work and the rest get net.ErrClosed.
func TestConcurrentClose(t *testing.T) {
	nc := fakeServer(t, func(srv net.Conn) {
		if writeDataUnit(srv, []byte(testXMLGreeting)) != nil {
			return
		}
		for readRequest(srv) == nil { // answer every logout until the client hangs up
			if writeDataUnit(srv, []byte(logoutResponse)) != nil {
				return
			}
		}
	})
	c, err := NewTimeoutConn(nc, 5*time.Second)
	if err != nil {
		t.Fatalf("NewConn: %v", err)
	}

	const n = 8
	errs := make(chan error, n)
	var start sync.WaitGroup
	start.Add(1)
	for range n {
		go func() {
			defer func() {
				if r := recover(); r != nil {
					errs <- fmt.Errorf("panic: %v", r)
				}
			}()
			start.Wait()
			errs <- c.Close()
		}()
	}
	start.Done()

	var ok, closed int
	for range n {
		switch err := <-errs; {
		case err == nil:
			ok++
		case errors.Is(err, net.ErrClosed):
			closed++
		default:
			t.Errorf("Close: %v", err)
		}
	}
	if ok != 1 || closed != n-1 {
		t.Errorf("got %d successful and %d ErrClosed Close calls, want 1 and %d", ok, closed, n-1)
	}
}

// silentAfterGreeting is a server that greets and then never answers anything.
func silentAfterGreeting(srv net.Conn) {
	if writeDataUnit(srv, []byte(testXMLGreeting)) != nil {
		return
	}
	for readRequest(srv) == nil {
	}
}

// TestCloseWithoutTimeoutDoesNotHang: with Timeout 0, Close must still
// return when the server never answers the logout.
func TestCloseWithoutTimeoutDoesNotHang(t *testing.T) {
	defer func(d time.Duration) { closeTimeout = d }(closeTimeout)
	closeTimeout = 200 * time.Millisecond

	c, err := NewConn(fakeServer(t, silentAfterGreeting))
	if err != nil {
		t.Fatalf("NewConn: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- c.Close() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close blocked on a server that never answers logout")
	}
}

// TestCloseUnblocksStuckCommand: with Timeout 0, a command waiting forever
// for a response must fail once Close is called, and Close must return.
func TestCloseUnblocksStuckCommand(t *testing.T) {
	defer func(d time.Duration) { closeTimeout = d }(closeTimeout)
	closeTimeout = 200 * time.Millisecond

	c, err := NewConn(fakeServer(t, silentAfterGreeting))
	if err != nil {
		t.Fatalf("NewConn: %v", err)
	}
	cmd := make(chan error, 1)
	go func() {
		_, err := c.CheckDomain("example.com")
		cmd <- err
	}()
	time.Sleep(50 * time.Millisecond) // let the command start waiting

	closed := make(chan error, 1)
	go func() { closed <- c.Close() }()
	for name, ch := range map[string]chan error{"command": cmd, "Close": closed} {
		select {
		case err := <-ch:
			if name == "command" && err == nil {
				t.Error("stuck command succeeded")
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s still blocked after Close", name)
		}
	}
}
