package oioubl_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/invopop/gobl"
	oioubl "github.com/invopop/gobl.dk.oioubl"
	"github.com/invopop/gobl.dk.oioubl/addon"
	"github.com/invopop/gobl/bill"
	"github.com/invopop/gobl/cal"
	"github.com/invopop/gobl/catalogues/iso"
	"github.com/invopop/gobl/cbc"
	"github.com/invopop/gobl/org"
	"github.com/invopop/gobl/tax"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testStatus builds a valid response status: the customer refuses an invoice,
// so the parties keep their original transaction roles. Endpoints and legal
// identities are left for the addon to derive from the Danish tax IDs.
func testStatus() *bill.Status {
	return &bill.Status{
		Regime:    tax.WithRegime("DK"),
		Addons:    tax.WithAddons(oioubl.Addons...),
		Type:      bill.StatusTypeResponse,
		Code:      "RESP001",
		IssueDate: cal.MakeDate(2026, 1, 15),
		Supplier: &org.Party{
			Name:  "Eksempel A/S",
			TaxID: &tax.Identity{Country: "DK", Code: "12345674"},
		},
		Customer: &org.Party{
			Name:  "Kunde ApS",
			TaxID: &tax.Identity{Country: "DK", Code: "88146328"},
		},
		Lines: []*bill.StatusLine{
			{
				Key: bill.StatusLineRejected,
				Doc: &org.DocumentRef{Code: "INV1000"},
			},
		},
	}
}

func convertStatus(t *testing.T, st *bill.Status) *oioubl.ApplicationResponse {
	t.Helper()
	env, err := gobl.Envelop(st)
	require.NoError(t, err)
	ar, err := oioubl.ConvertApplicationResponse(env)
	require.NoError(t, err)
	return ar
}

// TestConvertStatus pins the OIOUBL details the plain conversion leaves empty.
func TestConvertStatus(t *testing.T) {
	ar := convertStatus(t, testStatus())

	assert.Equal(t, "OIOUBL-2.1", ar.CustomizationID)
	require.NotNil(t, ar.ProfileID)
	assert.Equal(t, oioubl.ProfileID, ar.ProfileID.Value)
	require.NotNil(t, ar.ProfileID.SchemeID)
	assert.Equal(t, "urn:oioubl:id:profileid-1.2", *ar.ProfileID.SchemeID)

	// The customer answers, so it sends; the supplier is told.
	require.NotNil(t, ar.SenderParty)
	require.NotNil(t, ar.SenderParty.EndpointID)
	assert.Equal(t, "DK88146328", ar.SenderParty.EndpointID.Value)
	assert.Equal(t, "DK:CVR", ar.SenderParty.EndpointID.SchemeID)
	require.NotNil(t, ar.SenderParty.PartyLegalEntity, "sender requires a PartyLegalEntity (F-APR040)")
	require.NotNil(t, ar.ReceiverParty)
	require.NotNil(t, ar.ReceiverParty.EndpointID)
	assert.Equal(t, "DK12345674", ar.ReceiverParty.EndpointID.Value)

	require.Len(t, ar.DocumentResponse, 1)
	dr := ar.DocumentResponse[0]
	require.NotNil(t, dr.Response)
	require.NotNil(t, dr.Response.ResponseCode)
	assert.Equal(t, "BusinessReject", dr.Response.ResponseCode.Value)
	require.NotNil(t, dr.Response.ResponseCode.ListID)
	assert.Equal(t, "urn:oioubl:codelist:responsecode-1.1", *dr.Response.ResponseCode.ListID)
	require.NotNil(t, dr.Response.ResponseCode.ListAgencyID)
	assert.Equal(t, "320", *dr.Response.ResponseCode.ListAgencyID)
	assert.Equal(t, "1", dr.Response.ReferenceID)
	require.NotNil(t, dr.DocumentReference)
	assert.Equal(t, "INV1000", dr.DocumentReference.ID)
	require.NotNil(t, dr.DocumentReference.DocumentTypeCode)
	assert.Equal(t, "Invoice", dr.DocumentReference.DocumentTypeCode.Value)
	require.NotNil(t, dr.DocumentReference.DocumentTypeCode.ListID)
	assert.Equal(t, "urn:oioubl:codelist:responsedocumenttypecode-1.1", *dr.DocumentReference.DocumentTypeCode.ListID)
	require.NotNil(t, dr.DocumentReference.DocumentTypeCode.ListAgencyID)
	assert.Equal(t, "320", *dr.DocumentReference.DocumentTypeCode.ListAgencyID)
}

