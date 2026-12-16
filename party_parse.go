package oioubl

import (
	"strings"

	"github.com/invopop/gobl.dk.oioubl/addon"
	ubl "github.com/invopop/gobl.ubl"
	"github.com/invopop/gobl/catalogues/iso"
	"github.com/invopop/gobl/cbc"
	"github.com/invopop/gobl/org"
	"github.com/invopop/gobl/regimes/dk"
)

// stripParties reverses the wire-only DK prefix OIOUBL puts on Danish company
// numbers (F-LIB180/184/190/196).
func (ui *Invoice) stripParties() {
	stripParty(ui.AccountingSupplierParty.Party)
	stripParty(ui.AccountingCustomerParty.Party)
	stripParty(ui.PayeeParty)
	stripParty(ui.TaxRepresentativeParty)
}

func stripParty(p *ubl.Party) {
	if p == nil {
		return
	}
	stripBlankContact(p.Contact)
	if ep := p.EndpointID; ep != nil {
		ep.SchemeID = listedRegister(ep.SchemeID)
		ep.Value = dkUnprefixed(ep.SchemeID, ep.Value)
	}
	for i := range p.PartyIdentification {
		stripRegister(p.PartyIdentification[i].ID)
	}
	for i := range p.PartyTaxScheme {
		pts := &p.PartyTaxScheme[i]
		stripRegister(pts.CompanyID)
		stripTaxScheme(pts.TaxScheme)
	}
	if p.PartyLegalEntity != nil {
		stripRegister(p.PartyLegalEntity.CompanyID)
	}
}

// stripRegister spells an ID's register as OIOUBL lists it and takes the
// wire-only DK prefix off its value.
func stripRegister(id *ubl.IDType) {
	if id == nil || id.SchemeID == nil {
		return
	}
	id.SchemeID = ptr(listedRegister(*id.SchemeID))
	id.Value = dkUnprefixed(*id.SchemeID, id.Value)
}

// stripBlankContact drops contact fields that hold only whitespace. OIOUBL
// senders write empty elements freely, and the generic parser reads one as a
// present-but-blank phone or email, which then fails validation.
func stripBlankContact(c *ubl.Contact) {
	if c == nil {
		return
	}
	for _, field := range []**string{&c.ID, &c.Name, &c.Telephone, &c.ElectronicMail} {
		if *field != nil && strings.TrimSpace(**field) == "" {
			*field = nil
		}
	}
}

// addPartyContact keeps the contact's ID, which the generic parser drops --
// it reads Contact/Name but not Contact/ID (F-INV051).
func addPartyContact(p *org.Party, wire *ubl.Party) {
	if p == nil || wire == nil || wire.Contact == nil || wire.Contact.ID == nil || len(p.People) == 0 {
		return
	}
	code := *wire.Contact.ID
	if code == "" {
		return
	}
	p.People[0].Identities = []*org.Identity{{Code: cbc.Code(code)}}
}

// recoverIdentityScheme puts back the register a ZZZ company id came from.
// OIOUBL's code list for PartyLegalEntity/CompanyID has no entry for schemes
// like GLN (F-LIB189), so a sender writes ZZZ there and names the real register
// on EndpointID instead. Only an endpoint carrying the very same value says
// anything about the identity, so nothing else disturbs ZZZ.
func recoverIdentityScheme(p *org.Party, wire *ubl.Party) {
	if p == nil || wire == nil || wire.EndpointID == nil {
		return
	}
	scheme := wire.EndpointID.SchemeID
	if scheme == "" || scheme == schemeZZZ {
		return
	}
	for _, id := range p.Identities {
		if id == nil || id.Ext.Get(iso.ExtKeySchemeID).String() != schemeZZZ {
			continue
		}
		// stripParties has already unprefixed the endpoint, as it did the
		// identity. Participant identifiers compare case-insensitively, so a
		// sender that lowercased either still names one address.
		if !strings.EqualFold(id.Code.String(), wire.EndpointID.Value) {
			continue
		}
		id.Ext = id.Ext.Set(iso.ExtKeySchemeID, cbc.Code(scheme))
	}
}

// markLegalIdentity marks which identity is the official company number. Only
// CVR and CPR count: OIOUBL allows no other scheme there (F-LIB189).
func markLegalIdentity(p *org.Party) {
	if p == nil {
		return
	}
	// The regime's supplier rule reads the type, not the scheme, so mark every
	// CPR -- including one the generic parser has already scoped.
	for _, id := range p.Identities {
		if id != nil && id.Ext.Get(iso.ExtKeySchemeID).String() == schemeDKCPR {
			id.Type = dk.IdentityTypeCPR
		}
	}
	if hasLegalIdentity(p) {
		return
	}
	for _, id := range p.Identities {
		if id == nil {
			continue
		}
		switch id.Ext.Get(iso.ExtKeySchemeID).String() {
		case schemeDKCVR, schemeDKCPR:
			id.Scope = org.IdentityScopeLegal
			return
		}
	}
}

// codeIdentitySchemes puts back the ISO 6523 code GOBL keeps in iso-scheme-id
// where the generic parser copied OIOUBL's register name. ZZZ, the "other"
// register, has no code, so it leaves no scheme; a name with no code is kept
// as it came. An SE number gets back the DK that stripParties took off, since
// under 0198 the prefix is part of the identifier.
func codeIdentitySchemes(p *org.Party) {
	if p == nil {
		return
	}
	for _, id := range p.Identities {
		name := id.Ext.Get(iso.ExtKeySchemeID)
		if name == schemeZZZ {
			id.Ext = id.Ext.Delete(iso.ExtKeySchemeID)
			continue
		}
		icd, ok := addon.ICDForRegister(name)
		if !ok {
			continue
		}
		id.Ext = id.Ext.Set(iso.ExtKeySchemeID, icd)
		if name.String() == schemeDKSE {
			id.Code = cbc.Code(dkPrefixed(id.Code.String()))
		}
	}
}

func hasLegalIdentity(p *org.Party) bool {
	for _, id := range p.Identities {
		if id != nil && id.Scope == org.IdentityScopeLegal {
			return true
		}
	}
	return false
}

// dkUnprefixed strips the wire-only "DK" prefix from a Danish company number,
// leaving every other scheme alone.
func dkUnprefixed(schemeID, value string) string {
	switch schemeID {
	case schemeDKCVR, schemeDKSE:
		return strings.TrimPrefix(value, "DK")
	}
	return value
}
