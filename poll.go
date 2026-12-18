package epp

import (
	"bytes"
	"encoding/xml"
	"time"

	"github.com/nbio/xx"
)

// PollReq requests a message from the server's message queue.
func (c *Conn) PollReq() (*PollResponse, error) {
	res, err := c.exchange(encodePollReq())
	if err != nil {
		return nil, err
	}

	return &res.PollResponse, nil
}

// PollAck acknowledges a message from the server's message queue.
func (c *Conn) PollAck(msgID string) (*PollResponse, error) {
	res, err := c.exchange(encodePollAck(msgID))
	if err != nil {
		return nil, err
	}

	return &res.PollResponse, nil
}

func encodePollReq() []byte {
	return []byte(xmlCommandPrefix + `<poll op="req"/>` + xmlCommandSuffix)
}

func encodePollAck(msgID string) []byte {
	buf := bytes.NewBufferString(xmlCommandPrefix)
	buf.WriteString(`<poll op="ack" msgID="`)
	xml.EscapeText(buf, []byte(msgID))
	buf.WriteString(`"/>`)
	buf.WriteString(xmlCommandSuffix)
	return buf.Bytes()
}

// PollResponse represents a response to an EPP poll command.
type PollResponse struct {
	Count   int
	ID      string
	Date    time.Time
	Message string
}

func init() {
	path := "epp > response > msgQ"
	scanResponse.MustHandleStartElement(path, func(c *xx.Context) error {
		pr := &c.Value.(*Response).PollResponse
		pr.Count = c.AttrInt("", "count")
		pr.ID = c.Attr("", "id")
		return nil
	})
	scanResponse.MustHandleCharData(path+"> qDate", func(c *xx.Context) error {
		pr := &c.Value.(*Response).PollResponse
		if date, err := time.Parse(time.RFC3339, string(c.CharData)); err == nil {
			pr.Date = date
		}
		return nil
	})
	scanResponse.MustHandleCharData(path+"> msg", func(c *xx.Context) error {
		c.Value.(*Response).PollResponse.Message = string(c.CharData)
		return nil
	})
}
