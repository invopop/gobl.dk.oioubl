package oioubl

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/invopop/gobl.dk.oioubl/addon"
	ubl "github.com/invopop/gobl.ubl"
	"github.com/invopop/gobl/bill"
	"github.com/invopop/gobl/catalogues/iso"
	"github.com/invopop/gobl/cbc"
	"github.com/invopop/gobl/org"
)

// OIOUBL register names for party identifiers (F-LIB179/183/189/195). They
// exist only in the XML: GOBL keeps each register's ISO 6523 code in
// iso-scheme-id, and the addon's table translates between the two.
const (
	schemeDKCVR  = string(addon.RegisterDKCVR)
	schemeDKSE   = string(addon.RegisterDKSE)
	schemeDKCPR  = "DK:CPR"
	schemeDKVANS = "DK:VANS"
	schemeZZZ    = "ZZZ"
)

// icdPattern is the shape of an ISO 6523 code, the only value GOBL's catalogue
// allows in iso-scheme-id.
var icdPattern = regexp.MustCompile(`^\d{4}$`)

// applyParties reworks the parties, their addresses and the delivery: first add
// what the base left out, then fix what it did build.
func (ui *Invoice) applyParties(inv *bill.Invoice) {
	duties := dutiesByCode(inv)
	addPartyDetails(ui.AccountingSupplierParty.Party, inv.Supplier)
	addPartyDetails(ui.AccountingCustomerParty.Party, inv.Customer)
	addContactEmailID(ui.AccountingCustomerParty.Party, inv.Customer)
	if inv.Ordering != nil {
		// The base writes the ordering seller, the party liable for the tax
		// when the supplier is not, as the tax representative.
		addPartyDetails(ui.TaxRepresentativeParty, inv.Ordering.Seller)
	}
	if inv.Payment != nil {
		addPayeeDetails(ui.PayeeParty, inv.Payment.Payee)
	}

	fixParty(ui.AccountingSupplierParty.Party, duties)
	fixParty(ui.AccountingCustomerParty.Party, duties)
	fixParty(ui.PayeeParty, duties)
	fixTaxRepParty(ui.TaxRepresentativeParty, duties)
	if sp := ui.AccountingSupplierParty.Party.ServiceProviderParty; sp != nil {
		fixParty(sp.Party, duties)
	}
	for _, lines := range [][]ubl.InvoiceLine{ui.InvoiceLines, ui.CreditNoteLines} {
		for i := range lines {
			if item := lines[i].Item; item != nil {
				fixParty(item.ManufacturerParty, duties)
			}
		}
	}

	if len(ui.Delivery) > 0 {
		applyDelivery(ui.Delivery[0], inv.Delivery)
	}
}

// checkIdentitySchemes refuses a party identity that names its register the
// way OIOUBL spells it. The addon's normalizer turns such a name into its code,
// but an envelope that already declares the addon is not calculated again, and
// writing the name as ZZZ would drop the register without a word.
func checkIdentitySchemes(inv *bill.Invoice) error {
	for _, rp := range identifiedParties(inv) {
		for _, id := range rp.party.Identities {
			name := id.Ext.Get(iso.ExtKeySchemeID)
			if icd, ok := addon.ICDForRegister(name); ok {
				return fmt.Errorf("%w: %s identity %q has %q, the ISO 6523 code is %q",
					ErrRegisterNameInScheme, rp.role, id.Code, name, icd)
			}
		}
	}
	return nil
}

// rolePlayer is a party and the role it has on the invoice.
type rolePlayer struct {
	role  string
	party *org.Party
}

// identifiedParties lists the parties an invoice has whose identities are read
// from and written to the XML.
func identifiedParties(inv *bill.Invoice) []rolePlayer {
	parties := []rolePlayer{{"supplier", inv.Supplier}, {"customer", inv.Customer}}
	if inv.Payment != nil {
		parties = append(parties, rolePlayer{"payee", inv.Payment.Payee})
	}
	if inv.Ordering != nil {
		parties = append(parties,
			rolePlayer{"ordering seller", inv.Ordering.Seller},
			rolePlayer{"ordering issuer", inv.Ordering.Issuer})
	}
	for i, l := range inv.Lines {
		if l != nil {
			parties = append(parties, rolePlayer{fmt.Sprintf("line %d seller", i+1), l.Seller})
		}
	}
	return slices.DeleteFunc(parties, func(rp rolePlayer) bool { return rp.party == nil })
}

