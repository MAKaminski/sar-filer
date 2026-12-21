package transport

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"strings"

	"github.com/moov-io/fincen/pkg/batch"
)

// Ack is what the poller extracts from one acknowledgment file.
type Ack struct {
	FileName string     `json:"file_name"` // the SARXST file it acknowledges
	BSAID    string     `json:"bsa_id"`
	Accepted bool       `json:"accepted"`
	Errors   []AckError `json:"errors,omitempty"`
}

type AckError struct {
	Code    string `json:"code"`
	Level   string `json:"level"`
	Element string `json:"element,omitempty"`
	Text    string `json:"text"`
}

// ParseAck reads FinCEN's acknowledgment XML with moov-io/fincen. An activity
// is rejected when any error has level FATAL or the batch StatusCode is not A.
func ParseAck(ackFileName string, body []byte) (*Ack, error) {
	r, err := batch.CreateReportWithBuffer(body)
	if err != nil {
		return nil, fmt.Errorf("parse acknowledgment: %w", err)
	}
	a := &Ack{FileName: strings.TrimSuffix(ackFileName, ".ack.xml") + ".xml", Accepted: r.StatusCode == "" || r.StatusCode == "A"}
	if r.EFilingSubmissionXML == nil {
		return a, nil
	}
	if r.EFilingSubmissionXML.StatusCode != "" && r.EFilingSubmissionXML.StatusCode != "A" {
		a.Accepted = false
	}
	for _, act := range r.EFilingSubmissionXML.EFilingActivityXML {
		if a.BSAID == "" {
			a.BSAID = string(act.BSAID)
		}
		for _, e := range act.EFilingActivityErrorXML {
			if e.ErrorTypeCode == nil && e.ErrorText == nil {
				continue
			}
			ae := AckError{}
			if e.ErrorTypeCode != nil {
				ae.Code = string(*e.ErrorTypeCode)
			}
			if e.ErrorLevelText != nil {
				ae.Level = string(*e.ErrorLevelText)
			}
			if e.ErrorElementNameText != nil {
				ae.Element = string(*e.ErrorElementNameText)
			}
			if e.ErrorText != nil {
				ae.Text = string(*e.ErrorText)
			}
			if strings.EqualFold(ae.Level, "FATAL") {
				a.Accepted = false
			}
			a.Errors = append(a.Errors, ae)
		}
	}
	if a.BSAID == "" {
		a.Accepted = false
	}
	return a, nil
}

// SimulateAck writes an acknowledgment the way FinCEN does, with a BSA ID
// derived from the file so repeated runs agree. A file whose name or body
// contains SIMULATE-REJECT gets a fatal error and no BSA ID.
func SimulateAck(fileName string, body []byte) []byte {
	sum := sha256.Sum256(body)
	n := binary.BigEndian.Uint64(sum[:8]) % 1_0000_0000_0000
	bsaID := fmt.Sprintf("31%012d", n)
	type errXML struct {
		XMLName xml.Name `xml:"EFilingActivityErrorXML"`
		SeqNum  int      `xml:"SeqNum,attr"`
		Context string   `xml:"ErrorContextText,omitempty"`
		Element string   `xml:"ErrorElementNameText,omitempty"`
		Level   string   `xml:"ErrorLevelText,omitempty"`
		Text    string   `xml:"ErrorText,omitempty"`
		Code    string   `xml:"ErrorTypeCode,omitempty"`
	}
	type actXML struct {
		XMLName xml.Name `xml:"EFilingActivityXML"`
		SeqNum  int      `xml:"SeqNum,attr"`
		BSAID   string   `xml:"BSAID,omitempty"`
		Errors  []errXML `xml:"EFilingActivityErrorXML"`
	}
	type subXML struct {
		XMLName    xml.Name `xml:"EFilingSubmissionXML"`
		SeqNum     int      `xml:"SeqNum,attr"`
		StatusCode string   `xml:"StatusCode,attr"`
		Activities []actXML `xml:"EFilingActivityXML"`
	}
	type batchXML struct {
		XMLName    xml.Name `xml:"EFilingBatchXML"`
		StatusCode string   `xml:"StatusCode,attr"`
		SeqNum     int      `xml:"SeqNum,attr"`
		Submission subXML   `xml:"EFilingSubmissionXML"`
	}
	act := actXML{SeqNum: 3, BSAID: bsaID, Errors: []errXML{{SeqNum: 4}}}
	status := "A"
	if strings.Contains(strings.ToUpper(fileName), "SIMULATE-REJECT") || strings.Contains(string(body), "SIMULATE-REJECT") {
		status = "R"
		act.BSAID = ""
		act.Errors = []errXML{{SeqNum: 4, Context: "EFilingBatchXML/Activity[1]/Party[6]/PartyName[7]/RawEntityIndividualLastName", Element: "RawEntityIndividualLastName", Level: "FATAL", Text: "The element is not recorded or does not contain a value and unknown is not indicated.", Code: "C4"}}
	}
	b := batchXML{StatusCode: status, SeqNum: 1, Submission: subXML{SeqNum: 2, StatusCode: status, Activities: []actXML{act}}}
	out, _ := xml.MarshalIndent(b, "", "    ")
	return append([]byte(xml.Header), out...)
}
