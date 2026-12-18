package epp

import (
	"encoding/xml"
	"testing"

	"github.com/nbio/st"
)

func TestBool(t *testing.T) {
	x := []byte(`<example><fred/><susan/></example>`)
	var y struct {
		XMLName struct{} `xml:"example"`
		Fred    Bool     `xml:"fred"`
		Jane    Bool     `xml:"jane"`
		Susan   Bool     `xml:"susan"`
	}

	err := xml.Unmarshal(x, &y)
	st.Expect(t, err, nil)
	st.Expect(t, y.Fred, True)
	st.Expect(t, y.Jane, False)
	st.Expect(t, y.Susan, True)
	z, err := xml.Marshal(&y)
	st.Expect(t, err, nil)
	st.Expect(t, string(z), `<example><fred></fred><susan></susan></example>`)
}

func TestBoolAttr(t *testing.T) {
	x := []byte(`<example fred="1" jane="FALSE"></example>`)
	var y struct {
		XMLName struct{} `xml:"example"`
		Fred    Bool     `xml:"fred,attr"`
		Jane    Bool     `xml:"jane,attr"`
		Susan   Bool     `xml:"susan,attr"`
	}

	err := xml.Unmarshal(x, &y)
	st.Expect(t, err, nil)
	st.Expect(t, y.Fred, True)
	st.Expect(t, y.Jane, False)
	st.Expect(t, y.Susan, False)
	z, err := xml.Marshal(&y)
	st.Expect(t, err, nil)
	st.Expect(t, string(z), `<example fred="1" jane="0" susan="0"></example>`)
}

// TestBoolUnmarshalXMLAttr calls the method directly: xml.Unmarshal does not
// reach it for a Bool field, so TestBoolAttr alone cannot catch a bug here.
func TestBoolUnmarshalXMLAttr(t *testing.T) {
	cases := map[string]Bool{
		"1": True, "true": True, "TRUE": True, "yes": True,
		"0": False, "false": False, "FALSE": False, "f": False, "": False,
	}
	for in, want := range cases {
		b := Bool(!want) // start from the opposite so a no-op is caught
		if err := b.UnmarshalXMLAttr(&xml.Attr{Value: in}); err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if b != want {
			t.Errorf("UnmarshalXMLAttr(%q) = %v, want %v", in, b, want)
		}
	}
}

// TestBoolAttrRoundTrip: what MarshalXMLAttr writes, UnmarshalXMLAttr reads back.
func TestBoolAttrRoundTrip(t *testing.T) {
	for _, want := range []Bool{True, False} {
		attr, err := want.MarshalXMLAttr(xml.Name{Local: "avail"})
		st.Assert(t, err, nil)
		var got Bool
		st.Assert(t, got.UnmarshalXMLAttr(&attr), nil)
		st.Expect(t, got, want)
	}
}
