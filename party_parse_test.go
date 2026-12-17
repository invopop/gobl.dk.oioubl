package oioubl_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	oioubl "github.com/invopop/gobl.dk.oioubl"
	"github.com/invopop/gobl/bill"
	"github.com/invopop/gobl/catalogues/iso"
	"github.com/invopop/gobl/cbc"
	"github.com/invopop/gobl/org"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// bareInvoice reads the minimal fixture so a test can vary one element of an
// otherwise valid document.
func bareInvoice(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(getParsePath(), "invoice-bare.xml"))
	require.NoError(t, err)
	return string(data)
}

func convertString(t *testing.T, doc string) (*bill.Invoice, error) {
	t.Helper()
	in, err := oioubl.ParseInvoice([]byte(doc))
	require.NoError(t, err)
	env, err := in.Convert()
	if err != nil {
		return nil, err
	}
	inv, ok := env.Extract().(*bill.Invoice)
	require.True(t, ok)
	return inv, nil
}

func TestParseBlankContactFields(t *testing.T) {
	// OIOUBL senders write empty elements freely; the generic parser would read
	// these as a present-but-blank phone and email and fail validation.
	doc := strings.Replace(bareInvoice(t),
		"<cbc:Name>Kontakt Ansvarlig</cbc:Name>",
		"<cbc:Name>Kontakt Ansvarlig</cbc:Name>\n        <cbc:Telephone>   </cbc:Telephone>\n        <cbc:ElectronicMail>\n        </cbc:ElectronicMail>",
		1)
	require.Contains(t, doc, "<cbc:Telephone>")

	inv, err := convertString(t, doc)
	require.NoError(t, err)
	require.NotNil(t, inv.Customer)
	assert.Empty(t, inv.Customer.Telephones, "a whitespace-only telephone is not a telephone")
	assert.Empty(t, inv.Customer.Emails, "a whitespace-only email is not an email")
}

func TestParseBlankContactKeepsRealValues(t *testing.T) {
	doc := strings.Replace(bareInvoice(t),
		"<cbc:Name>Kontakt Ansvarlig</cbc:Name>",
		"<cbc:Name>Kontakt Ansvarlig</cbc:Name>\n        <cbc:ElectronicMail>kontakt@example.dk</cbc:ElectronicMail>",
		1)

	inv, err := convertString(t, doc)
	require.NoError(t, err)
	require.NotNil(t, inv.Customer)
	require.Len(t, inv.Customer.Emails, 1)
	assert.Equal(t, "kontakt@example.dk", inv.Customer.Emails[0].Address)
}

func TestParsePayeeContactID(t *testing.T) {
	// The payee is stripped like the other parties, so its contact id has to
	// come back too or a round trip drops it (F-INV051).
	data, err := os.ReadFile(filepath.Join(getParsePath(), "used-invoice_real.xml"))
	require.NoError(t, err)
	in, err := oioubl.ParseInvoice(data)
	require.NoError(t, err)
	env, err := in.Convert()
	require.NoError(t, err)
	inv, ok := env.Extract().(*bill.Invoice)
	require.True(t, ok)

	require.NotNil(t, inv.Payment)
	require.NotNil(t, inv.Payment.Payee)
	require.Len(t, inv.Payment.Payee.People, 1)
	require.Len(t, inv.Payment.Payee.People[0].Identities, 1)
	assert.Equal(t, cbc.Code("9000000005"), inv.Payment.Payee.People[0].Identities[0].Code)
}

func TestParseRecoversZZZScheme(t *testing.T) {
	// OIOUBL cannot name a GLN on the legal entity, so a sender writes ZZZ and
	// leaves the register on the endpoint; the identity should come back with
	// the GLN's ISO 6523 code.
	doc := strings.NewReplacer(
		`<cbc:EndpointID schemeID="DK:CVR">DK10000017</cbc:EndpointID>`,
		`<cbc:EndpointID schemeID="GLN">5790001968502</cbc:EndpointID>`,
		`<cbc:CompanyID schemeID="DK:CVR">DK10000017</cbc:CompanyID>`,
		`<cbc:CompanyID schemeID="ZZZ">5790001968502</cbc:CompanyID>`,
	).Replace(bareInvoice(t))

	inv, err := convertString(t, doc)
	require.NoError(t, err)
	require.NotNil(t, inv.Customer)
	require.NotEmpty(t, inv.Customer.Identities)
	assert.Equal(t, "0088", inv.Customer.Identities[0].Ext.Get(iso.ExtKeySchemeID).String())
}

