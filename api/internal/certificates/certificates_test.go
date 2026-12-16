package certificates

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestRenderWritesOnePagePerCertificate(t *testing.T) {
	var buf bytes.Buffer
	err := Render(&buf, Conference{Name: "NUMUN XXIV", Dates: "April 8–11, 2027", SignatoryTitle: "Secretary-General"}, []Certificate{
		{Title: "Certificate of Participation", Lead: "This certifies that", Name: "Nguyễn Thị Minh Khai", Details: []string{"of Evanston Township High School", "represented France in the Security Council"}},
		{Title: "Certificate of Award", Lead: "is presented to", Name: "Łukasz Żółć-Дмитриев", Details: []string{"Best Delegate"}},
		{Title: "Certificate of Participation", Lead: "This certifies that", Name: strings.Repeat("Wolfeschlegelsteinhausenbergerdorff ", 4)},
	})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	out := buf.Bytes()
	if !bytes.HasPrefix(out, []byte("%PDF-")) {
		t.Fatalf("output doesn't start with %%PDF-: %q", out[:min(len(out), 16)])
	}
	if n := bytes.Count(out, []byte("/Type /Page\n")); n != 3 {
		t.Fatalf("got %d pages, want 3", n)
	}
}

func TestRenderRefusesNothing(t *testing.T) {
	if err := Render(&bytes.Buffer{}, Conference{}, nil); err == nil {
		t.Fatal("Render with no certificates succeeded")
	}
}

func TestDateRange(t *testing.T) {
	d := func(s string) time.Time {
		v, err := time.Parse("2006-01-02", s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, tc := range []struct {
		start, end, want string
	}{
		{"2027-04-08", "2027-04-11", "April 8–11, 2027"},
		{"2027-03-30", "2027-04-02", "March 30 – April 2, 2027"},
		{"2027-12-31", "2028-01-02", "December 31, 2027 – January 2, 2028"},
		{"2027-04-08", "2027-04-08", "April 8, 2027"},
	} {
		if got := DateRange(d(tc.start), d(tc.end)); got != tc.want {
			t.Errorf("DateRange(%s, %s) = %q, want %q", tc.start, tc.end, got, tc.want)
		}
	}
	if got := DateRange(time.Time{}, time.Time{}); got != "" {
		t.Errorf("zero dates = %q, want empty", got)
	}
}
