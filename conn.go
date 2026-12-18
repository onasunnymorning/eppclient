package epp

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

// IgnoreEOF returns err unless err == io.EOF,
// in which case it returns nil.
func IgnoreEOF(err error) error {
	if err == io.EOF {
		return nil
	}
	return err
}

// DefaultMaxResponseSize is the largest EPP response, in bytes, that a Conn
// accepts when its MaxResponseSize is 0.
const DefaultMaxResponseSize = 16 << 20 // 16 MiB

// ErrResponseTooLarge is returned when the server announces a response larger
// than the connection's limit. The connection is unusable afterwards, because
// the rest of the oversized frame is still unread.
var ErrResponseTooLarge = errors.New("epp: response exceeds the maximum size")

// Conn represents a single connection to an EPP server.
// Each command holds the connection from sending its request until its
// response has been read, so a Conn is safe for concurrent use: concurrent
// commands are sent one after another and each gets its own response.
type Conn struct {
	// Conn is the underlying net.Conn (usually a TLS connection).
	net.Conn

	// Timeout defines the timeout for network operations.
	// It must be set at initialization. Changing it after
	// a connection is already opened will have no effect.
	Timeout time.Duration

	// MaxResponseSize limits the size in bytes of a single response, so that
	// a broken or hostile server cannot make the client allocate an
	// arbitrarily large buffer. 0 means DefaultMaxResponseSize. The greeting
	// read by NewConn always uses DefaultMaxResponseSize.
	MaxResponseSize int64

	// m protects Greeting.
	m sync.Mutex

	// Greeting holds the last received greeting message from the server,
	// indicating server name, status, data policy and capabilities.
	//
	// Deprecated: This field is written to upon opening a new EPP connection and should not be modified.
	Greeting

	// mCmd serializes whole commands (request write plus response read).
	// It is taken before mWrite and mRead.
	mCmd sync.Mutex

	// mRead synchronizes connection reads.
	mRead sync.Mutex

	// mWrite synchronizes connection writes.
	mWrite sync.Mutex

	closeOnce sync.Once
}

// closeTimeout bounds the logout that Close sends when Timeout is 0, so that
// Close cannot block forever on a server that never answers.
var closeTimeout = 10 * time.Second

// NewConn initializes an epp.Conn from a net.Conn and performs the EPP
// handshake. It reads and stores the initial EPP <greeting> message.
// https://tools.ietf.org/html/rfc5730#section-2.4
func NewConn(conn net.Conn) (*Conn, error) {
	return NewTimeoutConn(conn, 0)
}

// NewTimeoutConn initializes an epp.Conn like NewConn, limiting the duration of network
// operations on conn using Set(Read|Write)Deadline.
func NewTimeoutConn(conn net.Conn, timeout time.Duration) (*Conn, error) {
	c := &Conn{
		Conn:    conn,
		Timeout: timeout,
	}
	g, err := c.readGreeting()
	if err == nil {
		c.m.Lock()
		c.Greeting = g
		c.m.Unlock()
	}
	return c, err
}

// Close sends an EPP <logout> command and closes the connection c.
// The logout is bounded by Timeout, or by 10 seconds when Timeout is 0, and a
// command still waiting for its response fails once that deadline passes.
// Close is safe to call more than once and from several goroutines; every
// call after the first returns net.ErrClosed.
func (c *Conn) Close() error {
	err := net.ErrClosed
	c.closeOnce.Do(func() {
		t := c.Timeout
		if t <= 0 {
			t = closeTimeout
		}
		c.Conn.SetDeadline(time.Now().Add(t))
		c.Logout()
		err = c.Conn.Close()
	})
	return err
}

// writeRequest writes a single EPP request (x) for writing on c.
// writeRequest can be called from multiple goroutines.
func (c *Conn) writeRequest(x []byte) error {
	c.mWrite.Lock()
	defer c.mWrite.Unlock()
	if c.Timeout > 0 {
		c.Conn.SetWriteDeadline(time.Now().Add(c.Timeout))
	}
	return writeDataUnit(c.Conn, x)
}

// exchange sends the request x and reads its response, holding the command
// lock for both so that concurrent commands cannot receive each other's
// responses.
func (c *Conn) exchange(x []byte) (*Response, error) {
	c.mCmd.Lock()
	defer c.mCmd.Unlock()
	if err := c.writeRequest(x); err != nil {
		return nil, err
	}
	return c.readResponse()
}

// readResponse dequeues and returns a EPP response from c.
// It returns an error if the EPP response contains an error Result.
// readResponse can be called from multiple goroutines.
func (c *Conn) readResponse() (*Response, error) {
	body, err := c.readDataUnit()
	if err != nil {
		return nil, err
	}

	res := &Response{}
	// Decode from the body
	err = IgnoreEOF(scanResponse.Scan(xml.NewDecoder(bytes.NewReader(body)), res))
	if err != nil {
		return res, err
	}
	if res.Result.IsError() {
		return res, &res.Result
	}
	return res, err
}

// Raw writes xml to the connection and returns the raw response bytes.
func (c *Conn) Raw(xml []byte) ([]byte, error) {
	c.mCmd.Lock()
	defer c.mCmd.Unlock()
	err := c.writeRequest(xml)
	if err != nil {
		return nil, err
	}
	return c.readDataUnit()
}

// ReadRaw reads a single EPP data unit from c and returns the raw bytes.
// It does not take part in command ordering: calling it while other
// goroutines run commands on c can consume one of their responses.
func (c *Conn) ReadRaw() ([]byte, error) {
	return c.readDataUnit()
}

// readDataUnit reads one complete EPP data unit from c, enforcing the
// timeout and the response size limit.
func (c *Conn) readDataUnit() ([]byte, error) {
	c.mRead.Lock()
	defer c.mRead.Unlock()
	if c.Timeout > 0 {
		c.Conn.SetReadDeadline(time.Now().Add(c.Timeout))
	}
	n, err := readDataUnitHeader(c.Conn)
	if err != nil {
		return nil, err
	}
	limit := c.MaxResponseSize
	if limit <= 0 {
		limit = DefaultMaxResponseSize
	}
	if int64(n) > limit {
		return nil, fmt.Errorf("%w: server announced %d bytes, limit is %d", ErrResponseTooLarge, n, limit)
	}

	// Read the entire body
	body := make([]byte, n)
	_, err = io.ReadFull(c.Conn, body)
	if err != nil {
		return nil, err
	}

	logXML("RESPONSE", body)
	return body, nil
}

// writeDataUnit writes x to w.
// Bytes written are prefixed with 32-bit header specifying the total size
// of the data unit (message + 4 byte header), in network (big-endian) order.
// http://www.ietf.org/rfc/rfc4934.txt
func writeDataUnit(w io.Writer, x []byte) error {
	logXML("REQUEST", x)
	s := uint32(4 + len(x))
	err := binary.Write(w, binary.BigEndian, s)
	if err != nil {
		return err
	}
	_, err = w.Write(x)
	return err
}

// readDataUnitHeader reads a single EPP data unit header from r, returning the payload size or an error.
// An EPP data unit is prefixed with 32-bit header specifying the total size
// of the data unit (message + 4 byte header), in network (big-endian) order.
// http://www.ietf.org/rfc/rfc4934.txt
func readDataUnitHeader(r io.Reader) (uint32, error) {
	var n uint32
	err := binary.Read(r, binary.BigEndian, &n)
	if err != nil {
		return 0, err
	}
	if n < 4 {
		return 0, io.ErrUnexpectedEOF
	}
	// https://tools.ietf.org/html/rfc5734#section-4
	return n - 4, err
}