// addPartyDetails copies over the party details the base's NewParty doesn't
// produce: the contact ID, the endpoint and the fuller address.
func addPartyDetails(p *ubl.Party, party *org.Party) {
	if p == nil || party == nil {
		return
	}
	addContactID(p, party)
	setPartyEndpoint(p, party)
	writeAddress(p.PostalAddress, firstAddress(party.Addresses))
}

// addPayeeDetails puts the payee's address and endpoint back. The shared base
// leaves the address out because EN 16931 forbids it; OIOUBL allows it.
func addPayeeDetails(p *ubl.Party, payee *org.Party) {
	if p == nil || payee == nil {
		return
	}
	if p.PostalAddress == nil {
		p.PostalAddress = newPostalAddress(payee.Addresses)
	}
	addPartyDetails(p, payee)
}

// addContactEmailID falls back to the party's email for the contact's cbc:ID
// when no person carries an identity code. The customer contact is mandatory
// (F-INV046) and so is its ID (F-INV051); the OIOUBL contact guideline
// recommends an email as the identifier. The base already wrote the contact
// itself from that email.
func addContactEmailID(p *ubl.Party, party *org.Party) {
	if party == nil || len(party.Emails) == 0 || p.Contact.ID != nil {
		return
	}
	p.Contact.ID = ptr(party.Emails[0].Address)
}

// addContactID adds the mandatory cbc:ID (F-INV051), sourced from the
// first person's identity rather than fabricated.
func addContactID(p *ubl.Party, party *org.Party) {
	if len(party.People) == 0 {
		return
	}
	ids := party.People[0].Identities
	if len(ids) == 0 || ids[0].Code == "" {
		return
	}
	code := ids[0].Code.String()
	if p.Contact == nil {
		p.Contact = &ubl.Contact{}
	}
	p.Contact.ID = ptr(code)
}

// setPartyEndpoint writes the party's NemHandel endpoint as cbc:EndpointID,
// prefixing a CVR or SE value with "DK" (F-LIB180 for CVR; SE follows its
// company-ID rules F-LIB184 and F-LIB196).
func setPartyEndpoint(p *ubl.Party, party *org.Party) {
	// Only an endpoint naming a register OIOUBL accepts may be written (F-LIB179).
	ep := addon.OIOUBLEndpoint(party)
	if ep == nil {
		return
	}
	register, value, ok := addon.SplitEndpointURI(ep.URI)
	if !ok {
		return
	}
	code := value.String()
	if s := register.String(); s == schemeDKCVR || s == schemeDKSE {
		code = dkPrefixed(code)
	}
	p.EndpointID = &ubl.EndpointID{SchemeID: register.String(), Value: code}
}

// dkPrefixed adds the "DK" prefix OIOUBL mandates on CVR and SE values, if absent
// (endpoints F-LIB180, company IDs F-LIB184 and F-LIB196).
func dkPrefixed(value string) string {
	if strings.HasPrefix(value, "DK") {
		return value
	}
	return "DK" + value
}

// applyCompanyID names the register of a company ID. An ISO 6523 code gives it
// where OIOUBL accepts that register in this position; a Danish party that named
// none gets danishScheme; anything else gets ZZZ, OIOUBL's "other" register.
// Only a legal entity (F-LIB189) arrives with a code: the base writes no scheme
// on a tax scheme (F-LIB195), so that is DK:SE on a Danish party and ZZZ on any
// other.
func applyCompanyID(id *ubl.IDType, danish bool, danishScheme string, alsoAllowed ...string) {
	if id == nil {
		return
	}
	scheme := schemeZZZ
	if id.SchemeID == nil {
		if danish {
			scheme = danishScheme
		}
	} else if name := registerName(*id.SchemeID); name == danishScheme || slices.Contains(alsoAllowed, name) {
		scheme = name
	}
	id.SchemeID = ptr(scheme)
	if scheme == schemeDKCVR || scheme == schemeDKSE {
		id.Value = dkPrefixed(id.Value)
	}
}

