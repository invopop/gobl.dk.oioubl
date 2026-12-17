package oioubl_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/invopop/gobl"
	"github.com/invopop/gobl.dk.oioubl"
	ubl "github.com/invopop/gobl.ubl"
	"github.com/invopop/gobl/bill"
	"github.com/invopop/gobl/catalogues/iso"
	"github.com/invopop/gobl/cbc"
	"github.com/invopop/gobl/dsig"
	"github.com/invopop/gobl/org"
	"github.com/invopop/gobl/pay"
	"github.com/invopop/gobl/tax"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvertCustomerContactID(t *testing.T) {
	t.Run("a person's identity code comes first", func(t *testing.T) {
		env := envelopeWithCustomerEndpoint(t, "iso6523-actorid-upis::0184:88146328")
		inv := env.Extract().(*bill.Invoice)
		inv.Customer.People = []*org.Person{{
			Name:       &org.Name{Given: "Hans Hansen"},
			Identities: []*org.Identity{{Code: "7778"}},
		}}
		require.NoError(t, env.Calculate())

		doc, err := oioubl.ConvertInvoice(env)
		require.NoError(t, err)

		c := doc.AccountingCustomerParty.Party.Contact
		require.NotNil(t, c)
		assert.Equal(t, "7778", *c.ID)
	})

	t.Run("the email stands in when no person carries a code", func(t *testing.T) {
		env := envelopeWithCustomerEndpoint(t, "iso6523-actorid-upis::0184:88146328")

		doc, err := oioubl.ConvertInvoice(env)
		require.NoError(t, err)

		c := doc.AccountingCustomerParty.Party.Contact
		require.NotNil(t, c)
		assert.Equal(t, "bogholderi@kunde.dk", *c.ID)
		assert.Equal(t, "bogholderi@kunde.dk", *c.ElectronicMail)
	})
}

// An identity outside the legal and tax ones becomes a PartyIdentification,
// whose register comes from the ISO 6523 code GOBL keeps in iso-scheme-id.
// F-LIB183 accepts every register an endpoint may name except DK:VANS, plus
// ZZZ for the rest, and a CVR there carries the DK prefix (F-LIB184).
func TestConvertPartyIdentificationScheme(t *testing.T) {
	tests := []struct {
		name       string
		id         *org.Identity
		wantScheme string
		wantCode   string
	}{
		{
			name:       "a CVR type names its register, prefixed",
			id:         &org.Identity{Type: "CVR", Code: "88146328"},
			wantScheme: "DK:CVR", wantCode: "DK88146328",
		},
		{
			name:       "the GLN code names its register",
			id:         &org.Identity{Code: "5798009883735", Ext: schemeExt("0088")},
			wantScheme: "GLN", wantCode: "5798009883735",
		},
		{
			name:       "the SE code keeps the prefix it already has",
			id:         &org.Identity{Code: "DK88146328", Ext: schemeExt("0198")},
			wantScheme: "DK:SE", wantCode: "DK88146328",
		},
		{
			name:       "a register OIOUBL does not accept here falls back to ZZZ",
			id:         &org.Identity{Code: "12345678", Ext: schemeExt("9905")},
			wantScheme: "ZZZ", wantCode: "12345678",
		},
		{
			name:       "a code naming no OIOUBL register falls back to ZZZ",
			id:         &org.Identity{Code: "552100554", Ext: schemeExt("0002")},
			wantScheme: "ZZZ", wantCode: "552100554",
		},
		{
			name:       "an identity with no scheme at all is ZZZ",
			id:         &org.Identity{Code: "ABC-1"},
			wantScheme: "ZZZ", wantCode: "ABC-1",
		},
		{
			name:       "an identity with no extensions keeps its type as the scheme",
			id:         &org.Identity{Type: "DK:TELEFON", Code: "33445566"},
			wantScheme: "DK:TELEFON", wantCode: "33445566",
		},
		{
			name:       "a type naming a register in lower case is spelled as OIOUBL lists it",
			id:         &org.Identity{Type: "dk:cvr", Code: "88146328"},
			wantScheme: "DK:CVR", wantCode: "DK88146328",
		},
		{
			name:       "a type OIOUBL does not list falls back to ZZZ",
			id:         &org.Identity{Type: "CRN", Code: "01234567"},
			wantScheme: "ZZZ", wantCode: "01234567",
		},
		{
			name:       "a type naming a register OIOUBL does not accept here falls back to ZZZ",
			id:         &org.Identity{Type: "DK:VANS", Code: "12345678"},
			wantScheme: "ZZZ", wantCode: "12345678",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := envelopeWithCustomerEndpoint(t, "iso6523-actorid-upis::0184:88146328")
			inv := env.Extract().(*bill.Invoice)
			inv.Customer.Identities = []*org.Identity{
				{Scope: org.IdentityScopeLegal, Code: "88146328"},
				test.id,
			}
			require.NoError(t, env.Calculate())

			doc, err := oioubl.ConvertInvoice(env)
			require.NoError(t, err)

			ids := doc.AccountingCustomerParty.Party.PartyIdentification
			require.Len(t, ids, 1)
			require.NotNil(t, ids[0].ID.SchemeID)
			assert.Equal(t, test.wantScheme, *ids[0].ID.SchemeID)
			assert.Equal(t, test.wantCode, ids[0].ID.Value)
		})
	}
}

