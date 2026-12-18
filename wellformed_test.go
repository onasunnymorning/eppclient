package epp

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

// hostile contains every character that must be escaped in XML text or
// attribute values. It is used in free-text fields that callers fill from
// user input (names, authInfo, postal data, status reasons).
const hostile = `a<b>&c"d'e`

// fullGreeting advertises every extension the encoders know about, so that
// greeting-dependent branches are exercised.
var fullGreeting = &Greeting{
	Versions:  []string{"1.0"},
	Languages: []string{"en"},
	Objects:   []string{ObjDomain, ObjContact, ObjHost},
	Extensions: []string{
		ExtSecDNS, ExtRGP, ExtLaunch, ExtFee10, ExtFee05, ExtFee06, ExtFee07, ExtFee08,
		ExtFee09, ExtFee11, ExtFee21, ExtPrice, ExtNamestore, ExtNeulevel, ExtNeulevel10,
	},
}

// TestEncodersProduceWellFormedXML runs every request encoder, with and
// without extensions, and checks that the result is one well-formed <epp>
// document whose free-text values round-trip unchanged.
func TestEncodersProduceWellFormedXML(t *testing.T) {
	pi := PostalInfo{Name: hostile, Org: hostile, Street: hostile, City: hostile, SP: hostile, PC: hostile, CC: "DE"}
	exp := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	fee := map[string]string{"fee:fee": "10.00", "fee:currency": "USD"}
	feeLaunch := map[string]string{"fee:fee": "10.00", "fee:currency": "USD", "launch:phase": "sunrise"}
	checkExt := map[string]string{
		"launch:phase": "claims", "fee:phase": "sunrise", "fee:subphase": "a", "fee:period": "2",
		"neulevel:unspec": "FeeCheck=Y", "namestoreExt:subProduct": "dotCOM",
	}

	cases := []struct {
		name   string
		encode func() ([]byte, error)
		// texts are values that must appear, decoded, as character data.
		texts []string
	}{
		{"login", func() ([]byte, error) {
			return encodeLogin(hostile, hostile, hostile, "1.0", "en", fullGreeting.Objects, fullGreeting.Extensions)
		}, []string{hostile}},
		{"domain check", func() ([]byte, error) {
			return encodeDomainCheck(fullGreeting, []string{"a.example", "b.example"}, nil)
		}, []string{"a.example"}},
		{"domain check with extensions", func() ([]byte, error) {
			return encodeDomainCheck(fullGreeting, []string{"a.example"}, checkExt)
		}, []string{"a.example"}},
		{"domain check with extensions, plain greeting", func() ([]byte, error) {
			return encodeDomainCheck(&Greeting{}, []string{"a.example"}, checkExt)
		}, []string{"a.example"}},
		{"price check", func() ([]byte, error) {
			return encodePriceCheck([]string{"a.example"})
		}, []string{"a.example"}},
		{"domain info", func() ([]byte, error) {
			return encodeDomainInfo(fullGreeting, "a.example", nil)
		}, []string{"a.example"}},
		{"domain info with namestore", func() ([]byte, error) {
			return encodeDomainInfo(fullGreeting, "a.example", map[string]string{"namestoreExt:subProduct": "dotCOM"})
		}, []string{"a.example"}},
		{"domain create", func() ([]byte, error) {
			return encodeDomainCreate(fullGreeting, "a.example", 1, "y", hostile, hostile,
				map[string]string{"admin": hostile, "tech": hostile, "billing": hostile},
				[]string{"ns1.example", "ns2.example"}, nil)
		}, []string{hostile}},
		{"domain create with fee and launch", func() ([]byte, error) {
			return encodeDomainCreate(fullGreeting, "a.example", 1, "y", "pw", "reg", nil, nil, feeLaunch)
		}, []string{"10.00", "sunrise"}},
		{"domain renew", func() ([]byte, error) {
			return encodeDomainRenew(fullGreeting, "a.example", exp, 1, "y", nil)
		}, []string{"2027-01-01"}},
		{"domain renew with fee", func() ([]byte, error) {
			return encodeDomainRenew(fullGreeting, "a.example", exp, 1, "y", fee)
		}, []string{"10.00", "USD"}},
		{"domain transfer request", func() ([]byte, error) {
			return encodeDomainTransfer(fullGreeting, "request", "a.example", 1, "y", hostile, nil)
		}, []string{hostile}},
		{"domain transfer with fee", func() ([]byte, error) {
			return encodeDomainTransfer(fullGreeting, "request", "a.example", 1, "y", "pw", fee)
		}, []string{"10.00", "USD"}},
		{"domain transfer query", func() ([]byte, error) {
			return encodeDomainTransfer(fullGreeting, "query", "a.example", 0, "", "", nil)
		}, []string{"a.example"}},
		{"domain update", func() ([]byte, error) {
			return encodeDomainUpdate(fullGreeting, "a.example",
				map[string]interface{}{
					"ns":       []string{"ns3.example"},
					"contacts": map[string]string{"admin": hostile},
					"status":   map[string]string{"clientHold": hostile},
				},
				map[string]interface{}{"ns": []string{"ns1.example"}},
				map[string]string{"registrant": hostile, "auth": hostile})
		}, []string{hostile}},
		{"domain restore", func() ([]byte, error) {
			return encodeDomainRestore(fullGreeting, "a.example", nil)
		}, []string{"a.example"}},
		{"domain delete", func() ([]byte, error) {
			return encodeDomainDelete(fullGreeting, "a.example", nil)
		}, []string{"a.example"}},
		{"contact create", func() ([]byte, error) {
			return encodeContactCreate(fullGreeting, hostile, hostile, pi, hostile, hostile, nil)
		}, []string{hostile}},
		{"contact info", func() ([]byte, error) {
			return encodeContactInfo(fullGreeting, hostile, hostile, nil)
		}, []string{hostile}},
		{"contact update", func() ([]byte, error) {
			return encodeContactUpdate(fullGreeting, hostile,
				map[string]interface{}{"status": map[string]string{"clientDeleteProhibited": hostile}},
				map[string]interface{}{"status": map[string]string{"clientUpdateProhibited": ""}},
				map[string]interface{}{"postal": pi, "voice": hostile, "fax": hostile, "email": hostile, "auth": hostile})
		}, []string{hostile}},
		{"contact delete", func() ([]byte, error) {
			return encodeContactDelete(fullGreeting, hostile, nil)
		}, []string{hostile}},
		{"host create", func() ([]byte, error) {
			return encodeHostCreate(fullGreeting, "ns1.a.example", []string{"192.0.2.1"}, []string{"2001:db8::1"})
		}, []string{"ns1.a.example", "2001:db8::1"}},
		{"host update", func() ([]byte, error) {
			return encodeHostUpdate(fullGreeting, "ns1.a.example",
				map[string]interface{}{"ips": []string{"192.0.2.2"}, "status": map[string]string{"clientUpdateProhibited": hostile}},
				map[string]interface{}{"v6": []string{"2001:db8::1"}},
				map[string]interface{}{"name": "ns2.a.example"})
		}, []string{"ns2.a.example", hostile}},
		{"domain transfer with hostile op and unit", func() ([]byte, error) {
			return encodeDomainTransfer(fullGreeting, hostile, "a.example", 1, hostile, "pw", nil)
		}, []string{hostile}},
		{"domain create with hostile unit", func() ([]byte, error) {
			return encodeDomainCreate(fullGreeting, "a.example", 1, hostile, "pw", "reg", nil, nil, nil)
		}, []string{hostile}},
		{"domain renew with hostile unit", func() ([]byte, error) {
			return encodeDomainRenew(fullGreeting, "a.example", exp, 1, hostile, nil)
		}, []string{hostile}},
		{"domain update with hostile status", func() ([]byte, error) {
			return encodeDomainUpdate(fullGreeting, "a.example",
				map[string]interface{}{"status": map[string]string{hostile: "x"}}, nil, nil)
		}, []string{hostile}},
		{"contact update with hostile status", func() ([]byte, error) {
			return encodeContactUpdate(fullGreeting, "c1",
				map[string]interface{}{"status": map[string]string{hostile: "x"}}, nil, nil)
		}, []string{hostile}},
		{"host update with hostile status", func() ([]byte, error) {
			return encodeHostUpdate(fullGreeting, "ns1.a.example",
				nil, map[string]interface{}{"status": map[string]string{hostile: "x"}}, nil)
		}, []string{hostile}},
		{"poll req", func() ([]byte, error) {
			return encodePollReq(), nil
		}, nil},
		{"poll ack", func() ([]byte, error) {
			return encodePollAck(hostile), nil
		}, []string{hostile}},
		{"host delete", func() ([]byte, error) {
			return encodeHostDelete(fullGreeting, "ns1.a.example")
		}, []string{"ns1.a.example"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			x, err := tc.encode()
			if err != nil {
				t.Fatalf("encode: %v", err)
			}
			texts, err := wellFormed(x)
			if err != nil {
				t.Fatalf("not well-formed XML: %v\n%s", err, x)
			}
			for _, want := range tc.texts {
				if !texts[want] {
					t.Errorf("character data %q not found in the decoded document\n%s", want, x)
				}
			}
		})
	}
}

