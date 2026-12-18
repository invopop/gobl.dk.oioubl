package addon_test

import (
	"testing"

	_ "github.com/invopop/gobl"
	oioubl "github.com/invopop/gobl.dk.oioubl/addon"
	"github.com/invopop/gobl/bill"
	"github.com/invopop/gobl/cal"
	"github.com/invopop/gobl/cbc"
	"github.com/invopop/gobl/org"
	"github.com/invopop/gobl/rules"
	"github.com/invopop/gobl/tax"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// lei is a participant identifier on a register OIOUBL's EndpointID code list
// does not name (F-LIB179), so it stands for an address OIOUBL cannot route to.
// The number is made up; nothing checks it.
const lei cbc.URI = "iso6523-actorid-upis::0199:EXAMPLELEI0000000000"

func testStatusResponse(t *testing.T) *bill.Status {
	t.Helper()
	return &bill.Status{
		Regime:    tax.WithRegime("DK"),
		Addons:    tax.WithAddons(oioubl.V2),
		Type:      bill.StatusTypeResponse,
		Code:      "RESP001",
		IssueDate: cal.MakeDate(2026, 1, 15),
		Supplier: &org.Party{
			Name:      "Kunde ApS",
			TaxID:     &tax.Identity{Country: "DK", Code: "88146328"},
			Endpoints: []*org.Endpoint{{URI: "iso6523-actorid-upis::0184:88146328"}},
		},
		Customer: &org.Party{
			Name:      "Eksempel A/S",
			TaxID:     &tax.Identity{Country: "DK", Code: "12345674"},
			Endpoints: []*org.Endpoint{{URI: "iso6523-actorid-upis::0184:12345674"}},
		},
		Lines: []*bill.StatusLine{
			{
				Key: bill.StatusLineRejected,
				Doc: &org.DocumentRef{Code: "INV1000"},
			},
		},
	}
}

func TestStatusValidation(t *testing.T) {
	t.Run("standard response", func(t *testing.T) {
		st := testStatusResponse(t)
		require.NoError(t, st.Calculate())
		require.NoError(t, rules.Validate(st))
	})

	t.Run("missing code (F-APR005)", func(t *testing.T) {
		st := testStatusResponse(t)
		st.Code = ""
		require.NoError(t, st.Calculate())
		err := rules.Validate(st)
		assert.ErrorContains(t, err, "F-APR005")
	})

	t.Run("bare DK supplier passes via the derived participant (F-APR012)", func(t *testing.T) {
		st := testStatusResponse(t)
		st.Supplier.Endpoints = nil
		require.NoError(t, st.Calculate())
		assert.NoError(t, rules.Validate(st))
	})

	// The party's participant identifier names DK:CVR, a register OIOUBL
	// accepts, so it is the OIOUBL endpoint and nothing is derived beside it.
	t.Run("a DK party's participant identifier is its OIOUBL endpoint", func(t *testing.T) {
		st := testStatusResponse(t)
		require.NoError(t, st.Calculate())
		require.NoError(t, rules.Validate(st))
		ep := oioubl.OIOUBLEndpoint(st.Supplier)
		require.NotNil(t, ep)
		assert.Equal(t, "iso6523-actorid-upis::0184:88146328", ep.URI.String())
		assert.Len(t, st.Supplier.Endpoints, 1, "no second endpoint for the same address")
	})

	// An LEI is a participant identifier, but not one of the registers an
	// OIOUBL EndpointID may name, so it cannot stand in for one.
	t.Run("foreign supplier with only off-register endpoints fails (F-LIB179)", func(t *testing.T) {
		st := testStatusResponse(t)
		st.Supplier.TaxID = &tax.Identity{Country: "SE", Code: "556677889901"}
		st.Supplier.Endpoints = []*org.Endpoint{{URI: lei}}
		require.NoError(t, st.Calculate())
		err := rules.Validate(st)
		assert.ErrorContains(t, err, "F-LIB179")
	})

	t.Run("foreign customer with only off-register endpoints fails (F-LIB179)", func(t *testing.T) {
		st := testStatusResponse(t)
		st.Customer.TaxID = &tax.Identity{Country: "DE", Code: "111111125"}
		st.Customer.Identities = []*org.Identity{{Scope: org.IdentityScopeLegal, Code: "4035811991021"}}
		st.Customer.Endpoints = []*org.Endpoint{{URI: lei}}
		require.NoError(t, st.Calculate())
		err := rules.Validate(st)
		assert.ErrorContains(t, err, "F-LIB179")
	})

	t.Run("supplier without participant or tax ID code fails (F-APR012)", func(t *testing.T) {
		st := testStatusResponse(t)
		st.Supplier.Endpoints = nil
		st.Supplier.TaxID = &tax.Identity{Country: "DK"}
		require.NoError(t, st.Calculate())
		err := rules.Validate(st)
		assert.ErrorContains(t, err, "F-APR012")
	})

	t.Run("inbox-only supplier still passes (pre-endpoint documents)", func(t *testing.T) {
		st := testStatusResponse(t)
		st.Supplier.Endpoints = nil
		st.Supplier.Inboxes = []*org.Inbox{{Scheme: "DK:CVR", Code: "88146328"}}
		require.NoError(t, st.Calculate())
		assert.NoError(t, rules.Validate(st))
	})

	t.Run("supplier without tax ID or identities (F-APR041)", func(t *testing.T) {
		st := testStatusResponse(t)
		st.Supplier.TaxID = nil
		st.Supplier.Identities = nil
		require.NoError(t, st.Calculate())
		err := rules.Validate(st)
		assert.ErrorContains(t, err, "F-APR041")
	})

	t.Run("supplier with a codeless tax ID and explicit endpoint fails (F-APR041)", func(t *testing.T) {
		// The explicit endpoint satisfies F-APR012, so without this rule a
		// supplier with no usable identifier at all would validate.
		st := testStatusResponse(t)
		st.Supplier.TaxID = &tax.Identity{Country: "DK"}
		require.NoError(t, st.Calculate())
		err := rules.Validate(st)
		assert.ErrorContains(t, err, "F-APR041")
	})

	t.Run("supplier with identities and no tax ID passes", func(t *testing.T) {
		st := testStatusResponse(t)
		st.Supplier.TaxID = nil
		st.Supplier.Identities = []*org.Identity{{Key: "dk-cvr", Code: "88146328"}}
		// No tax ID means no derived endpoint, so name an OIOUBL one directly.
		st.Supplier.Endpoints = []*org.Endpoint{{URI: "DK:CVR:88146328"}}
		require.NoError(t, st.Calculate())
		assert.NoError(t, rules.Validate(st))
	})

	t.Run("supplier without name or identities (F-LIB022)", func(t *testing.T) {
		st := testStatusResponse(t)
		st.Supplier.Name = ""
		st.Supplier.Identities = nil
		// Clear the CVR too so this covers the nothing-at-all case; the derived
		// legal identity it would leave has its own case below.
		st.Supplier.TaxID = nil
		require.NoError(t, st.Calculate())
		err := rules.Validate(st)
		assert.ErrorContains(t, err, "F-LIB022")
	})

	t.Run("name-less supplier with a non-legal identity fails (F-LIB022)", func(t *testing.T) {
		// A tax-scope-only identity yields no PartyLegalEntity, so it cannot
		// produce valid OIOUBL and must be rejected. The CVR is cleared so it
		// does not normalize into a legal identity.
		st := testStatusResponse(t)
		st.Supplier.Name = ""
		st.Supplier.TaxID = nil
		st.Supplier.Identities = []*org.Identity{{Scope: org.IdentityScopeTax, Code: "88146328"}}
		require.NoError(t, st.Calculate())
		err := rules.Validate(st)
		assert.ErrorContains(t, err, "F-LIB022")
	})

	t.Run("name-less supplier with only a legal identity fails (F-LIB022)", func(t *testing.T) {
		// A single legal-scope identity becomes cac:PartyLegalEntity/CompanyID, not
		// a PartyName or PartyIdentification, so it does not satisfy F-LIB022.
		st := testStatusResponse(t)
		st.Supplier.Name = ""
		st.Supplier.Identities = []*org.Identity{{Scope: org.IdentityScopeLegal, Code: "88146328"}}
		require.NoError(t, st.Calculate())
		err := rules.Validate(st)
		assert.ErrorContains(t, err, "F-LIB022")
	})

	t.Run("name-less supplier with a party-identification identity passes", func(t *testing.T) {
		// A non-legal, non-tax identity converts to cac:PartyIdentification, which
		// satisfies F-LIB022 without a name.
		st := testStatusResponse(t)
		st.Supplier.Name = ""
		st.Supplier.TaxID = nil
		st.Supplier.Identities = []*org.Identity{{Code: "88146328"}}
		st.Supplier.Endpoints = []*org.Endpoint{{URI: "DK:CVR:88146328"}}
		require.NoError(t, st.Calculate())
		assert.NoError(t, rules.Validate(st))
	})

	t.Run("missing customer", func(t *testing.T) {
		st := testStatusResponse(t)
		st.Customer = nil
		require.NoError(t, st.Calculate())
		err := rules.Validate(st)
		assert.ErrorContains(t, err, "customer is required")
	})

	t.Run("customer without participant or tax ID code fails (F-APR008)", func(t *testing.T) {
		st := testStatusResponse(t)
		st.Customer.Endpoints = nil
		st.Customer.TaxID = &tax.Identity{Country: "DK"}
		require.NoError(t, st.Calculate())
		err := rules.Validate(st)
		assert.ErrorContains(t, err, "F-APR008")
	})

	t.Run("customer without name or identities (F-LIB022)", func(t *testing.T) {
		st := testStatusResponse(t)
		st.Customer.Name = ""
		st.Customer.Identities = nil
		st.Customer.TaxID = nil // cover the nothing-at-all case, as for the supplier
		require.NoError(t, st.Calculate())
		err := rules.Validate(st)
		assert.ErrorContains(t, err, "F-LIB022")
	})

	t.Run("missing line doc", func(t *testing.T) {
		st := testStatusResponse(t)
		st.Lines[0].Doc = nil
		require.NoError(t, st.Calculate())
		err := rules.Validate(st)
		assert.ErrorContains(t, err, "line document reference is required")
	})

	t.Run("unsupported status key (F-APR018)", func(t *testing.T) {
		st := testStatusResponse(t)
		st.Lines[0].Key = bill.StatusLinePaid
		require.NoError(t, st.Calculate())
		err := rules.Validate(st)
		assert.ErrorContains(t, err, "F-APR018")
	})

	t.Run("acknowledged key is supported", func(t *testing.T) {
		st := testStatusResponse(t)
		st.Lines[0].Key = bill.StatusLineAcknowledged
		require.NoError(t, st.Calculate())
		assert.NoError(t, rules.Validate(st))
	})

	t.Run("more than one response line (F-APR051)", func(t *testing.T) {
		st := testStatusResponse(t)
		st.Lines = append(st.Lines, &bill.StatusLine{
			Key: bill.StatusLineAccepted,
			Doc: &org.DocumentRef{Code: "INV1001"},
		})
		require.NoError(t, st.Calculate())
		err := rules.Validate(st)
		assert.ErrorContains(t, err, "F-APR051")
	})

	t.Run("no response line is rejected by core", func(t *testing.T) {
		// A nil lines field never reaches the OIOUBL cardinality rule; GOBL core
		// rejects the empty status first.
		st := testStatusResponse(t)
		st.Lines = nil
		require.NoError(t, st.Calculate())
		err := rules.Validate(st)
		assert.ErrorContains(t, err, "GOBL-BILL-STATUS-04")
		assert.NotContains(t, err.Error(), "F-APR051")
	})

	t.Run("response code extension matching the key passes", func(t *testing.T) {
		st := testStatusResponse(t)
		st.Lines[0].Key = bill.StatusLineRejected
		st.Lines[0].Ext = tax.ExtensionsOf(cbc.CodeMap{oioubl.ExtKeyResponseCode: "ProfileReject"})
		require.NoError(t, st.Calculate())
		assert.NoError(t, rules.Validate(st))
		assert.Equal(t, bill.StatusLineRejected, oioubl.StatusKeyForResponseCode("ProfileReject"))
		assert.Equal(t, cbc.Key(""), oioubl.StatusKeyForResponseCode("Bogus"), "an unknown code maps to nothing")
	})

	t.Run("error key fails the status key rule", func(t *testing.T) {
		st := testStatusResponse(t)
		st.Lines[0].Key = bill.StatusLineError
		require.NoError(t, st.Calculate())
		err := rules.Validate(st)
		assert.ErrorContains(t, err, "status key must be one OIOUBL supports")
	})

	t.Run("response code extension contradicting the key fails", func(t *testing.T) {
		st := testStatusResponse(t)
		st.Lines[0].Key = bill.StatusLineAccepted
		st.Lines[0].Ext = tax.ExtensionsOf(cbc.CodeMap{oioubl.ExtKeyResponseCode: "BusinessReject"})
		require.NoError(t, st.Calculate())
		err := rules.Validate(st)
		assert.ErrorContains(t, err, "must agree with the status key")
	})

	t.Run("customer without a legal identity source fails (F-APR040)", func(t *testing.T) {
		st := testStatusResponse(t)
		st.Customer.TaxID = &tax.Identity{Country: "DE", Code: "111111125"}
		st.Customer.Identities = nil
		require.NoError(t, st.Calculate())
		err := rules.Validate(st)
		assert.ErrorContains(t, err, "F-APR040")
	})

	t.Run("customer with a legal identity and no tax ID passes (F-APR040)", func(t *testing.T) {
		st := testStatusResponse(t)
		st.Customer.TaxID = nil
		st.Customer.Identities = []*org.Identity{{Scope: org.IdentityScopeLegal, Code: "5798009883735"}}
		// No tax ID means no derived endpoint, so name an OIOUBL one directly.
		st.Customer.Endpoints = []*org.Endpoint{{URI: "iso6523-actorid-upis::0088:5798009883735"}}
		require.NoError(t, st.Calculate())
		assert.NoError(t, rules.Validate(st))
	})

	t.Run("non-response status skips F-APR rules", func(t *testing.T) {
		st := testStatusResponse(t)
		st.Type = bill.StatusTypeSystem
		st.Supplier.Endpoints = nil
		st.Customer = nil
		st.Lines[0].Doc = nil
		require.NoError(t, st.Calculate())
		assert.NoError(t, rules.Validate(st))
	})
}