// The base writes a direct debit's creditor ID (BT-90) as a PartyIdentification
// in the SEPA scheme, which F-LIB183 lists although no register is named by it.
func TestConvertDirectDebitCreditorKeepsSEPA(t *testing.T) {
	env := loadTestEnvelope(t, filepath.Join(getConvertPath(), "happy-path_real.json"))
	inv := env.Extract().(*bill.Invoice)
	inv.Payment.Instructions = &pay.Instructions{
		Key:         pay.MeansKeyDirectDebit,
		DirectDebit: &pay.DirectDebit{Ref: "MANDATE-1", Creditor: "DK98ZZZ12345678", Account: "DK5000400440116243"},
	}
	require.NoError(t, env.Calculate())

	doc, err := oioubl.ConvertInvoice(env)
	require.NoError(t, err)

	ids := doc.AccountingSupplierParty.Party.PartyIdentification
	i := slices.IndexFunc(ids, func(id ubl.Identification) bool { return id.ID.Value == "DK98ZZZ12345678" })
	require.NotEqual(t, -1, i, "the creditor ID is missing")
	require.NotNil(t, ids[i].ID.SchemeID)
	assert.Equal(t, "SEPA", *ids[i].ID.SchemeID)
}

// An envelope stored before register names became codes may still name one in
// iso-scheme-id, such as "DK:CPR". It already declares the addon and is signed,
// so it is never calculated again; it converts as if the normalizer had run,
// and the caller's envelope is left as it was.
func TestConvertStoredRegisterName(t *testing.T) {
	t.Run("a CPR supplier converts as one stored with codes", func(t *testing.T) {
		env := loadTestEnvelope(t, filepath.Join(getConvertPath(), "stored", "cpr-supplier.json"))
		inv := env.Extract().(*bill.Invoice)
		require.Equal(t, cbc.Code("DK:CPR"), inv.Supplier.Identities[0].Ext.Get(iso.ExtKeySchemeID))
		signAsStored(t, env)

		doc, err := oioubl.ConvertInvoice(env)
		require.NoError(t, err)
		data, err := oioubl.Bytes(doc)
		require.NoError(t, err)

		want, err := os.ReadFile(filepath.Join(getConvertPath(), "out", "cpr-supplier.xml"))
		require.NoError(t, err)
		assert.Equal(t, string(want), string(data))
		assert.Equal(t, cbc.Code("DK:CPR"), inv.Supplier.Identities[0].Ext.Get(iso.ExtKeySchemeID))
		assert.NoError(t, env.Validate(), "the digest no longer matches: the document was changed")
	})

	for _, name := range []cbc.Code{"DK:CVR", "dk:cvr"} {
		t.Run(name.String()+" on a prefixed CVR names its register", func(t *testing.T) {
			env := loadTestEnvelope(t, filepath.Join(getConvertPath(), "happy-path_real.json"))
			inv := env.Extract().(*bill.Invoice)
			inv.Supplier.Identities[0].Code = "DK12345674"
			inv.Supplier.Identities[0].Ext = schemeExt(name)
			signAsStored(t, env)

			doc, err := oioubl.ConvertInvoice(env)
			require.NoError(t, err)
			data, err := oioubl.Bytes(doc)
			require.NoError(t, err)
			assert.Contains(t, string(data), `<cbc:CompanyID schemeID="DK:CVR">DK12345674</cbc:CompanyID>`)
		})
	}
}