// wellFormed decodes x strictly, checks it has a single <epp> root in the EPP
// namespace with balanced tags, and returns the set of trimmed character data
// and attribute values it contains.
func wellFormed(x []byte) (map[string]bool, error) {
	d := xml.NewDecoder(bytes.NewReader(x))
	d.Strict = true
	texts := map[string]bool{}
	depth, roots := 0, 0
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		switch tok := tok.(type) {
		case xml.StartElement:
			if depth == 0 {
				roots++
				if tok.Name.Local != "epp" || tok.Name.Space != EPP {
					return nil, errors.New("root element is " + tok.Name.Space + " " + tok.Name.Local + ", want EPP <epp>")
				}
			}
			for _, a := range tok.Attr {
				texts[a.Value] = true
			}
			depth++
		case xml.EndElement:
			depth--
		case xml.CharData:
			if s := strings.TrimSpace(string(tok)); s != "" {
				texts[s] = true
			}
		}
	}
	if roots != 1 {
		return nil, errors.New("document must have exactly one root element")
	}
	if depth != 0 {
		return nil, errors.New("unbalanced elements")
	}
	return texts, nil
}

// TestAttributeInjection: a value placed in an attribute must not be able to
// close the attribute and add others. Each case decodes the request and
// checks the target element carries exactly the expected attributes.
func TestAttributeInjection(t *testing.T) {
	const inject = `1" op="req`
	cases := []struct {
		name    string
		x       []byte
		element string
		want    map[string]string
	}{
		{"poll ack msgID", encodePollAck(inject), "poll",
			map[string]string{"op": "ack", "msgID": inject}},
		{"domain update status", mustEncode(encodeDomainUpdate(nil, "a.example",
			map[string]interface{}{"status": map[string]string{`clientHold" lang="xx`: ""}}, nil, nil)),
			"status", map[string]string{"s": `clientHold" lang="xx`}},
		{"contact update status", mustEncode(encodeContactUpdate(nil, "c1",
			map[string]interface{}{"status": map[string]string{`clientHold" lang="xx`: ""}}, nil, nil)),
			"status", map[string]string{"s": `clientHold" lang="xx`}},
		{"host update status", mustEncode(encodeHostUpdate(nil, "ns1.a.example",
			map[string]interface{}{"status": map[string]string{`clientHold" lang="xx`: ""}}, nil, nil)),
			"status", map[string]string{"s": `clientHold" lang="xx`}},
		{"transfer op", mustEncode(encodeDomainTransfer(nil, `query" x="y`, "a.example", 0, "", "", nil)),
			"transfer", map[string]string{"op": `query" x="y`}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := attrsOf(tc.x, tc.element)
			if err != nil {
				t.Fatalf("%v\n%s", err, tc.x)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("<%s> attributes = %v, want %v\n%s", tc.element, got, tc.want, tc.x)
			}
			for k, v := range tc.want {
				if got[k] != v {
					t.Errorf("<%s %s> = %q, want %q", tc.element, k, got[k], v)
				}
			}
		})
	}
}

func mustEncode(x []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return x
}

// attrsOf returns the attributes (local name to value, namespace declarations
// excluded) of the first element named local in x.
func attrsOf(x []byte, local string) (map[string]string, error) {
	d := xml.NewDecoder(bytes.NewReader(x))
	d.Strict = true
	for {
		tok, err := d.Token()
		if err != nil {
			return nil, err
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == local {
			m := map[string]string{}
			for _, a := range se.Attr {
				if a.Name.Space != "xmlns" && a.Name.Local != "xmlns" {
					m[a.Name.Local] = a.Value
				}
			}
			return m, nil
		}
	}
}
