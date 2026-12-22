// Package sarxml turns a confirmed draft plus the bank's config into one
// FinCEN SAR batch file (one SAR per batch) and checks it against FinCEN's
// schema with moov-io/fincen. Deterministic code only.
package sarxml

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/moov-io/fincen"
	"github.com/moov-io/fincen/pkg/batch"
	"github.com/moov-io/fincen/pkg/schema"
	sa "github.com/moov-io/fincen/pkg/suspicious_activity"

	"github.com/MAKaminski/sar-filer/sar-filer/internal/model"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/rules"
)

// Built is the frozen file.
type Built struct {
	XML      []byte
	SHA256   string
	FileName string
}

// FileName follows the blueprint: SARXST.<UTC timestamp>.<SDTM user>.xml
func FileName(now time.Time, sdtmUser string) string {
	if sdtmUser == "" {
		sdtmUser = "LOCAL"
	}
	return fmt.Sprintf("SARXST.%s.%s.xml", now.UTC().Format("20060102T150405"), sdtmUser)
}

var nonDigit = regexp.MustCompile(`\D`)

func digits(s string) string { return nonDigit.ReplaceAllString(s, "") }

func ymd(iso string) string { return strings.ReplaceAll(iso, "-", "") }

// regulatorCode maps the wizard's regulator names to FinCEN PrimaryRegulatorTypeCode.
func regulatorCode(name string) string {
	switch strings.ToUpper(name) {
	case "FRB", "FEDERAL RESERVE":
		return "1"
	case "FDIC":
		return "2"
	case "IRS":
		return "3"
	case "NCUA":
		return "4"
	case "OCC":
		return "6"
	case "SEC":
		return "7"
	case "CFTC":
		return "9"
	case "FHFA":
		return "13"
	}
	return "99"
}

func str(f model.Fields, path string) string {
	v, ok := f[path]
	if !ok || v.Value == nil {
		return ""
	}
	switch t := v.Value.(type) {
	case string:
		return t
	case float64:
		return fmt.Sprintf("%.0f", t)
	case bool:
		if t {
			return "true"
		}
		return "false"
	}
	return fmt.Sprint(v.Value)
}

func flag(f model.Fields, path string) bool {
	v, ok := f[path]
	if !ok {
		return false
	}
	b, _ := v.Value.(bool)
	return b
}

func ind() *fincen.ValidateIndicatorNullType {
	return fincen.Ptr(fincen.ValidateIndicatorNullType("Y"))
}

func addressOf(i model.Institution) *sa.AddressType {
	country := i.Country
	if country == "" {
		country = "US"
	}
	return &sa.AddressType{
		RawStreetAddress1Text: fincen.Ptr(fincen.RestrictString100(i.Street)),
		RawCityText:           fincen.Ptr(fincen.RestrictString50(i.City)),
		RawStateCodeText:      fincen.Ptr(fincen.RestrictString3(i.State)),
		RawZIPCode:            fincen.Ptr(fincen.RestrictString9(digits(i.ZIP))),
		RawCountryCodeText:    fincen.Ptr(fincen.RestrictString2(country)),
	}
}

func legalName(n string) *sa.PartyNameType {
	return &sa.PartyNameType{PartyNameTypeCode: fincen.Ptr(sa.ValidatePartyNameCodeType("L")), RawPartyFullName: fincen.Ptr(fincen.RestrictString150(n))}
}

func ident(code, number string) *sa.PartyIdentificationType {
	if code != sa.PartyITCTCC { // a transmitter control code is alphanumeric
		number = digits(number)
	}
	return &sa.PartyIdentificationType{
		PartyIdentificationNumberText: fincen.Ptr(fincen.RestrictString25(number)),
		PartyIdentificationTypeCode:   fincen.Ptr(sa.ValidatePartyIdentificationCodeType(code)),
	}
}