// signAsStored seals the envelope the way silo stores it: digest, then signature.
func signAsStored(t *testing.T, env *gobl.Envelope) {
	t.Helper()
	digest, err := env.Digest()
	require.NoError(t, err)
	env.Head.Digest = digest
	require.NoError(t, env.Sign(dsig.NewES256Key()))
}

func schemeExt(code cbc.Code) tax.Extensions {
	return tax.ExtensionsOf(cbc.CodeMap{iso.ExtKeySchemeID: code})
}

// Every party the base writes names its registers the same way, not only the
// four the invoice is about: a line's seller (Item/ManufacturerParty) and the
// party that issued the invoice for the supplier (ServiceProviderParty).
func TestConvertOtherPartiesNameTheirRegisters(t *testing.T) {
	party := func() *org.Party {
		return &org.Party{
			Name: "Underleverandør ApS",
			Identities: []*org.Identity{
				{Scope: org.IdentityScopeLegal, Type: "CVR", Code: "88146328"},
				{Code: "5798009883735", Ext: schemeExt("0088")},
			},
			Addresses: []*org.Address{{Street: "Vestergade", Locality: "Odense", Code: "5000", Country: "DK"}},
		}
	}
	env := envelopeWithCustomerEndpoint(t, "iso6523-actorid-upis::0184:88146328")
	inv := env.Extract().(*bill.Invoice)
	inv.Lines[0].Seller = party()
	inv.Ordering = &bill.Ordering{Issuer: party()}
	require.NoError(t, env.Calculate())

	doc, err := oioubl.ConvertInvoice(env)
	require.NoError(t, err)

	seller := doc.InvoiceLines[0].Item.ManufacturerParty
	issuer := doc.AccountingSupplierParty.Party.ServiceProviderParty
	require.NotNil(t, seller)
	require.NotNil(t, issuer)
	for name, p := range map[string]*ubl.Party{"line seller": seller, "issuer": issuer.Party} {
		t.Run(name, func(t *testing.T) {
			require.NotNil(t, p.PartyLegalEntity)
			require.NotNil(t, p.PartyLegalEntity.CompanyID)
			assert.Equal(t, "DK:CVR", *p.PartyLegalEntity.CompanyID.SchemeID)
			assert.Equal(t, "DK88146328", p.PartyLegalEntity.CompanyID.Value)
			require.Len(t, p.PartyIdentification, 1)
			assert.Equal(t, "GLN", *p.PartyIdentification[0].ID.SchemeID)
		})
	}
}

// The ordering seller is the party liable for the tax when the supplier is
// not, which the base writes as the tax representative. The supplier keeps its
// own endpoint and address; the tax representative gets the seller's address
// and no endpoint, which OIOUBL does not allow there.
func TestConvertOrderingSellerIsTaxRepresentative(t *testing.T) {
	env := envelopeWithCustomerEndpoint(t, "iso6523-actorid-upis::0184:88146328")
	inv := env.Extract().(*bill.Invoice)
	inv.Supplier.Endpoints = []*org.Endpoint{{URI: "iso6523-actorid-upis::0088:5790000436101"}}
	inv.Ordering = &bill.Ordering{Seller: &org.Party{
		Name:      "Momsrepræsentant ApS",
		TaxID:     &tax.Identity{Country: "DK", Code: "88146328"},
		Endpoints: []*org.Endpoint{{URI: "iso6523-actorid-upis::0088:5798009883735"}},
		Addresses: []*org.Address{{Street: "Vestergade", Locality: "Odense", Code: "5000", Country: "DK"}},
	}}
	require.NoError(t, env.Calculate())

	doc, err := oioubl.ConvertInvoice(env)
	require.NoError(t, err)

	supplier := doc.AccountingSupplierParty.Party
	assert.Equal(t, "Eksempel A/S", supplier.PartyName.Name)
	require.NotNil(t, supplier.EndpointID)
	assert.Equal(t, "5790000436101", supplier.EndpointID.Value)
	assert.Equal(t, "Hovedgaden", *supplier.PostalAddress.StreetName)

	rep := doc.TaxRepresentativeParty
	require.NotNil(t, rep)
	assert.Equal(t, "Momsrepræsentant ApS", rep.PartyName.Name)
	assert.Nil(t, rep.EndpointID)
	assert.Equal(t, "Vestergade", *rep.PostalAddress.StreetName)
}
