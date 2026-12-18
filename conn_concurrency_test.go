package epp

import (
	"fmt"
	"io"
	"net"
	"regexp"
	"sync"
	"testing"
	"time"
)

var domainNameRE = regexp.MustCompile(`<domain:name[^>]*>([^<]+)</domain:name>`)

// echoInfoServer greets, then answers every domain:info request with infData
// naming the domain that was asked for, in the order requests arrive.
func echoInfoServer(srv net.Conn) {
	if writeDataUnit(srv, []byte(testXMLGreeting)) != nil {
		return
	}
	for {
		n, err := readDataUnitHeader(srv)
		if err != nil {
			return
		}
		body := make([]byte, n)
		if _, err := io.ReadFull(srv, body); err != nil {
			return
		}
		name := "?"
		if m := domainNameRE.FindSubmatch(body); m != nil {
			name = string(m[1])
		}
		reply := eppResponse(1000, `<resData><domain:infData xmlns:domain="urn:ietf:params:xml:ns:domain-1.0">`+
			`<domain:name>`+name+`</domain:name></domain:infData></resData>`)
		if writeDataUnit(srv, []byte(reply)) != nil {
			return
		}
	}
}

// TestConcurrentCommandsOnOneConn: a Conn is documented as safe for
// concurrent use, so goroutines sharing one must each get the response to
// their own request.
func TestConcurrentCommandsOnOneConn(t *testing.T) {
	c, err := NewTimeoutConn(fakeTCPServer(t, echoInfoServer), 5*time.Second)
	if err != nil {
		t.Fatalf("NewConn: %v", err)
	}

	const goroutines, rounds = 16, 50
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		bad  []string
		runs int
	)
	for range rounds {
		for i := range goroutines {
			wg.Go(func() {
				want := fmt.Sprintf("d%d.example", i)
				res, err := c.DomainInfo(want, nil)
				mu.Lock()
				defer mu.Unlock()
				runs++
				switch {
				case err != nil:
					bad = append(bad, fmt.Sprintf("%s: %v", want, err))
				case res.Domain != want:
					bad = append(bad, fmt.Sprintf("asked for %s, got %s", want, res.Domain))
				}
			})
		}
		wg.Wait()
	}
	if len(bad) > 0 {
		t.Errorf("%d of %d concurrent requests got the wrong response; first: %s", len(bad), runs, bad[0])
	}
}