// Build renders the batch. It does not check readiness; call rules.Check first.
func Build(bank *model.Bank, f *model.Filing, now time.Time) (*Built, error) {
	cfg := bank.Config
	filer := cfg.FilingInstitution
	if filer.LegalName == "" {
		filer.LegalName = bank.LegalName
	}
	if filer.TIN == "" {
		filer.TIN = bank.TIN
	}
	if filer.Regulator == "" {
		filer.Regulator = bank.Regulator
	}
	if filer.RSSDID == "" {
		filer.RSSDID = bank.RSSDID
	}
	transmitter := filer
	if cfg.Transmitter == "vendor" && cfg.Vendor != nil {
		transmitter = *cfg.Vendor
	}

	// 35 Transmitter: TIN (4) and Transmitter Control Code (28).
	p35 := &sa.PartyType{ActivityPartyTypeCode: sa.PartyTransmitter}
	p35.PartyName = []*sa.PartyNameType{legalName(transmitter.LegalName)}
	p35.Address = []*sa.AddressType{addressOf(transmitter)}
	p35.PhoneNumber = []*sa.PhoneNumberType{{PhoneNumberText: fincen.Ptr(fincen.RestrictString16(digits(firstNonEmpty(transmitter.Phone, cfg.ContactOffice.Phone))))}}
	p35.PartyIdentification = []*sa.PartyIdentificationType{ident(sa.PartyITCTIN, transmitter.TIN), ident(sa.PartyITCTCC, cfg.TCC())}

	// 37 Transmitter contact.
	p37 := &sa.PartyType{ActivityPartyTypeCode: sa.PartyTransmitterContact}
	p37.PartyName = []*sa.PartyNameType{legalName(firstNonEmpty(cfg.ContactOffice.Name, transmitter.LegalName))}

	// 30 Filing institution: EIN (2), RSSD (10), depository institution (type 2).
	p30 := &sa.PartyType{ActivityPartyTypeCode: sa.PartyFilingInstitution}
	p30.PrimaryRegulatorTypeCode = fincen.Ptr(sa.ValidateFederalRegulatorCodeType(regulatorCode(filer.Regulator)))
	p30.PartyName = []*sa.PartyNameType{legalName(filer.LegalName)}
	p30.Address = []*sa.AddressType{addressOf(filer)}
	p30.PartyIdentification = []*sa.PartyIdentificationType{ident(sa.PartyITCFIN, filer.TIN)}
	if filer.RSSDID != "" {
		p30.PartyIdentification = append(p30.PartyIdentification, ident("10", filer.RSSDID))
	}
	p30.OrganizationClassificationTypeSubtype = []*sa.OrganizationClassificationTypeSubtypeType{{OrganizationTypeID: fincen.Ptr(fincen.ValidateOrganizationCodeType(2))}}

	// 8 Designated contact office.
	p8 := &sa.PartyType{ActivityPartyTypeCode: sa.PartyContactOffice}
	p8.PartyName = []*sa.PartyNameType{legalName(firstNonEmpty(cfg.ContactOffice.Name, "BSA Department"))}
	p8.PhoneNumber = []*sa.PhoneNumberType{{PhoneNumberText: fincen.Ptr(fincen.RestrictString16(digits(cfg.ContactOffice.Phone)))}}

	// 34 Financial institution where activity occurred (the filer), with branch (46).
	p34 := &sa.PartyType{ActivityPartyTypeCode: sa.PartyFinancialInstitution}
	p34.PrimaryRegulatorTypeCode = p30.PrimaryRegulatorTypeCode
	p34.PartyName = []*sa.PartyNameType{legalName(filer.LegalName)}
	p34.Address = []*sa.AddressType{addressOf(filer)}
	p34.PartyIdentification = []*sa.PartyIdentificationType{ident(sa.PartyITCFIN, filer.TIN)}
	p34.OrganizationClassificationTypeSubtype = []*sa.OrganizationClassificationTypeSubtypeType{{OrganizationTypeID: fincen.Ptr(fincen.ValidateOrganizationCodeType(2))}}
	if branch := str(f.Fields, "where.branch"); branch != "" {
		baddr := addressOf(filer)
		if ba := str(f.Fields, "where.branch_address"); ba != "" {
			baddr = &sa.AddressType{RawStreetAddress1Text: fincen.Ptr(fincen.RestrictString100(ba)), RawCityText: fincen.Ptr(fincen.RestrictString50(filer.City)), RawStateCodeText: fincen.Ptr(fincen.RestrictString3(filer.State)), RawZIPCode: fincen.Ptr(fincen.RestrictString9(digits(filer.ZIP))), RawCountryCodeText: fincen.Ptr(fincen.RestrictString2("US"))}
		}
		p34.PartyAssociation = []*sa.PartyAssociationType{{Party: []*sa.AssociationParty{{
			ActivityPartyTypeCode: sa.PartyBranch,
			PayLocationIndicator:  ind(),
			Address:               baddr,
		}}}}
	} else {
		p34.NoBranchActivityInvolvedIndicator = ind()
	}

	parties := []*sa.PartyType{p35, p37, p30, p8, p34}

	// 33 Subjects.
	for i := 0; ; i++ {
		pfx := fmt.Sprintf("subjects[%d].", i)
		if _, ok := f.Fields[pfx+"last_name"]; !ok {
			break
		}
		p := &sa.PartyType{ActivityPartyTypeCode: sa.PartySubject}
		name := &sa.PartyNameType{PartyNameTypeCode: fincen.Ptr(sa.ValidatePartyNameCodeType("L"))}
		last := str(f.Fields, pfx+"last_name")
		if flag(f.Fields, pfx+"is_entity") {
			p.PartyAsEntityOrganizationIndicator = ind()
			name.RawPartyFullName = fincen.Ptr(fincen.RestrictString150(last))
		} else {
			name.RawEntityIndividualLastName = fincen.Ptr(fincen.RestrictString150(last))
			if first := str(f.Fields, pfx+"first_name"); first != "" {
				name.RawIndividualFirstName = fincen.Ptr(fincen.RestrictString35(first))
			} else {
				name.FirstNameUnknownIndicator = ind()
			}
			if flag(f.Fields, pfx+"dob_unknown") || str(f.Fields, pfx+"dob") == "" {
				p.BirthDateUnknownIndicator = ind()
			} else {
				p.IndividualBirthDateText = fincen.Ptr(fincen.DateYYYYMMDDOrBlankTypeDOB(ymd(str(f.Fields, pfx+"dob"))))
			}
		}
		p.PartyName = []*sa.PartyNameType{name}
		if flag(f.Fields, pfx+"address.unknown") {
			p.Address = []*sa.AddressType{{StreetAddressUnknownIndicator: ind(), CityUnknownIndicator: ind(), StateCodeUnknownIndicator: ind(), ZIPCodeUnknownIndicator: ind(), CountryCodeUnknownIndicator: ind()}}
		} else {
			p.Address = []*sa.AddressType{addressOf(model.Institution{
				Street: str(f.Fields, pfx+"address.street"), City: str(f.Fields, pfx+"address.city"),
				State: str(f.Fields, pfx+"address.state"), ZIP: str(f.Fields, pfx+"address.zip"), Country: str(f.Fields, pfx+"address.country"),
			})}
		}
		if flag(f.Fields, pfx+"tin_unknown") || str(f.Fields, pfx+"tin") == "" {
			p.PartyIdentification = []*sa.PartyIdentificationType{{TINUnknownIndicator: ind()}}
		} else {
			code := sa.PartyITCEIN // 1 = SSN/ITIN for an individual in SAR XML
			if flag(f.Fields, pfx+"is_entity") {
				code = sa.PartyITCFIN // 2 = EIN
			}
			p.PartyIdentification = []*sa.PartyIdentificationType{ident(code, str(f.Fields, pfx+"tin"))}
		}
		if ph := digits(str(f.Fields, pfx+"phone")); ph != "" {
			p.PhoneNumber = []*sa.PhoneNumberType{{PhoneNumberText: fincen.Ptr(fincen.RestrictString16(ph))}}
		}
		assoc := &sa.PartyAssociationType{SubjectRelationshipFinancialInstitutionTINText: fincen.Ptr(fincen.RestrictString25(digits(filer.TIN)))}
		switch str(f.Fields, pfx+"relationship") {
		case "employee":
			assoc.EmployeeIndicator = ind()
		case "none":
			assoc.NoRelationshipToInstitutionIndicator = ind()
		case "other":
			assoc.OtherRelationshipIndicator = ind()
		default:
			assoc.CustomerIndicator = ind()
		}
		p.PartyAssociation = []*sa.PartyAssociationType{assoc}
		parties = append(parties, p)
	}

	act := sa.NewActivity()
	act.FilingDateText = fincen.DateYYYYMMDDType(now.UTC().Format("20060102"))
	act.ActivityAssociation = &sa.ActivityAssociationType{}
	switch f.Type {
	case "correct":
		act.ActivityAssociation.CorrectsAmendsPriorReportIndicator = ind()
	case "continuing":
		act.ActivityAssociation.ContinuingActivityReportIndicator = ind()
	default:
		act.ActivityAssociation.InitialReportIndicator = ind()
	}
	if f.Type != "initial" && f.PriorBSAID != "" {
		act.EFilingPriorDocumentNumber = fincen.Ptr(sa.EFilingPriorDocumentNumberType(digits(f.PriorBSAID)))
	}
	act.Party = parties

	cat := rules.Categories[str(f.Fields, "activity.category")]
	sub := cat.Subtypes[str(f.Fields, "activity.subtype")]
	susp := &sa.SuspiciousActivityType{
		SuspiciousActivityFromDateText: fincen.DateYYYYMMDDType(ymd(str(f.Fields, "activity.date_from"))),
		SuspiciousActivityClassification: []*sa.SuspiciousActivityClassificationType{{
			SuspiciousActivityTypeID:    fincen.ValidateSuspiciousActivityTypeID(cat.TypeID),
			SuspiciousActivitySubtypeID: fincen.ValidateSuspiciousActivitySubtypeID(sub.ID),
		}},
	}
	if to := str(f.Fields, "activity.date_to"); to != "" {
		susp.SuspiciousActivityToDateText = fincen.Ptr(fincen.DateYYYYMMDDOrBlankType(ymd(to)))
	}
	if amt := str(f.Fields, "activity.amount"); amt != "" && amt != "0" {
		susp.TotalSuspiciousAmountText = fincen.Ptr(fincen.RestrictString15(amt))
	} else {
		susp.NoAmountInvolvedIndicator = ind()
	}
	act.SuspiciousActivity = susp

	narrative := str(f.Fields, "narrative.text")
	for i, chunk := range chunks(narrative, 4000) {
		if i >= 5 {
			return nil, fmt.Errorf("narrative longer than FinCEN's 5 x 4000 characters")
		}
		act.ActivityNarrativeInformation = append(act.ActivityNarrativeInformation, &sa.ActivityNarrativeInformationType{
			ActivityNarrativeSequenceNumber: sa.ValidateActivityNarrativeSequenceNumber(i + 1),
			ActivityNarrativeText:           fincen.RestrictString4000(chunk),
		})
	}

	report := batch.NewReport(fincen.Report111)
	if err := report.AppendActivity(act); err != nil {
		return nil, err
	}
	if err := report.GenerateAttrs(); err != nil {
		return nil, err
	}
	if err := report.GenerateSeqNumbers(); err != nil {
		return nil, err
	}
	if err := report.Validate(); err != nil {
		return nil, fmt.Errorf("field rules: %w", err)
	}
	body, err := xml.MarshalIndent(report, "", "  ")
	if err != nil {
		return nil, err
	}
	buf := append([]byte(xml.Header), body...)
	if err := Validate(buf); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(buf)
	return &Built{XML: buf, SHA256: hex.EncodeToString(sum[:]), FileName: FileName(now, cfg.Transport.User)}, nil
}

// Validate runs both checks: the library's field rules and the official XSD.
func Validate(buf []byte) error {
	report, err := batch.CreateReportWithBuffer(buf)
	if err != nil {
		return fmt.Errorf("parse batch: %w", err)
	}
	if err := report.Validate(); err != nil {
		return fmt.Errorf("field rules: %w", err)
	}
	if err := schema.Validate(buf); err != nil {
		return fmt.Errorf("FinCEN schema: %w", err)
	}
	return nil
}

func chunks(s string, n int) []string {
	if s == "" {
		return []string{""}
	}
	var out []string
	r := []rune(s)
	for len(r) > n {
		out = append(out, string(r[:n]))
		r = r[n:]
	}
	return append(out, string(r))
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}