// TestConvertStatusCreditNote names the referenced document a CreditNote.
func TestConvertStatusCreditNote(t *testing.T) {
	st := testStatus()
	st.Lines[0].Doc.Type = bill.InvoiceTypeCreditNote
	ar := convertStatus(t, st)
	require.Len(t, ar.DocumentResponse, 1)
	require.NotNil(t, ar.DocumentResponse[0].DocumentReference)
	require.NotNil(t, ar.DocumentResponse[0].DocumentReference.DocumentTypeCode)
	assert.Equal(t, "CreditNote", ar.DocumentResponse[0].DocumentReference.DocumentTypeCode.Value)
}

// TestConvertStatusStandardDocType names a standard-typed reference an Invoice.
func TestConvertStatusStandardDocType(t *testing.T) {
	st := testStatus()
	st.Lines[0].Doc.Type = bill.InvoiceTypeStandard
	ar := convertStatus(t, st)
	require.Len(t, ar.DocumentResponse, 1)
	require.NotNil(t, ar.DocumentResponse[0].DocumentReference)
	require.NotNil(t, ar.DocumentResponse[0].DocumentReference.DocumentTypeCode)
	assert.Equal(t, "Invoice", ar.DocumentResponse[0].DocumentReference.DocumentTypeCode.Value)
}

// TestConvertStatusAddsAddon converts a status that never declared the addon:
// Convert adds it, so its normalizations and rules still run.
func TestConvertStatusAddsAddon(t *testing.T) {
	st := testStatus()
	st.Addons = tax.Addons{}
	ar := convertStatus(t, st)
	require.Len(t, ar.DocumentResponse, 1)
	require.NotNil(t, ar.DocumentResponse[0].Response.ResponseCode)
	assert.Equal(t, "BusinessReject", ar.DocumentResponse[0].Response.ResponseCode.Value)
	require.NotNil(t, ar.SenderParty.EndpointID, "the addon's derived endpoint proves normalization ran")
}

