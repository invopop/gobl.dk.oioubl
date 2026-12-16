package oioubl_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	oioubl "github.com/invopop/gobl.dk.oioubl"
	"github.com/invopop/gobl/bill"
	"github.com/invopop/gobl/cbc"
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

// TestConvertRefusesRegisterNameInScheme pins the refusal of an OIOUBL register
// name in iso-scheme-id. The addon's normalizer turns one into its code, but an
// envelope that already declares the addon is not calculated again, so one
// stored before that still reaches the converter. Writing it as ZZZ would
// quietly drop the register.
func TestConvertRefusesRegisterNameInScheme(t *testing.T) {
	for _, name := range []cbc.Code{"DK:CVR", "dk:cvr"} {
		t.Run(name.String(), func(t *testing.T) {
			env := loadTestEnvelope(t, filepath.Join(getConvertPath(), "happy-path_real.json"))
			inv := env.Extract().(*bill.Invoice)
			inv.Supplier.Identities[0].Ext = schemeExt(name)
			digest, err := env.Digest()
			require.NoError(t, err)
			env.Head.Digest = digest

			_, err = oioubl.ConvertInvoice(env)
			require.ErrorIs(t, err, oioubl.ErrRegisterNameInScheme)
			assert.ErrorContains(t, err, fmt.Sprintf(`supplier identity "16356700" has %q, the ISO 6523 code is "0184"`, name))
		})
	}
}
