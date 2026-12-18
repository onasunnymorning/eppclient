package epp

import (
	"encoding/binary"
	"io"
	"net"
	"runtime"
	"strconv"
	"testing"
)

// fakeServer returns the client end of an in-memory connection whose server
// end runs serve. The server end is closed when the test ends, which also
// unblocks a serve that is stuck writing.
func fakeServer(t *testing.T, serve func(srv net.Conn)) net.Conn {
	t.Helper()
	client, srv := net.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		serve(srv)
	}()
	t.Cleanup(func() {
		srv.Close()
		client.Close()
		<-done
	})
	return client
}

// writeHeader writes a raw EPP length header claiming total bytes (header
// included), without any body.
func writeHeader(conn net.Conn, total uint32) {
	binary.Write(conn, binary.BigEndian, total)
}

// readRequest consumes one framed request from the client.
func readRequest(conn net.Conn) error {
	n, err := readDataUnitHeader(conn)
	if err != nil {
		return err
	}
	_, err = conn.Read(make([]byte, n))
	return err
}

// allocatedDuring returns how many bytes the process allocated while f ran.
func allocatedDuring(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// eppResponse builds a response with the given result code and optional
// resData/extra XML placed after the result.
func eppResponse(code int, extra string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><epp xmlns="urn:ietf:params:xml:ns:epp-1.0"><response>` +
		`<result code="` + strconv.Itoa(code) + `"><msg>result ` + strconv.Itoa(code) + `</msg></result>` +
		extra + `</response></epp>`
}

// scriptedServer greets, then answers the i-th request with replies[i]. It
// returns the client end and a function that waits for the server and
// returns the requests it received.
func scriptedServer(t *testing.T, replies ...string) (net.Conn, func() []string) {
	t.Helper()
	var reqs []string
	done := make(chan struct{})
	nc := fakeServer(t, func(srv net.Conn) {
		defer close(done)
		if writeDataUnit(srv, []byte(testXMLGreeting)) != nil {
			return
		}
		for _, reply := range replies {
			n, err := readDataUnitHeader(srv)
			if err != nil {
				return
			}
			body := make([]byte, n)
			if _, err := io.ReadFull(srv, body); err != nil {
				return
			}
			reqs = append(reqs, string(body))
			if writeDataUnit(srv, []byte(reply)) != nil {
				return
			}
		}
	})
	return nc, func() []string {
		<-done
		return reqs
	}
}

// fakeTCPServer is like fakeServer but over loopback TCP. Unlike net.Pipe,
// TCP buffers writes, so a client can have several requests in flight; tests
// of request/response ordering need that.
func fakeTCPServer(t *testing.T, serve func(srv net.Conn)) net.Conn {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	done := make(chan struct{})
	var srv net.Conn
	go func() {
		defer close(done)
		var err error
		if srv, err = ln.Accept(); err != nil {
			return
		}
		serve(srv)
	}()
	client, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() {
		client.Close()
		ln.Close()
		<-done
		if srv != nil {
			srv.Close()
		}
	})
	return client
}