// TestConvertStatusRefusals pins what Convert refuses rather than converts.
func TestConvertStatusRefusals(t *testing.T) {
	t.Run("non-response status type", func(t *testing.T) {
		st := testStatus()
		st.Type = bill.StatusTypeSystem
		env, err := gobl.Envelop(st)
		require.NoError(t, err)
		_, err = oioubl.Convert(env)
		assert.ErrorIs(t, err, oioubl.ErrUnsupportedDocumentType)
	})

	t.Run("missing customer", func(t *testing.T) {
		st := testStatus()
		st.Customer = nil
		env, err := gobl.Envelop(st)
		require.NoError(t, err)
		_, err = oioubl.Convert(env)
		assert.ErrorContains(t, err, "customer is required")
	})

	t.Run("response code extension contradicting the key", func(t *testing.T) {
		st := testStatus()
		st.Lines[0].Key = bill.StatusLineAccepted
		st.Lines[0].Ext = tax.ExtensionsOf(cbc.CodeMap{addon.ExtKeyResponseCode: "BusinessReject"})
		env, err := gobl.Envelop(st)
		require.NoError(t, err)
		_, err = oioubl.Convert(env)
		assert.ErrorContains(t, err, "must agree with the status key")
	})

	t.Run("unsupported referenced document type is refused", func(t *testing.T) {
		// Emitting it would relabel the reference as an Invoice on the wire.
		st := testStatus()
		st.Lines[0].Doc.Type = bill.InvoiceTypeDebitNote
		env, err := gobl.Envelop(st)
		require.NoError(t, err)
		_, err = oioubl.Convert(env)
		assert.ErrorContains(t, err, "must be standard or credit-note")
	})

	t.Run("error key is not an OIOUBL status key", func(t *testing.T) {
		// Every negative OIOUBL answer is a definitive rejection; a status
		// keyed error has no honest wire code and is refused.
		st := testStatus()
		st.Lines[0].Key = bill.StatusLineError
		env, err := gobl.Envelop(st)
		require.NoError(t, err)
		_, err = oioubl.Convert(env)
		assert.ErrorContains(t, err, "status key must be one OIOUBL supports")
	})

	t.Run("response code outside the codelist", func(t *testing.T) {
		st := testStatus()
		st.Lines[0].Ext = tax.ExtensionsOf(cbc.CodeMap{addon.ExtKeyResponseCode: "BusinesReject"})
		env, err := gobl.Envelop(st)
		require.NoError(t, err)
		_, err = oioubl.Convert(env)
		assert.Error(t, err, "a typo'd code must not reach the wire")
	})

	t.Run("customer without a legal identity source (F-APR040)", func(t *testing.T) {
		st := testStatus()
		st.Customer = &org.Party{
			Name:      "Beispiel GmbH",
			TaxID:     &tax.Identity{Country: "DE", Code: "111111125"},
			Endpoints: []*org.Endpoint{{URI: "iso6523-actorid-upis::0088:4035811991021"}},
		}
		env, err := gobl.Envelop(st)
		require.NoError(t, err)
		_, err = oioubl.Convert(env)
		assert.ErrorContains(t, err, "F-APR040")
	})

	t.Run("non-bill document", func(t *testing.T) {
		env, err := gobl.Envelop(&org.Party{Name: "Eksempel A/S"})
		require.NoError(t, err)
		_, err = oioubl.Convert(env)
		assert.ErrorIs(t, err, oioubl.ErrUnsupportedDocumentType)
	})

	t.Run("invoice envelope through ConvertApplicationResponse", func(t *testing.T) {
		env := loadTestEnvelope(t, filepath.Join(getConvertPath(), "dk-bank.json"))
		_, err := oioubl.ConvertApplicationResponse(env)
		assert.ErrorContains(t, err, "expected application response")
	})

	t.Run("invoice XML through ParseApplicationResponse", func(t *testing.T) {
		data, err := os.ReadFile(filepath.Join(getParsePath(), "invoice-bare.xml"))
		require.NoError(t, err)
		_, err = oioubl.ParseApplicationResponse(data)
		assert.ErrorContains(t, err, "expected application response")
	})
}

// TestConvertStatusEndpointSelection pins that the wire endpoint is the
// OIOUBL-register one, not whichever endpoint happens to come first.
func TestConvertStatusEndpointSelection(t *testing.T) {
	st := testStatus()
	st.Customer.Endpoints = []*org.Endpoint{
		{URI: "mailto:faktura@kunde.dk"},
		{URI: "iso6523-actorid-upis::0088:5798009883735"},
	}
	ar := convertStatus(t, st)
	require.NotNil(t, ar.SenderParty.EndpointID)
	assert.Equal(t, "GLN", ar.SenderParty.EndpointID.SchemeID)
	assert.Equal(t, "5798009883735", ar.SenderParty.EndpointID.Value)
}

