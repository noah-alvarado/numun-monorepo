// Package certificates renders NUMUN participation and award certificates as
// PDF: one landscape US Letter page per certificate, generated on request
// (nothing is stored).
package certificates

import (
	"embed"
	"fmt"
	"io"
	"time"

	"codeberg.org/go-pdf/fpdf"
)

// Noto Serif covers Latin (incl. Vietnamese), Greek and Cyrillic names;
// Poppins is the brand display face. Both SIL OFL 1.1 (fonts/*-OFL.txt).
//
//go:embed fonts/NotoSerif-Regular.ttf fonts/NotoSerif-Bold.ttf fonts/Poppins-SemiBold.ttf
var fonts embed.FS

// Conference is the per-document context printed on every page.
type Conference struct {
	Name  string // "NUMUN XXIV"
	Dates string // "April 8–11, 2027"
	// Signatory prints under the signature line; empty leaves it blank for a
	// wet signature.
	SignatoryName  string
	SignatoryTitle string
}

// Certificate is one page.
type Certificate struct {
	Title   string   // "Certificate of Participation"
	Lead    string   // "This certifies that"
	Name    string   // the recipient
	Details []string // lines under the name
}

const (
	pageW, pageH = 279.4, 215.9 // mm, Letter landscape
	nameMaxW     = 230.0
)

var purple = [3]int{78, 42, 132} // #4E2A84

// Render writes certs to w as a single PDF.
func Render(w io.Writer, conf Conference, certs []Certificate) error {
	if len(certs) == 0 {
		return fmt.Errorf("certificates: nothing to render")
	}
	pdf := fpdf.New("L", "mm", "Letter", "")
	pdf.SetCreator("NUMUN portal", true)
	pdf.SetAuthor("Northwestern University Model United Nations", true)
	pdf.SetTitle(conf.Name+" certificates", true)
	pdf.SetAutoPageBreak(false, 0)
	for _, f := range []struct{ family, style, file string }{
		{"NotoSerif", "", "fonts/NotoSerif-Regular.ttf"},
		{"NotoSerif", "B", "fonts/NotoSerif-Bold.ttf"},
		{"Poppins", "B", "fonts/Poppins-SemiBold.ttf"},
	} {
		b, err := fonts.ReadFile(f.file)
		if err != nil {
			return err
		}
		pdf.AddUTF8FontFromBytes(f.family, f.style, b)
	}
	for _, c := range certs {
		page(pdf, conf, c)
	}
	return pdf.Output(w)
}

func page(pdf *fpdf.Fpdf, conf Conference, c Certificate) {
	pdf.AddPage()

	pdf.SetDrawColor(purple[0], purple[1], purple[2])
	pdf.SetLineWidth(1.2)
	pdf.Rect(10, 10, pageW-20, pageH-20, "D")
	pdf.SetLineWidth(0.3)
	pdf.Rect(13, 13, pageW-26, pageH-26, "D")

	pdf.SetTextColor(purple[0], purple[1], purple[2])
	centered(pdf, 32, "Poppins", "B", 13, conf.Name)
	centered(pdf, 52, "NotoSerif", "B", 32, c.Title)

	pdf.SetTextColor(90, 90, 90)
	centered(pdf, 78, "NotoSerif", "", 14, c.Lead)

	pdf.SetTextColor(20, 20, 20)
	size := 30.0
	pdf.SetFont("NotoSerif", "B", size)
	for size > 14 && pdf.GetStringWidth(c.Name) > nameMaxW {
		size--
		pdf.SetFont("NotoSerif", "B", size)
	}
	centered(pdf, 92, "NotoSerif", "B", size, c.Name)
	pdf.SetLineWidth(0.3)
	pdf.Line(pageW/2-75, 108, pageW/2+75, 108)

	pdf.SetTextColor(60, 60, 60)
	y := 118.0
	for _, line := range c.Details {
		centered(pdf, y, "NotoSerif", "", 14, line)
		y += 9
	}

	pdf.SetDrawColor(60, 60, 60)
	pdf.Line(pageW/2-40, 178, pageW/2+40, 178)
	pdf.SetTextColor(20, 20, 20)
	if conf.SignatoryName != "" {
		centered(pdf, 180, "NotoSerif", "", 12, conf.SignatoryName)
	}
	pdf.SetTextColor(90, 90, 90)
	centered(pdf, 186, "NotoSerif", "", 10, conf.SignatoryTitle)
	centered(pdf, 194, "NotoSerif", "", 9, "Northwestern University Model United Nations · Evanston, Illinois")
}

func centered(pdf *fpdf.Fpdf, y float64, family, style string, size float64, text string) {
	if text == "" {
		return
	}
	pdf.SetFont(family, style, size)
	pdf.SetXY(15, y)
	pdf.CellFormat(pageW-30, size*0.5, text, "", 0, "C", false, 0, "")
}

// DateRange formats a conference's dates, e.g. "April 8–11, 2027",
// "March 30 – April 2, 2027". Conference dates are stored as UTC midnights.
func DateRange(start, end time.Time) string {
	start, end = start.UTC(), end.UTC()
	switch {
	case start.IsZero():
		return ""
	case end.IsZero() || end.Equal(start):
		return start.Format("January 2, 2006")
	case start.Year() != end.Year():
		return start.Format("January 2, 2006") + " – " + end.Format("January 2, 2006")
	case start.Month() != end.Month():
		return start.Format("January 2") + " – " + end.Format("January 2, 2006")
	default:
		return fmt.Sprintf("%s %d–%d, %d", start.Format("January"), start.Day(), end.Day(), end.Year())
	}
}
