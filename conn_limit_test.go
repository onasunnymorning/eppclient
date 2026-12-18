package epp

import (
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

// TestHugeGreetingHeaderIsRejected: a server that announces a ~4 GiB greeting
// must not make NewConn allocate a buffer of that size or wait for the body.
func TestHugeGreetingHeaderIsRejected(t *testing.T) {
	nc := fakeServer(t, func(srv net.Conn) { writeHeader(srv, 0xFFFFFFFF) })

	var err error
	start := time.Now()
	alloc := allocatedDuring(func() { _, err = NewTimeoutConn(nc, 5*time.Second) })

	if !errors.Is(err, ErrResponseTooLarge) {
		t.Fatalf("NewConn err = %v, want ErrResponseTooLarge", err)
	}
	if !strings.Contains(err.Error(), "4294967291") {
		t.Errorf("error %q does not name the announced size", err)
	}
	if alloc > 64<<20 {
		t.Errorf("NewConn allocated %d bytes for a bogus header", alloc)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("NewConn took %v; it waited for a body it should have refused", d)
	}
}

// TestHugeResponseHeaderIsRejected: the same for a response to a command, on
// a session that started normally.
func TestHugeResponseHeaderIsRejected(t *testing.T) {
	nc := fakeServer(t, func(srv net.Conn) {
		if writeDataUnit(srv, []byte(testXMLGreeting)) != nil || readRequest(srv) != nil {
			return
		}
		writeHeader(srv, 0xFFFFFFFF)
	})
	c, err := NewTimeoutConn(nc, 5*time.Second)
	if err != nil {
		t.Fatalf("NewConn: %v", err)
	}

	alloc := allocatedDuring(func() { _, err = c.CheckDomain("example.com") })
	if !errors.Is(err, ErrResponseTooLarge) {
		t.Fatalf("CheckDomain err = %v, want ErrResponseTooLarge", err)
	}
	if alloc > 64<<20 {
		t.Errorf("CheckDomain allocated %d bytes for a bogus header", alloc)
	}
}

// TestHugeRawResponseHeaderIsRejected: Raw and ReadRaw enforce the limit too.
func TestHugeRawResponseHeaderIsRejected(t *testing.T) {
	nc := fakeServer(t, func(srv net.Conn) {
		if writeDataUnit(srv, []byte(testXMLGreeting)) != nil || readRequest(srv) != nil {
			return
		}
		writeHeader(srv, 0xFFFFFFFF)
	})
	c, err := NewTimeoutConn(nc, 5*time.Second)
	if err != nil {
		t.Fatalf("NewConn: %v", err)
	}
	_, err = c.Raw([]byte(xmlHello))
	if !errors.Is(err, ErrResponseTooLarge) {
		t.Fatalf("Raw err = %v, want ErrResponseTooLarge", err)
	}
}

// TestMaxResponseSizeBoundary: a response exactly at MaxResponseSize is
// accepted and one byte more is refused.
func TestMaxResponseSizeBoundary(t *testing.T) {
	body := []byte(`<?xml version="1.0" encoding="UTF-8"?><epp xmlns="urn:ietf:params:xml:ns:epp-1.0"><response><result code="1000"><msg>ok</msg></result></response></epp>`)
	limit := int64(len(body))

	nc := fakeServer(t, func(srv net.Conn) {
		if writeDataUnit(srv, []byte(testXMLGreeting)) != nil {
			return
		}
		// First command: exactly at the limit.
		if readRequest(srv) != nil || writeDataUnit(srv, body) != nil {
			return
		}
		// Second command: one byte over (only the header is sent).
		if readRequest(srv) != nil {
			return
		}
		writeHeader(srv, uint32(4+limit+1))
	})
	c, err := NewTimeoutConn(nc, 5*time.Second)
	if err != nil {
		t.Fatalf("NewConn: %v", err)
	}
	c.MaxResponseSize = limit

	if _, err := c.Raw([]byte(xmlHello)); err != nil {
		t.Fatalf("response of exactly MaxResponseSize bytes refused: %v", err)
	}
	if _, err := c.Raw([]byte(xmlHello)); !errors.Is(err, ErrResponseTooLarge) {
		t.Fatalf("response of MaxResponseSize+1 bytes: err = %v, want ErrResponseTooLarge", err)
	}
}

// TestHeaderSmallerThanItselfIsRejected: a length below 4 cannot even cover
// the header and must be reported, not wrapped around to a huge size.
func TestHeaderSmallerThanItselfIsRejected(t *testing.T) {
	for _, total := range []uint32{0, 1, 3} {
		nc := fakeServer(t, func(srv net.Conn) { writeHeader(srv, total) })
		if _, err := NewTimeoutConn(nc, 2*time.Second); err == nil {
			t.Errorf("header length %d accepted", total)
		}
	}
}