// TestStatusRoundTrip converts a status out to OIOUBL and parses it back:
// the wire-only DK prefixes and the code mapping must cancel out.
func TestStatusRoundTrip(t *testing.T) {
	ar := convertStatus(t, testStatus())
	data, err := oioubl.Bytes(ar)
	require.NoError(t, err)

	parsed, err := oioubl.ParseApplicationResponse(data)
	require.NoError(t, err)
	env, err := parsed.Convert()
	require.NoError(t, err)
	st, ok := env.Extract().(*bill.Status)
	require.True(t, ok)

	assert.Equal(t, bill.StatusTypeResponse, st.Type)
	assert.Equal(t, cbc.Code("RESP001"), st.Code)
	require.Len(t, st.Lines, 1)
	assert.Equal(t, bill.StatusLineRejected, st.Lines[0].Key)
	assert.Equal(t, cbc.Code("BusinessReject"), st.Lines[0].Ext.Get(addon.ExtKeyResponseCode))
	require.NotNil(t, st.Lines[0].Doc)
	assert.Equal(t, cbc.Code("INV1000"), st.Lines[0].Doc.Code)
	require.NotNil(t, st.Supplier.TaxID)
	assert.Equal(t, cbc.Code("12345674"), st.Supplier.TaxID.Code, "the wire-only DK prefix must not survive the round trip")
	require.NotNil(t, st.Customer.TaxID)
	assert.Equal(t, cbc.Code("88146328"), st.Customer.TaxID.Code)
}

// TestStatusRoundTripCreditNote pins that the referenced document's type
// survives the round trip: the generic parser never reads OIOUBL's
// DocumentTypeCode, so the parse restores it.
func TestStatusRoundTripCreditNote(t *testing.T) {
	st := testStatus()
	st.Lines[0].Doc.Type = bill.InvoiceTypeCreditNote
	ar := convertStatus(t, st)
	data, err := oioubl.Bytes(ar)
	require.NoError(t, err)

	parsed, err := oioubl.ParseApplicationResponse(data)
	require.NoError(t, err)
	env, err := parsed.Convert()
	require.NoError(t, err)
	out, ok := env.Extract().(*bill.Status)
	require.True(t, ok)

	require.Len(t, out.Lines, 1)
	require.NotNil(t, out.Lines[0].Doc)
	assert.Equal(t, bill.InvoiceTypeCreditNote, out.Lines[0].Doc.Type)
}

// TestStatusRoundTripGLNIdentity pins the identity decorations on parse: a GLN
// legal identity goes out as a ZZZ CompanyID (F-LIB189) with the register named
// on the endpoint, and parsing must restore GLN as its ISO 6523 code, 0088.
func TestStatusRoundTripGLNIdentity(t *testing.T) {
	st := testStatus()
	st.Customer = &org.Party{
		Name: "Den Lille Skole",
		Identities: []*org.Identity{{
			Scope: org.IdentityScopeLegal,
			Code:  "5798009883735",
			Ext:   tax.ExtensionsOf(cbc.CodeMap{iso.ExtKeySchemeID: "0088"}),
		}},
		Endpoints: []*org.Endpoint{{URI: "iso6523-actorid-upis::0088:5798009883735"}},
	}
	ar := convertStatus(t, st)
	data, err := oioubl.Bytes(ar)
	require.NoError(t, err)

	parsed, err := oioubl.ParseApplicationResponse(data)
	require.NoError(t, err)
	env, err := parsed.Convert()
	require.NoError(t, err)
	out, ok := env.Extract().(*bill.Status)
	require.True(t, ok)

	require.NotNil(t, out.Customer)
	require.Len(t, out.Customer.Identities, 1)
	id := out.Customer.Identities[0]
	assert.Equal(t, "0088", id.Ext.Get(iso.ExtKeySchemeID).String(),
		"the ZZZ scheme must recover to the endpoint's register")
	assert.Equal(t, cbc.Code("5798009883735"), id.Code)
}