// listedRegister spells a register name as OIOUBL lists it, in whatever case it
// was given. A name OIOUBL does not list is returned unchanged.
func listedRegister(name string) string {
	upper := strings.ToUpper(name)
	if _, ok := addon.ICDForRegister(cbc.Code(upper)); ok || upper == schemeZZZ {
		return upper
	}
	return name
}

// registerName names the OIOUBL register of an ISO 6523 code, or returns ""
// when the code names none.
func registerName(icd string) string {
	name, _ := addon.RegisterForICD(cbc.Code(icd))
	return name.String()
}

// fixParty corrects a finished party for OIOUBL: DK-prefixed Danish numbers, a
// name falling back to the registered one, and a scheme on every company ID.
func fixParty(p *ubl.Party, duties map[string]exciseDuty) {
	if p == nil {
		return
	}
	if p.PartyName == nil && len(p.PartyIdentification) == 0 {
		if p.PartyLegalEntity != nil && p.PartyLegalEntity.RegistrationName != nil {
			p.PartyName = &ubl.PartyName{
				Name: *p.PartyLegalEntity.RegistrationName,
			}
		}
	}
	if p.PostalAddress != nil && p.PostalAddress.AddressFormatCode == nil {
		// gobl.ubl's NewParty sets only the tax ID's country here, with no AddressFormatCode; stamp the one OIOUBL requires.
		p.PostalAddress.AddressFormatCode = newAddressFormatCode(addressStructuredLax)
	}
	danish := partyIsDanish(p)
	for i := range p.PartyTaxScheme {
		pts := &p.PartyTaxScheme[i]
		applyCompanyID(pts.CompanyID, danish, schemeDKSE)
		applyPartyTaxScheme(pts.TaxScheme, duties)
	}
	if p.PartyLegalEntity != nil {
		if p.PartyLegalEntity.CompanyID == nil {
			// OIOUBL requires CompanyID whenever PartyLegalEntity is present (F-LIB187/189); drop the element rather than leave it incomplete.
			p.PartyLegalEntity = nil
		} else {
			applyCompanyID(p.PartyLegalEntity.CompanyID, danish, schemeDKCVR, schemeDKCPR)
		}
	}
	applyPartyIdentifications(p)
}

// fixTaxRepParty strips a tax representative back to the name, tax scheme and
// address OIOUBL allows there (F-LIB357/358/361/362), then fixes it as usual.
func fixTaxRepParty(p *ubl.Party, duties map[string]exciseDuty) {
	if p == nil {
		return
	}
	p.EndpointID = nil
	p.PartyIdentification = nil
	p.PartyLegalEntity = nil
	p.Contact = nil
	fixParty(p, duties)
}

// applyPartyIdentifications names the register of each PartyIdentification
// and DK-prefixes CVR and SE values (F-LIB184). An ISO 6523 code becomes its
// register's name, or ZZZ where F-LIB183 has none for it: that list holds every
// register an endpoint may name except DK:VANS. No scheme at all is ZZZ too,
// since F-LIB183 requires one. A scheme that is not a code is written as given,
// in OIOUBL's spelling if it names a register.
func applyPartyIdentifications(p *ubl.Party) {
	for i := range p.PartyIdentification {
		id := p.PartyIdentification[i].ID
		if id.SchemeID == nil {
			id.SchemeID = ptr(schemeZZZ)
		} else if icdPattern.MatchString(*id.SchemeID) {
			name := registerName(*id.SchemeID)
			if name == "" || name == schemeDKVANS {
				name = schemeZZZ
			}
			id.SchemeID = ptr(name)
		} else {
			id.SchemeID = ptr(listedRegister(*id.SchemeID))
		}
		if s := *id.SchemeID; s == schemeDKCVR || s == schemeDKSE {
			id.Value = dkPrefixed(id.Value)
		}
	}
}

// partyIsDanish decides DK:SE/DK:CVR vs the ZZZ "other" scheme. The postal
// address country (stamped from the tax identity) is the reliable marker.
func partyIsDanish(p *ubl.Party) bool {
	return p.PostalAddress != nil &&
		p.PostalAddress.Country != nil &&
		p.PostalAddress.Country.IdentificationCode == "DK"
}
