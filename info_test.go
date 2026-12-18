package epp

import (
	"bytes"
	"encoding/xml"
	"testing"
	"time"

	"github.com/nbio/st"
)

func TestEncodeDomainInfo(t *testing.T) {
	x, err := encodeDomainInfo(&Greeting{}, "example.com", nil)
	st.Expect(t, err, nil)
	expected := `<?xml version="1.0" encoding="UTF-8"?>
<epp xmlns="urn:ietf:params:xml:ns:epp-1.0"><command><info><domain:info xmlns:domain="urn:ietf:params:xml:ns:domain-1.0"><domain:name hosts="none">example.com</domain:name></domain:info></info></command></epp>`
	st.Expect(t, string(x), expected)

	var v struct{}
	err = xml.Unmarshal(x, &v)
	st.Expect(t, err, nil)
}

func TestEncodeDomainInfoWithNamestore(t *testing.T) {
	greeting := &Greeting{
		Extensions: []string{ExtNamestore},
	}
	extData := map[string]string{
		"namestoreExt:subProduct": "COM",
	}
	x, err := encodeDomainInfo(greeting, "example.com", extData)
	st.Expect(t, err, nil)
	expected := `<?xml version="1.0" encoding="UTF-8"?>
<epp xmlns="urn:ietf:params:xml:ns:epp-1.0"><command><info><domain:info xmlns:domain="urn:ietf:params:xml:ns:domain-1.0"><domain:name hosts="none">example.com</domain:name></domain:info></info><extension><namestoreExt:namestoreExt xmlns:namestoreExt="http://www.verisign-grs.com/epp/namestoreExt-1.1"><namestoreExt:subProduct>COM</namestoreExt:subProduct></namestoreExt:namestoreExt></extension></command></epp>`
	st.Expect(t, string(x), expected)

	var v struct{}
	err = xml.Unmarshal(x, &v)
	st.Expect(t, err, nil)
}

func TestEncodeContactInfo(t *testing.T) {
	x, err := encodeContactInfo(nil, "contact123", "auth123", nil)
	st.Expect(t, err, nil)
	expected := `<?xml version="1.0" encoding="UTF-8"?>
<epp xmlns="urn:ietf:params:xml:ns:epp-1.0"><command><info><contact:info xmlns:contact="urn:ietf:params:xml:ns:contact-1.0"><contact:id>contact123</contact:id><contact:authInfo><contact:pw>auth123</contact:pw></contact:authInfo></contact:info></info></command></epp>`
	st.Expect(t, string(x), expected)

	var v struct{}
	err = xml.Unmarshal(x, &v)
	st.Expect(t, err, nil)
}

func TestScanContactInfoResponse(t *testing.T) {
	// RFC 5733 section 3.1.2 example, with a second street line and a loc postalInfo.
	x := `<?xml version="1.0" encoding="UTF-8" standalone="no"?>
<epp xmlns="urn:ietf:params:xml:ns:epp-1.0">
  <response>
    <result code="1000"><msg>Command completed successfully</msg></result>
    <resData>
      <contact:infData xmlns:contact="urn:ietf:params:xml:ns:contact-1.0">
        <contact:id>sh8013</contact:id>
        <contact:roid>SH8013-REP</contact:roid>
        <contact:status s="linked"/>
        <contact:status s="clientDeleteProhibited"/>
        <contact:postalInfo type="int">
          <contact:name>John Doe</contact:name>
          <contact:org>Example Inc.</contact:org>
          <contact:addr>
            <contact:street>123 Example Dr.</contact:street>
            <contact:street>Suite 100</contact:street>
            <contact:city>Dulles</contact:city>
            <contact:sp>VA</contact:sp>
            <contact:pc>20166-6503</contact:pc>
            <contact:cc>US</contact:cc>
          </contact:addr>
        </contact:postalInfo>
        <contact:postalInfo type="loc">
          <contact:name>Jöhn Döe</contact:name>
          <contact:addr>
            <contact:city>Dülles</contact:city>
            <contact:cc>US</contact:cc>
          </contact:addr>
        </contact:postalInfo>
        <contact:voice x="1234">+1.7035555555</contact:voice>
        <contact:fax>+1.7035555556</contact:fax>
        <contact:email>jdoe@example.com</contact:email>
        <contact:clID>ClientY</contact:clID>
        <contact:crID>ClientX</contact:crID>
        <contact:crDate>1999-04-03T22:00:00.0Z</contact:crDate>
        <contact:upID>ClientX</contact:upID>
        <contact:upDate>1999-12-03T09:00:00.0Z</contact:upDate>
        <contact:trDate>2000-04-08T09:00:00.0Z</contact:trDate>
        <contact:authInfo><contact:pw>2fooBAR</contact:pw></contact:authInfo>
      </contact:infData>
    </resData>
    <trID><clTRID>ABC-12345</clTRID><svTRID>54322-XYZ</svTRID></trID>
  </response>
</epp>`

	var res Response
	err := IgnoreEOF(scanResponse.Scan(xml.NewDecoder(bytes.NewBufferString(x)), &res))
	st.Assert(t, err, nil)
	ci := res.ContactInfoResponse

	st.Expect(t, ci.ID, "sh8013")
	st.Expect(t, ci.ROID, "SH8013-REP")
	st.Expect(t, ci.Status, []string{"linked", "clientDeleteProhibited"})
	st.Expect(t, ci.Voice, "+1.7035555555")
	st.Expect(t, ci.Fax, "+1.7035555556")
	st.Expect(t, ci.Email, "jdoe@example.com")
	st.Expect(t, ci.ClID, "ClientY")
	st.Expect(t, ci.CrID, "ClientX")
	st.Expect(t, ci.UpID, "ClientX")
	st.Expect(t, ci.CrDate, time.Date(1999, 4, 3, 22, 0, 0, 0, time.UTC))
	st.Expect(t, ci.UpDate, time.Date(1999, 12, 3, 9, 0, 0, 0, time.UTC))
	st.Expect(t, ci.TrDate, time.Date(2000, 4, 8, 9, 0, 0, 0, time.UTC))

	st.Assert(t, len(ci.Postal), 2)
	st.Expect(t, ci.Postal[0], PostalInfo{
		Name: "John Doe", Org: "Example Inc.", Street: "123 Example Dr., Suite 100",
		City: "Dulles", SP: "VA", PC: "20166-6503", CC: "US",
	})
	st.Expect(t, ci.Postal[1], PostalInfo{Name: "Jöhn Döe", City: "Dülles", CC: "US"})
}