// A response stored before register names became codes may still name one in
// iso-scheme-id. It is signed, so it is never calculated again; it converts as
// if the normalizer had run, and the caller's envelope is left as it was.
func TestConvertStoredStatusRegisterName(t *testing.T) {
	env, err := gobl.Envelop(testStatus())
	require.NoError(t, err)
	st := env.Extract().(*bill.Status)
	require.Len(t, st.Customer.Identities, 1)
	legal := st.Customer.Identities[0]
	require.Equal(t, org.IdentityScopeLegal, legal.Scope)
	legal.Ext = schemeExt("DK:CVR")
	signAsStored(t, env)

	ar, err := oioubl.ConvertApplicationResponse(env)
	require.NoError(t, err)

	require.NotNil(t, ar.SenderParty.PartyLegalEntity)
	id := ar.SenderParty.PartyLegalEntity.CompanyID
	require.NotNil(t, id)
	require.NotNil(t, id.SchemeID)
	assert.Equal(t, "DK:CVR", *id.SchemeID)
	assert.Equal(t, "DK88146328", id.Value)
	assert.Equal(t, cbc.Code("DK:CVR"), legal.Ext.Get(iso.ExtKeySchemeID))
	assert.NoError(t, env.Validate(), "the digest no longer matches: the document was changed")
}

// TestConvertStatusCodes pins the wire code and profile each status key
// produces, and that the extension overrides the key.
func TestConvertStatusCodes(t *testing.T) {
	tests := []struct {
		name        string
		key         cbc.Key
		ext         cbc.Code
		wantCode    string
		wantProfile string
		wantScheme  string
	}{
		{name: "accepted", key: bill.StatusLineAccepted, wantCode: "BusinessAccept", wantProfile: oioubl.ProfileID, wantScheme: "urn:oioubl:id:profileid-1.2"},
		{name: "rejected", key: bill.StatusLineRejected, wantCode: "BusinessReject", wantProfile: oioubl.ProfileID, wantScheme: "urn:oioubl:id:profileid-1.2"},
		// Acknowledged means TechnicalAccept (the schematron refuses ProfileAccept,
		// F-APR018), with its own profile whose scheme only exists from
		// profileid-1.4 on (F-APR057 / F-APR058, F-LIB302).
		{name: "acknowledged", key: bill.StatusLineAcknowledged, wantCode: "TechnicalAccept", wantProfile: "Procurement-TecRes-1.0", wantScheme: "urn:oioubl:id:profileid-1.6"},
		{name: "technical reject via the extension", key: bill.StatusLineRejected, ext: "TechnicalReject", wantCode: "TechnicalReject", wantProfile: "NONE", wantScheme: "urn:oioubl:id:profileid-1.2"},
		{name: "profile reject via the extension", key: bill.StatusLineRejected, ext: "ProfileReject", wantCode: "ProfileReject", wantProfile: "NONE", wantScheme: "urn:oioubl:id:profileid-1.2"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			st := testStatus()
			st.Lines[0].Key = test.key
			if test.ext != "" {
				st.Lines[0].Ext = tax.ExtensionsOf(cbc.CodeMap{addon.ExtKeyResponseCode: test.ext})
			}
			ar := convertStatus(t, st)
			require.Len(t, ar.DocumentResponse, 1)
			require.NotNil(t, ar.DocumentResponse[0].Response.ResponseCode)
			assert.Equal(t, test.wantCode, ar.DocumentResponse[0].Response.ResponseCode.Value)
			require.NotNil(t, ar.ProfileID)
			assert.Equal(t, test.wantProfile, ar.ProfileID.Value)
			require.NotNil(t, ar.ProfileID.SchemeID)
			assert.Equal(t, test.wantScheme, *ar.ProfileID.SchemeID)
		})
	}
}