func TestParseDropsZZZWhenNothingNamesIt(t *testing.T) {
	// The endpoint names a register for a different value, so it says nothing
	// about this identity. ZZZ is OIOUBL's "other" register and has no ISO 6523
	// code, so the identity comes back with no scheme.
	doc := strings.NewReplacer(
		`<cbc:EndpointID schemeID="DK:CVR">DK10000017</cbc:EndpointID>`,
		`<cbc:EndpointID schemeID="GLN">5790001968502</cbc:EndpointID>`,
		`<cbc:CompanyID schemeID="DK:CVR">DK10000017</cbc:CompanyID>`,
		`<cbc:CompanyID schemeID="ZZZ">9999999999</cbc:CompanyID>`,
	).Replace(bareInvoice(t))

	inv, err := convertString(t, doc)
	require.NoError(t, err)
	require.NotNil(t, inv.Customer)
	require.NotEmpty(t, inv.Customer.Identities)
	assert.False(t, inv.Customer.Identities[0].Ext.Has(iso.ExtKeySchemeID))
}

func TestParseIdentitySchemes(t *testing.T) {
	// GOBL keeps the ISO 6523 code in iso-scheme-id, never OIOUBL's register
	// name: the same shape a Peppol invoice arrives in.
	doc := strings.Replace(bareInvoice(t),
		`<cbc:EndpointID schemeID="DK:CVR">DK10000017</cbc:EndpointID>`,
		`<cbc:EndpointID schemeID="DK:CVR">DK10000017</cbc:EndpointID>
      <cac:PartyIdentification>
        <cbc:ID schemeID="GLN">5790001968502</cbc:ID>
      </cac:PartyIdentification>
      <cac:PartyIdentification>
        <cbc:ID schemeID="DK:SE">DK12345674</cbc:ID>
      </cac:PartyIdentification>`,
		1)

	inv, err := convertString(t, doc)
	require.NoError(t, err)
	require.NotNil(t, inv.Customer)

	byCode := make(map[cbc.Code]*org.Identity)
	for _, id := range inv.Customer.Identities {
		byCode[id.Code] = id
	}
	cvr := byCode["10000017"]
	require.NotNil(t, cvr)
	assert.Equal(t, org.IdentityScopeLegal, cvr.Scope)
	assert.Equal(t, cbc.Code("0184"), cvr.Ext.Get(iso.ExtKeySchemeID))

	se := byCode["DK12345674"]
	require.NotNil(t, se, "0198 carries the DK prefix in the code itself")
	assert.Equal(t, cbc.Code("0198"), se.Ext.Get(iso.ExtKeySchemeID))

	gln := byCode["5790001968502"]
	require.NotNil(t, gln)
	assert.Equal(t, cbc.Code("0088"), gln.Ext.Get(iso.ExtKeySchemeID))
}

