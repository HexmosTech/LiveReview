package securitystandards

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/phpdave11/gofpdf"
)

// RenderCertificatePDF renders a one-document certificate. verifyURL is
// printed so a reader can check authenticity; the PDF itself is not the
// signed artifact - the JSON payload + signature are.
func RenderCertificatePDF(c *Certificate, verifyURL string) ([]byte, error) {
	pdf := gofpdf.New("P", "mm", "A4", "")
	tr := pdf.UnicodeTranslatorFromDescriptor("") // cp1252 for core fonts
	pdf.SetMargins(18, 18, 18)
	pdf.SetAutoPageBreak(true, 18)
	pdf.AddPage()

	p := c.Payload
	pdf.SetFont("Helvetica", "B", 20)
	pdf.CellFormat(0, 10, tr("Security Standards Scan Certificate"), "", 1, "L", false, 0, "")
	pdf.SetFont("Helvetica", "", 10)
	pdf.SetTextColor(90, 90, 90)
	pdf.CellFormat(0, 6, tr("Issued by LiveReview - automated review result"), "", 1, "L", false, 0, "")
	pdf.Ln(3)

	// Result banner.
	label, r, g, b := "NO VIOLATIONS DETECTED", 22, 101, 52
	if p.Result == ResultViolations {
		label, r, g, b = "VIOLATIONS DETECTED", 153, 27, 27
	}
	pdf.SetFillColor(r, g, b)
	pdf.SetTextColor(255, 255, 255)
	pdf.SetFont("Helvetica", "B", 14)
	pdf.CellFormat(0, 11, tr(label), "", 1, "C", true, 0, "")
	pdf.SetTextColor(0, 0, 0)
	pdf.Ln(4)

	kv := func(k, v string) {
		pdf.SetFont("Helvetica", "B", 10)
		pdf.CellFormat(38, 6, tr(k), "", 0, "L", false, 0, "")
		pdf.SetFont("Helvetica", "", 10)
		pdf.MultiCell(0, 6, tr(v), "", "L", false)
	}
	kv("Certificate ID", p.CertificateID)
	kv("Issued (UTC)", p.IssuedAt)
	kv("Repository", p.Review.Repository)
	short := func(ref string) string {
		if len(ref) > 12 {
			return ref[:12]
		}
		return ref
	}
	var ranges []string
	commitCount := 0
	for _, c := range p.Review.Commits {
		if c.Type == "range" {
			// "base..head": shorten each side.
			if i := strings.Index(c.Ref, ".."); i > 0 {
				ranges = append(ranges, short(c.Ref[:i])+".."+short(c.Ref[i+2:]))
				continue
			}
			ranges = append(ranges, c.Ref)
			continue
		}
		commitCount++
	}
	for _, r := range ranges {
		kv("Commit range", r)
	}
	if p.Review.CommitHash != "" {
		kv("Head commit", p.Review.CommitHash)
	}
	if commitCount > 1 {
		kv("Commits listed", fmt.Sprintf("%d (full list in the signed JSON)", commitCount))
	}
	if len(ranges) == 0 && p.Review.CommitHash == "" && commitCount == 0 {
		kv("Commit", "not recorded (diff review without a commit)")
	} else if len(ranges) == 0 && p.Review.CommitHash == "" && commitCount == 1 {
		for _, c := range p.Review.Commits {
			if c.Type != "range" {
				kv("Commit", c.Ref)
			}
		}
	}
	if p.Review.PRURL != "" {
		kv("Change", p.Review.PRURL)
	}
	kv("Review ID", fmt.Sprintf("%d", p.Review.ID))
	kv("Scanned (UTC)", p.Review.ScannedAt)
	kv("Detection sources", joinOrNone(p.Sources))
	kv("LiveReview version", p.AppVersion)
	kv("Mapping catalog", p.CatalogVersion)
	pdf.Ln(3)

	violated := 0
	for _, st := range p.Standards {
		if st.Violations > 0 {
			violated++
		}
	}
	pdf.SetFont("Helvetica", "B", 12)
	pdf.CellFormat(0, 8, tr("Standards checked"), "", 1, "L", false, 0, "")
	pdf.SetFont("Helvetica", "", 9)
	pdf.MultiCell(0, 5, tr(fmt.Sprintf("This change was checked against %d standard(s); violations were detected under %d of them.", len(p.Standards), violated)), "", "L", false)
	pdf.Ln(1)
	pdf.SetFont("Helvetica", "B", 9)
	pdf.SetFillColor(235, 235, 235)
	pdf.CellFormat(90, 6, "Standard", "1", 0, "L", true, 0, "")
	pdf.CellFormat(16, 6, "Coverage", "1", 0, "L", true, 0, "")
	pdf.CellFormat(14, 6, "Rules", "1", 0, "L", true, 0, "")
	pdf.CellFormat(0, 6, "Result", "1", 1, "L", true, 0, "")
	pdf.SetFont("Helvetica", "", 9)
	for _, st := range p.Standards {
		pdf.CellFormat(90, 6, tr(st.Name+" "+st.Version), "1", 0, "L", false, 0, "")
		pdf.CellFormat(16, 6, tr(st.Coverage), "1", 0, "L", false, 0, "")
		rules := ""
		if st.RulesChecked > 0 {
			rules = fmt.Sprintf("%d", st.RulesChecked)
		}
		pdf.CellFormat(14, 6, rules, "1", 0, "L", false, 0, "")
		if st.Violations > 0 {
			pdf.SetFont("Helvetica", "B", 9)
			pdf.SetTextColor(153, 27, 27)
			pdf.CellFormat(0, 6, tr(fmt.Sprintf("%d finding(s) / %d rule(s)", st.Violations, len(st.ControlsViolated))), "1", 1, "L", false, 0, "")
			pdf.SetFont("Helvetica", "", 9)
			pdf.SetTextColor(0, 0, 0)
		} else {
			pdf.SetTextColor(22, 101, 52)
			pdf.CellFormat(0, 6, "No violation detected", "1", 1, "L", false, 0, "")
			pdf.SetTextColor(0, 0, 0)
		}
	}
	pdf.Ln(3)

	if len(p.Violations) > 0 {
		pdf.SetFont("Helvetica", "B", 12)
		pdf.CellFormat(0, 8, tr("Rules violated"), "", 1, "L", false, 0, "")
		for _, st := range p.Standards {
			if st.Violations == 0 {
				continue
			}
			pdf.SetFont("Helvetica", "B", 10)
			pdf.CellFormat(0, 6, tr(st.Name+" "+st.Version), "", 1, "L", false, 0, "")
			// One entry per rule, with every place it was violated underneath.
			var order []string
			byRef := map[string][]Violation{}
			for _, v := range p.Violations {
				if v.StandardSlug != st.Slug {
					continue
				}
				if _, ok := byRef[v.ControlRef]; !ok {
					order = append(order, v.ControlRef)
				}
				byRef[v.ControlRef] = append(byRef[v.ControlRef], v)
			}
			for _, ref := range order {
				vs := byRef[ref]
				title := vs[0].ControlTitle
				if len(title) > 150 {
					title = title[:147] + "..."
				}
				pdf.SetFont("Helvetica", "B", 9)
				pdf.SetX(22)
				pdf.MultiCell(0, 5, tr(ref+" - "+title), "", "L", false)
				basis := "official mapping"
				if vs[0].Basis == BasisDerived {
					basis = "LiveReview-derived mapping"
				}
				pdf.SetFont("Helvetica", "", 9)
				pdf.SetTextColor(90, 90, 90)
				for _, v := range vs {
					pdf.SetX(26)
					pdf.MultiCell(0, 4.6, tr(fmt.Sprintf("CWE-%d  |  %s:%d  |  %s", v.CWE, v.FilePath, v.Line, v.Severity)), "", "L", false)
				}
				pdf.SetX(26)
				pdf.SetFont("Helvetica", "I", 8)
				pdf.MultiCell(0, 4.6, tr(basis), "", "L", false)
				pdf.SetTextColor(0, 0, 0)
				pdf.Ln(0.8)
			}
			pdf.Ln(1.5)
		}
		pdf.Ln(1)
	}
	// Rules the scan could flag and did not. Not "passed": the review is automated.
	hasNone := false
	for _, st := range p.Standards {
		if len(st.RulesNoViolation) > 0 {
			hasNone = true
		}
	}
	if hasNone {
		pdf.SetFont("Helvetica", "B", 12)
		pdf.CellFormat(0, 8, tr("Rules checked - no violation detected"), "", 1, "L", false, 0, "")
		pdf.SetFont("Helvetica", "I", 8.5)
		pdf.SetTextColor(90, 90, 90)
		pdf.MultiCell(0, 4.5, tr("\"No violation detected\" means the automated review reported no weakness mapped to the rule. It is not a finding that the code complies with it."), "", "L", false)
		pdf.SetTextColor(0, 0, 0)
		pdf.Ln(1.5)
		for _, st := range p.Standards {
			if len(st.RulesNoViolation) == 0 {
				continue
			}
			pdf.SetFont("Helvetica", "B", 10)
			pdf.CellFormat(0, 6, tr(fmt.Sprintf("%s %s (%d of %d rules)", st.Name, st.Version, len(st.RulesNoViolation), st.RulesChecked)), "", 1, "L", false, 0, "")
			if st.RulesNoViolation[0].Title != "" {
				pdf.SetFont("Helvetica", "", 9)
				for _, rr := range st.RulesNoViolation {
					pdf.SetX(22)
					pdf.MultiCell(0, 4.8, tr(rr.Ref+" - "+rr.Title), "", "L", false)
				}
			} else {
				refs := make([]string, 0, len(st.RulesNoViolation))
				for _, rr := range st.RulesNoViolation {
					refs = append(refs, rr.Ref)
				}
				pdf.SetFont("Helvetica", "", 8.5)
				pdf.SetX(22)
				pdf.MultiCell(0, 4.4, tr(strings.Join(refs, ", ")), "", "L", false)
			}
			pdf.Ln(1.5)
		}
	}
	// Findings a named person reviewed and dismissed. Shown separately so the
	// reader sees what was detected, who vouched it was not real, and why.
	if len(p.FalsePositives) > 0 {
		pdf.SetFont("Helvetica", "B", 12)
		pdf.CellFormat(0, 8, tr(fmt.Sprintf("Findings marked as false positive (%d)", len(p.FalsePositives))), "", 1, "L", false, 0, "")
		pdf.SetFont("Helvetica", "I", 8.5)
		pdf.SetTextColor(90, 90, 90)
		pdf.MultiCell(0, 4.5, tr("The automated review reported these, and the named person judged each not to be a real violation. They are excluded from the results above. LiveReview records who made the judgment and when; it does not verify the judgment itself."), "", "L", false)
		pdf.SetTextColor(0, 0, 0)
		pdf.Ln(1.5)
		for _, fp := range p.FalsePositives {
			pdf.SetFont("Helvetica", "B", 9)
			pdf.SetX(22)
			pdf.MultiCell(0, 5, tr(fmt.Sprintf("CWE-%d  |  %s:%d  |  %s", fp.CWE, fp.FilePath, fp.Line, fp.Severity)), "", "L", false)
			pdf.SetFont("Helvetica", "", 9)
			pdf.SetTextColor(90, 90, 90)
			for _, r := range fp.Rules {
				pdf.SetX(26)
				t := r.ControlTitle
				if len(t) > 110 {
					t = t[:107] + "..."
				}
				pdf.MultiCell(0, 4.6, tr("Would have counted against: "+r.StandardSlug+" "+r.ControlRef+" - "+t), "", "L", false)
			}
			who := fp.MarkedBy.Email
			if fp.MarkedBy.Name != "" {
				who = fp.MarkedBy.Name + " <" + fp.MarkedBy.Email + ">"
			}
			pdf.SetX(26)
			pdf.MultiCell(0, 4.6, tr(fmt.Sprintf("Marked by %s (user #%d) on %s", who, fp.MarkedBy.UserID, fp.MarkedAt)), "", "L", false)
			pdf.SetX(26)
			pdf.MultiCell(0, 4.6, tr("Reason: "+fp.Reason), "", "L", false)
			pdf.SetTextColor(0, 0, 0)
			pdf.Ln(1.5)
		}
		pdf.Ln(1)
	}
	if len(p.Unmapped) > 0 {
		pdf.SetFont("Helvetica", "I", 9)
		pdf.MultiCell(0, 5, tr(fmt.Sprintf("%d additional weakness finding(s) are not covered by any checked standard and are listed in the signed JSON.", len(p.Unmapped))), "", "L", false)
		pdf.Ln(2)
	}

	pdf.SetFont("Helvetica", "B", 10)
	pdf.CellFormat(0, 7, tr("Scope and limitations"), "", 1, "L", false, 0, "")
	pdf.SetFont("Helvetica", "", 9)
	pdf.MultiCell(0, 5, tr(p.Scope), "", "L", false)
	pdf.Ln(3)

	pdf.SetFont("Helvetica", "B", 10)
	pdf.CellFormat(0, 7, tr("Authenticity"), "", 1, "L", false, 0, "")
	pdf.SetFont("Courier", "", 8)
	pdf.MultiCell(0, 4.5, tr("SHA-256: "+c.ContentHash+"\nEd25519 key: "+c.KeyID+"\nSignature: "+c.Signature), "", "L", false)
	pdf.SetFont("Helvetica", "", 9)
	pdf.MultiCell(0, 5, tr("Verify: "+verifyURL+"\nThe signed JSON (not this PDF) is the authoritative record."), "", "L", false)

	var buf bytes.Buffer
	if err := pdf.Output(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func joinOrNone(s []string) string {
	if len(s) == 0 {
		return "none"
	}
	out := s[0]
	for _, x := range s[1:] {
		out += ", " + x
	}
	return out
}