// TestParseApplicationResponse runs every fixture under
// test/data/parse/responses against its golden GOBL output.
func TestParseApplicationResponse(t *testing.T) {
	responsePath := filepath.Join(getParsePath(), "responses")
	fixtures, err := filepath.Glob(filepath.Join(responsePath, "*.xml"))
	require.NoError(t, err)
	require.NotEmpty(t, fixtures, "no response fixtures found")

	for _, fixture := range fixtures {
		inName := filepath.Base(fixture)
		t.Run(inName, func(t *testing.T) {
			data, err := os.ReadFile(fixture)
			require.NoError(t, err)

			ar, err := oioubl.ParseApplicationResponse(data)
			require.NoError(t, err)

			env, err := ar.Convert()
			require.NoError(t, err)

			out, err := json.MarshalIndent(env.Extract(), "", "\t")
			require.NoError(t, err)
			out = append(out, '\n')

			outPath := filepath.Join(responsePath, "out", strings.Replace(inName, ".xml", ".json", 1))
			if *update {
				require.NoError(t, os.WriteFile(outPath, out, 0644))
			}
			expected, err := os.ReadFile(outPath)
			assert.NoError(t, err)
			assert.JSONEq(t, string(expected), string(out), "Output should match the expected GOBL JSON. Update with --update flag.")
		})
	}
}

// TestParseApplicationResponseZZZ pins that a ZZZ register, OIOUBL's "none of
// the listed ones", leaves the parsed identity without a scheme, as an
// invoice's does.
func TestParseApplicationResponseZZZ(t *testing.T) {
	fixture, err := os.ReadFile(filepath.Join(getParsePath(), "responses", "application-response.xml"))
	require.NoError(t, err)

	tests := []struct {
		name     string
		wire     string
		zzz      string
		party    func(*bill.Status) *org.Party
		wantCode cbc.Code
	}{
		{
			name:     "sender party identification",
			wire:     `<cbc:ID schemeAgencyID="9" schemeID="GLN">5798009811578</cbc:ID>`,
			zzz:      `<cbc:ID schemeID="ZZZ">KUNDE-42</cbc:ID>`,
			party:    func(st *bill.Status) *org.Party { return st.Customer },
			wantCode: "KUNDE-42",
		},
		{
			name:     "receiver party identification",
			wire:     `<cbc:ID schemeID="GLN">5798009814203</cbc:ID>`,
			zzz:      `<cbc:ID schemeID="ZZZ">LEV-7</cbc:ID>`,
			party:    func(st *bill.Status) *org.Party { return st.Supplier },
			wantCode: "LEV-7",
		},
		{
			// 12345 is not the sender's GLN endpoint, so no register is recovered.
			name:     "sender legal entity",
			wire:     `<cbc:CompanyID schemeID="DK:CVR">DK16356697</cbc:CompanyID>`,
			zzz:      `<cbc:CompanyID schemeID="ZZZ">12345</cbc:CompanyID>`,
			party:    func(st *bill.Status) *org.Party { return st.Customer },
			wantCode: "12345",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Contains(t, string(fixture), tt.wire)
			data := strings.Replace(string(fixture), tt.wire, tt.zzz, 1)
			ar, err := oioubl.ParseApplicationResponse([]byte(data))
			require.NoError(t, err)
			env, err := ar.Convert()
			require.NoError(t, err)
			st, ok := env.Extract().(*bill.Status)
			require.True(t, ok)

			var found *org.Identity
			for _, id := range tt.party(st).Identities {
				if id.Code == tt.wantCode {
					found = id
				}
			}
			require.NotNil(t, found, "identity %s not parsed", tt.wantCode)
			assert.Empty(t, found.Ext.Get(iso.ExtKeySchemeID), "ZZZ names no register to keep")
		})
	}
}