// A line's seller and the party that issued the invoice for the supplier come
// back under the same schemes as every other party.
func TestParseOtherPartiesIdentitySchemes(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("test", "data", "convert", "out", "cvr-identity.xml"))
	require.NoError(t, err)
	const cvr = `<cbc:CompanyID schemeID="DK:CVR">DK88146328</cbc:CompanyID>`
	require.Equal(t, 2, strings.Count(string(data), cvr), "one for each party")

	tests := []struct {
		name, scheme, value string
		want, wantCode      cbc.Code
	}{
		{name: "ZZZ leaves no scheme", scheme: "ZZZ", value: "ABC-1", wantCode: "ABC-1"},
		{name: "zzz leaves no scheme", scheme: "zzz", value: "ABC-1", wantCode: "ABC-1"},
		{name: "DK:CVR is 0184 with the bare number", scheme: "DK:CVR", value: "DK88146328", want: "0184", wantCode: "88146328"},
		{name: "DK:SE is 0198 with the prefix", scheme: "DK:SE", value: "DK88146328", want: "0198", wantCode: "DK88146328"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			inv, err := convertString(t, strings.ReplaceAll(string(data), cvr,
				`<cbc:CompanyID schemeID="`+test.scheme+`">`+test.value+`</cbc:CompanyID>`))
			require.NoError(t, err)
			require.NotNil(t, inv.Ordering)
			for role, p := range map[string]*org.Party{"issuer": inv.Ordering.Issuer, "line seller": inv.Lines[0].Seller} {
				require.NotNil(t, p, role)
				require.NotEmpty(t, p.Identities, role)
				assert.Equal(t, test.want, p.Identities[0].Ext.Get(iso.ExtKeySchemeID), role)
				assert.Equal(t, test.wantCode, p.Identities[0].Code, role)
			}
		})
	}
}

func TestParseRegisterNamesInAnyCase(t *testing.T) {
	const (
		endpoint = `<cbc:EndpointID schemeID="DK:CVR">DK10000017</cbc:EndpointID>`
		company  = `<cbc:CompanyID schemeID="DK:CVR">DK10000017</cbc:CompanyID>`
	)
	tests := []struct {
		name              string
		endpoint, company string
		want              *org.Identity
	}{
		{
			name:     "a company ID",
			endpoint: endpoint,
			company:  `<cbc:CompanyID schemeID="dk:cvr">DK10000017</cbc:CompanyID>`,
			want:     &org.Identity{Scope: org.IdentityScopeLegal, Code: "10000017", Ext: schemeExt("0184")},
		},
		{
			name:     "the endpoint that names a ZZZ company ID",
			endpoint: `<cbc:EndpointID schemeID="dk:cvr">DK10000017</cbc:EndpointID>`,
			company:  `<cbc:CompanyID schemeID="zzz">10000017</cbc:CompanyID>`,
			want:     &org.Identity{Scope: org.IdentityScopeLegal, Code: "10000017", Ext: schemeExt("0184")},
		},
		{
			name:     "a CPR that is the only company number",
			endpoint: endpoint + `<cac:PartyIdentification><cbc:ID schemeID="dk:cpr">1111111118</cbc:ID></cac:PartyIdentification>`,
			want:     &org.Identity{Scope: org.IdentityScopeLegal, Type: "CPR", Code: "1111111118", Ext: schemeExt("9901")},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			inv, err := convertString(t, strings.NewReplacer(endpoint, test.endpoint, company, test.company).Replace(bareInvoice(t)))
			require.NoError(t, err)
			require.NotNil(t, inv.Customer)
			require.Len(t, inv.Customer.Identities, 1)
			assert.Equal(t, test.want, inv.Customer.Identities[0])
		})
	}
}

func TestParseZZZIdentificationRoundTrips(t *testing.T) {
	// ZZZ leaves no scheme in GOBL, so it has to come back as ZZZ: F-LIB183
	// refuses a PartyIdentification with no schemeID.
	doc := strings.Replace(bareInvoice(t),
		`<cbc:EndpointID schemeID="DK:CVR">DK10000017</cbc:EndpointID>`,
		`<cbc:EndpointID schemeID="DK:CVR">DK10000017</cbc:EndpointID>
      <cac:PartyIdentification>
        <cbc:ID schemeID="ZZZ">ABC-1</cbc:ID>
      </cac:PartyIdentification>`,
		1)
	in, err := oioubl.ParseInvoice([]byte(doc))
	require.NoError(t, err)
	env, err := in.Convert()
	require.NoError(t, err)

	out, err := oioubl.ConvertInvoice(env)
	require.NoError(t, err)

	ids := out.AccountingCustomerParty.Party.PartyIdentification
	require.Len(t, ids, 1)
	require.NotNil(t, ids[0].ID.SchemeID)
	assert.Equal(t, "ZZZ", *ids[0].ID.SchemeID)
	assert.Equal(t, "ABC-1", ids[0].ID.Value)
}
