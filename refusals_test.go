package oioubl_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/invopop/gobl"
	oioubl "github.com/invopop/gobl.dk.oioubl"
	"github.com/invopop/gobl/bill"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestParseRefusesBadInput pins the refusal behaviour for input the converter
// must not touch, so a base-library change cannot start accepting it silently.
func TestParseRefusesBadInput(t *testing.T) {
	order := `<?xml version="1.0" encoding="UTF-8"?>
<Order xmlns="urn:oasis:names:specification:ubl:schema:xsd:Order-2"
  xmlns:cbc="urn:oasis:names:specification:ubl:schema:xsd:CommonBasicComponents-2">
  <cbc:ID>5002701</cbc:ID>
</Order>`
	entity := `<?xml version="1.0"?>
<!DOCTYPE Invoice [ <!ENTITY xxe SYSTEM "file:///etc/hostname"> ]>
<Invoice xmlns="urn:oasis:names:specification:ubl:schema:xsd:Invoice-2"
  xmlns:cbc="urn:oasis:names:specification:ubl:schema:xsd:CommonBasicComponents-2">
  <cbc:ID>&xxe;</cbc:ID>
</Invoice>`

	tests := []struct {
		name string
		doc  string
	}{
		{"order document", order},
		{"external entity", entity},
		{"truncated document", bareInvoice(t)[:100]},
		{"not xml", "this is not an invoice"},
		{"empty", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := oioubl.Parse([]byte(tt.doc))
			require.Error(t, err)
		})
	}
}

// TestConvertRefusesForeignProfile pins the customization gate against a
// document that parses fine but belongs to another profile.
func TestConvertRefusesForeignProfile(t *testing.T) {
	doc := strings.Replace(bareInvoice(t), "OIOUBL-2.1", "urn:fdc:peppol.eu:2017:poacc:billing:3.0", 1)
	in, err := oioubl.ParseInvoice([]byte(doc))
	require.NoError(t, err)
	_, err = in.Convert()
	require.Error(t, err)
	require.Contains(t, err.Error(), "customization id")
}

// TestConvertFailureReturnsNoDocument pins that a failed Convert hands back no
// document: a typed nil pointer in the interface would not compare equal to nil.
func TestConvertFailureReturnsNoDocument(t *testing.T) {
	t.Run("invoice", func(t *testing.T) {
		env := loadTestEnvelope(t, filepath.Join(getConvertPath(), "happy-path_real.json"))
		env.Extract().(*bill.Invoice).Customer = nil
		doc, err := oioubl.Convert(env)
		require.Error(t, err)
		assert.True(t, doc == nil, "got a %T alongside the error", doc)
	})

	t.Run("status", func(t *testing.T) {
		st := testStatus()
		st.Customer = nil
		env, err := gobl.Envelop(st)
		require.NoError(t, err)
		doc, err := oioubl.Convert(env)
		require.Error(t, err)
		assert.True(t, doc == nil, "got a %T alongside the error", doc)
	})
}