// TestParseResponseCodes pins how each of the five response codes OIOUBL
// accepts lands on GOBL's three status keys, with the wire code kept in the
// extension.
func TestParseResponseCodes(t *testing.T) {
	fixture, err := os.ReadFile(filepath.Join(getParsePath(), "responses", "application-response.xml"))
	require.NoError(t, err)

	tests := []struct {
		code    string
		wantKey cbc.Key
	}{
		{code: "BusinessAccept", wantKey: bill.StatusLineAccepted},
		{code: "BusinessReject", wantKey: bill.StatusLineRejected},
		{code: "TechnicalAccept", wantKey: bill.StatusLineAcknowledged},
		{code: "ProfileReject", wantKey: bill.StatusLineRejected},
		{code: "TechnicalReject", wantKey: bill.StatusLineRejected},
	}
	for _, test := range tests {
		t.Run(test.code, func(t *testing.T) {
			data := strings.Replace(string(fixture), "BusinessReject", test.code, 1)
			ar, err := oioubl.ParseApplicationResponse([]byte(data))
			require.NoError(t, err)

			env, err := ar.Convert()
			require.NoError(t, err)
			st, ok := env.Extract().(*bill.Status)
			require.True(t, ok)
			require.Len(t, st.Lines, 1)
			assert.Equal(t, test.wantKey, st.Lines[0].Key)
			assert.Equal(t, test.code, st.Lines[0].Ext.Get(addon.ExtKeyResponseCode).String())
		})
	}

	t.Run("unknown code is refused", func(t *testing.T) {
		data := strings.Replace(string(fixture), "BusinessReject", "MaybeLater", 1)
		ar, err := oioubl.ParseApplicationResponse([]byte(data))
		require.NoError(t, err)

		_, err = ar.Convert()
		assert.ErrorContains(t, err, "unknown OIOUBL response code")
	})

	t.Run("ProfileAccept is refused, as the schematron excludes it (F-APR018)", func(t *testing.T) {
		data := strings.Replace(string(fixture), "BusinessReject", "ProfileAccept", 1)
		ar, err := oioubl.ParseApplicationResponse([]byte(data))
		require.NoError(t, err)

		_, err = ar.Convert()
		assert.ErrorContains(t, err, "unknown OIOUBL response code")
	})

	t.Run("unsupported referenced document type is refused", func(t *testing.T) {
		data := strings.Replace(string(fixture), ">Invoice<", ">Reminder<", 1)
		ar, err := oioubl.ParseApplicationResponse([]byte(data))
		require.NoError(t, err)

		_, err = ar.Convert()
		assert.ErrorContains(t, err, "unsupported referenced document type")
	})

	t.Run("missing document type is refused (F-APR024)", func(t *testing.T) {
		data := strings.Replace(string(fixture),
			`<cbc:DocumentTypeCode listAgencyID="320" listID="urn:oioubl:codelist:responsedocumenttypecode-1.1">Invoice</cbc:DocumentTypeCode>`, "", 1)
		ar, err := oioubl.ParseApplicationResponse([]byte(data))
		require.NoError(t, err)

		_, err = ar.Convert()
		assert.ErrorContains(t, err, "names no document type")
	})

	t.Run("missing response code is refused", func(t *testing.T) {
		data := strings.Replace(string(fixture),
			`<cbc:ResponseCode listAgencyID="320" listID="urn:oioubl:codelist:responsecode-1.1">BusinessReject</cbc:ResponseCode>`, "", 1)
		ar, err := oioubl.ParseApplicationResponse([]byte(data))
		require.NoError(t, err)

		_, err = ar.Convert()
		assert.ErrorContains(t, err, "carries no response code")
	})

	t.Run("response failing the addon's rules is refused", func(t *testing.T) {
		data := strings.Replace(string(fixture),
			`<cbc:EndpointID schemeAgencyID="9" schemeID="GLN">5798009811578</cbc:EndpointID>`, "", 1)
		ar, err := oioubl.ParseApplicationResponse([]byte(data))
		require.NoError(t, err)

		_, err = ar.Convert()
		assert.ErrorContains(t, err, "endpoint is required")
	})

	t.Run("unsupported customization id is refused", func(t *testing.T) {
		data := strings.Replace(string(fixture), "OIOUBL-2.01",
			"urn:fdc:peppol.eu:poacc:trns:invoice_response:3", 1)
		ar, err := oioubl.ParseApplicationResponse([]byte(data))
		require.NoError(t, err)

		_, err = ar.Convert()
		assert.ErrorIs(t, err, oioubl.ErrUnsupportedCustomizationID)
	})
}
