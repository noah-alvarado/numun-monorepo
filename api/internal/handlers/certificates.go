package handlers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/numun/numun/api/internal/auth"
	"github.com/numun/numun/api/internal/certificates"
	"github.com/numun/numun/api/internal/domain"
	"github.com/numun/numun/api/internal/store"
)

// CertificateRoutes serves certificate PDFs (API.md §10.17).
// Like the CSV exports they're plain GETs on the same mux, so the auth
// middleware covers them and the portal downloads them from a link.
//
//   - GET /v1/certificates/participation.pdf?delegation_id=<id>|committee_id=<id>[&include=all]
//   - GET /v1/certificates/awards.pdf?delegation_id=<id>|conference_id=<id>
//
// Participation certificates go to checked-in delegates; staff can pass
// include=all to print one for every delegate on the roster. Advisors get
// their own delegation's certificates once the conference has started.
type CertificateRoutes struct {
	Store  *store.Client
	Scoper *auth.Scoper
	Logger *slog.Logger
	Now    func() time.Time
}

// SignatoryMetadataKey names the Conference.metadata entry printed under the
// signature line.
const SignatoryMetadataKey = "secretaryGeneral"

func (c *CertificateRoutes) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/certificates/participation.pdf", c.handleParticipation)
	mux.HandleFunc("GET /v1/certificates/awards.pdf", c.handleAwards)
}

// certError is a client-facing failure: status plus a sentence for the
// browser tab the download opened in.
type certError struct {
	status int
	msg    string
}

func (e *certError) Error() string { return e.msg }

var (
	errCertNotFound   = &certError{http.StatusNotFound, "Not found."}
	errCertBadRequest = &certError{http.StatusBadRequest, "Pass exactly one of the documented ids."}
	errCertNotYet     = &certError{http.StatusConflict, "Certificates are available once the conference begins."}
)

func (c *CertificateRoutes) handleParticipation(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	caller, ok := auth.FromContext(ctx)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	q := r.URL.Query()
	delegationID := strings.TrimSpace(q.Get("delegation_id"))
	committeeID := strings.TrimSpace(q.Get("committee_id"))
	includeAll := q.Get("include") == "all" && caller.Role != domain.RoleAdvisor

	var (
		conf     domain.Conference
		certs    []certificates.Certificate
		filename string
		err      error
	)
	switch {
	case delegationID != "" && committeeID == "":
		conf, certs, filename, err = c.participationForDelegation(ctx, caller, delegationID, includeAll)
	case committeeID != "" && delegationID == "":
		conf, certs, filename, err = c.participationForCommittee(ctx, committeeID, includeAll)
	default:
		err = errCertBadRequest
	}
	if err == nil && len(certs) == 0 {
		err = &certError{http.StatusNotFound, "No delegates have checked in yet, so there are no certificates to print."}
	}
	c.write(w, conf, certs, "participation-"+filename, err)
}

func (c *CertificateRoutes) participationForDelegation(ctx context.Context, caller auth.Caller, delegationID string, includeAll bool) (domain.Conference, []certificates.Certificate, string, error) {
	if err := c.Scoper.MustHaveScopeOnDelegation(ctx, delegationID); err != nil {
		return domain.Conference{}, nil, "", scopeToCertErr(err)
	}
	del, err := c.Store.FindDelegationByID(ctx, delegationID)
	if err != nil {
		return domain.Conference{}, nil, "", storeToCertErr(err)
	}
	conf, err := c.conferenceFor(ctx, caller, del.ConferenceID)
	if err != nil {
		return domain.Conference{}, nil, "", err
	}
	delegates, err := c.Store.ListAllDelegatesByDelegation(ctx, delegationID)
	if err != nil {
		return domain.Conference{}, nil, "", err
	}
	sortDelegates(delegates)
	lookup := newPlacementLookup(c.Store)
	var certs []certificates.Certificate
	for _, d := range delegates {
		if d.IsDeleted || (!includeAll && d.CheckedInAt.IsZero()) {
			continue
		}
		placement := ""
		if a, err := c.Store.FindAssignmentByDelegate(ctx, d.ID); err == nil && a.Status == domain.AssignmentStatusApproved {
			placement = lookup.describe(ctx, a)
		} else if err != nil && !errors.Is(err, store.ErrNotFound) {
			return domain.Conference{}, nil, "", err
		}
		certs = append(certs, participationCert(conf, d, del.School, placement))
	}
	return conf, certs, slug(del.School), nil
}

func (c *CertificateRoutes) participationForCommittee(ctx context.Context, committeeID string, includeAll bool) (domain.Conference, []certificates.Certificate, string, error) {
	if err := c.Scoper.MustHaveScopeOnCommittee(ctx, committeeID); err != nil {
		return domain.Conference{}, nil, "", scopeToCertErr(err)
	}
	committee, err := c.Store.FindCommitteeByID(ctx, committeeID)
	if err != nil {
		return domain.Conference{}, nil, "", storeToCertErr(err)
	}
	conf, err := c.Store.GetConference(ctx, committee.ConferenceID)
	if err != nil {
		return domain.Conference{}, nil, "", storeToCertErr(err)
	}
	assignments, err := c.Store.ListAllAssignmentsByConference(ctx, committee.ConferenceID, committeeID, "", domain.AssignmentStatusApproved)
	if err != nil {
		return domain.Conference{}, nil, "", err
	}
	lookup := newPlacementLookup(c.Store)
	type row struct {
		position string
		delegate domain.Delegate
		cert     certificates.Certificate
	}
	var rows []row
	schools := map[string]string{}
	for _, a := range assignments {
		d, err := c.Store.FindDelegateByID(ctx, a.DelegateID)
		if errors.Is(err, store.ErrNotFound) {
			continue
		} else if err != nil {
			return domain.Conference{}, nil, "", err
		}
		if !includeAll && d.CheckedInAt.IsZero() {
			continue
		}
		school, ok := schools[d.DelegationID]
		if !ok {
			if del, err := c.Store.FindDelegationByID(ctx, d.DelegationID); err == nil {
				school = del.School
			}
			schools[d.DelegationID] = school
		}
		rows = append(rows, row{
			position: lookup.position(ctx, a.PositionID).Name,
			delegate: d,
			cert:     participationCert(conf, d, school, lookup.describe(ctx, a)),
		})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].position != rows[j].position {
			return rows[i].position < rows[j].position
		}
		return delegateLess(rows[i].delegate, rows[j].delegate)
	})
	certs := make([]certificates.Certificate, len(rows))
	for i, r := range rows {
		certs[i] = r.cert
	}
	return conf, certs, slug(committee.Name), nil
}

func (c *CertificateRoutes) handleAwards(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	caller, ok := auth.FromContext(ctx)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	q := r.URL.Query()
	delegationID := strings.TrimSpace(q.Get("delegation_id"))
	conferenceID := strings.TrimSpace(q.Get("conference_id"))

	var (
		conf     domain.Conference
		certs    []certificates.Certificate
		filename string
		err      error
	)
	switch {
	case delegationID != "" && conferenceID == "":
		conf, certs, filename, err = c.awardsForDelegation(ctx, caller, delegationID)
	case conferenceID != "" && delegationID == "":
		conf, certs, filename, err = c.awardsForConference(ctx, conferenceID)
	default:
		err = errCertBadRequest
	}
	if err == nil && len(certs) == 0 {
		err = &certError{http.StatusNotFound, "No awards have been recorded yet."}
	}
	c.write(w, conf, certs, "awards-"+filename, err)
}

func (c *CertificateRoutes) awardsForDelegation(ctx context.Context, caller auth.Caller, delegationID string) (domain.Conference, []certificates.Certificate, string, error) {
	if err := c.Scoper.MustHaveScopeOnDelegation(ctx, delegationID); err != nil {
		return domain.Conference{}, nil, "", scopeToCertErr(err)
	}
	del, err := c.Store.FindDelegationByID(ctx, delegationID)
	if err != nil {
		return domain.Conference{}, nil, "", storeToCertErr(err)
	}
	conf, err := c.conferenceFor(ctx, caller, del.ConferenceID)
	if err != nil {
		return domain.Conference{}, nil, "", err
	}
	certs, err := c.awardCerts(ctx, conf, func(d domain.Delegation) bool { return d.ID == delegationID })
	return conf, certs, slug(del.School), err
}

func (c *CertificateRoutes) awardsForConference(ctx context.Context, conferenceID string) (domain.Conference, []certificates.Certificate, string, error) {
	if err := auth.MustBeStaffAdmin(ctx); err != nil {
		return domain.Conference{}, nil, "", scopeToCertErr(err)
	}
	if err := c.Scoper.MustHaveScopeOnConference(ctx, conferenceID); err != nil {
		return domain.Conference{}, nil, "", scopeToCertErr(err)
	}
	conf, err := c.Store.GetConference(ctx, conferenceID)
	if err != nil {
		return domain.Conference{}, nil, "", storeToCertErr(err)
	}
	certs, err := c.awardCerts(ctx, conf, func(domain.Delegation) bool { return true })
	return conf, certs, slug(conf.Name), err
}

// awardCerts makes one certificate per delegate or delegation recipient whose
// delegation passes keep. Committee, user and conference recipients get none.
func (c *CertificateRoutes) awardCerts(ctx context.Context, conf domain.Conference, keep func(domain.Delegation) bool) ([]certificates.Certificate, error) {
	awards, err := c.Store.ListAwardsByConference(ctx, conf.ID)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(awards, func(i, j int) bool { return awards[i].Name < awards[j].Name })
	delegations := map[string]*domain.Delegation{}
	delegation := func(id string) *domain.Delegation {
		if d, ok := delegations[id]; ok {
			return d
		}
		var found *domain.Delegation
		if d, err := c.Store.FindDelegationByID(ctx, id); err == nil {
			found = &d
		}
		delegations[id] = found
		return found
	}
	var certs []certificates.Certificate
	for _, a := range awards {
		honor := "was awarded " + a.Name
		if a.Category != "" {
			honor += " (" + a.Category + ")"
		}
		for _, rcpt := range a.Recipients {
			switch rcpt.Kind {
			case domain.AwardRecipientKindDelegate:
				d, err := c.Store.FindDelegateByID(ctx, rcpt.ID)
				if err != nil {
					continue
				}
				del := delegation(d.DelegationID)
				if del == nil || !keep(*del) {
					continue
				}
				certs = append(certs, certificates.Certificate{
					Title:   "Certificate of Award",
					Lead:    "This certifies that",
					Name:    fullName(d),
					Details: []string{honor, "of " + del.School, atConference(conf)},
				})
			case domain.AwardRecipientKindDelegation:
				del := delegation(rcpt.ID)
				if del == nil || !keep(*del) {
					continue
				}
				certs = append(certs, certificates.Certificate{
					Title:   "Certificate of Award",
					Lead:    "This certifies that",
					Name:    del.School,
					Details: []string{honor, atConference(conf)},
				})
			}
		}
	}
	return certs, nil
}

// conferenceFor loads the conference and, for advisors, holds certificates
// back until it has started.
func (c *CertificateRoutes) conferenceFor(ctx context.Context, caller auth.Caller, conferenceID string) (domain.Conference, error) {
	conf, err := c.Store.GetConference(ctx, conferenceID)
	if err != nil {
		return domain.Conference{}, storeToCertErr(err)
	}
	if caller.Role == domain.RoleAdvisor && (conf.StartsAt.IsZero() || c.now().Before(conf.StartsAt)) {
		return domain.Conference{}, errCertNotYet
	}
	return conf, nil
}

func (c *CertificateRoutes) write(w http.ResponseWriter, conf domain.Conference, certs []certificates.Certificate, filename string, err error) {
	if err == nil {
		var buf bytes.Buffer
		err = certificates.Render(&buf, certificates.Conference{
			Name:           conf.Name,
			Dates:          certificates.DateRange(conf.StartsAt, conf.EndsAt),
			SignatoryName:  conf.Metadata[SignatoryMetadataKey],
			SignatoryTitle: "Secretary-General",
		}, certs)
		if err == nil {
			w.Header().Set("Content-Type", "application/pdf")
			w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.pdf"`, filename))
			_, _ = w.Write(buf.Bytes())
			return
		}
	}
	var ce *certError
	if errors.As(err, &ce) {
		http.Error(w, ce.msg, ce.status)
		return
	}
	c.log().Error("certificates", "err", err)
	http.Error(w, "Certificates are unavailable right now; try again.", http.StatusServiceUnavailable)
}

func (c *CertificateRoutes) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *CertificateRoutes) log() *slog.Logger {
	if c.Logger != nil {
		return c.Logger
	}
	return slog.Default()
}

func participationCert(conf domain.Conference, d domain.Delegate, school, placement string) certificates.Certificate {
	var details []string
	if school != "" {
		details = append(details, "of "+school)
	}
	if placement != "" {
		details = append(details, placement)
	}
	details = append(details, atConference(conf))
	return certificates.Certificate{
		Title:   "Certificate of Participation",
		Lead:    "This certifies that",
		Name:    fullName(d),
		Details: details,
	}
}

func atConference(conf domain.Conference) string {
	if dates := certificates.DateRange(conf.StartsAt, conf.EndsAt); dates != "" {
		return "at " + conf.Name + ", " + dates
	}
	return "at " + conf.Name
}

func fullName(d domain.Delegate) string {
	return strings.TrimSpace(d.FirstName + " " + d.LastName)
}

func delegateLess(a, b domain.Delegate) bool {
	if !strings.EqualFold(a.LastName, b.LastName) {
		return strings.ToLower(a.LastName) < strings.ToLower(b.LastName)
	}
	return strings.ToLower(a.FirstName) < strings.ToLower(b.FirstName)
}

func sortDelegates(ds []domain.Delegate) {
	sort.SliceStable(ds, func(i, j int) bool { return delegateLess(ds[i], ds[j]) })
}

// placementLookup caches the committee and position names an assignment
// points at.
type placementLookup struct {
	st         *store.Client
	committees map[string]domain.Committee
	positions  map[string]domain.Position
}

func newPlacementLookup(st *store.Client) *placementLookup {
	return &placementLookup{st: st, committees: map[string]domain.Committee{}, positions: map[string]domain.Position{}}
}

func (l *placementLookup) position(ctx context.Context, id string) domain.Position {
	if p, ok := l.positions[id]; ok {
		return p
	}
	p, _ := l.st.FindPositionByID(ctx, id)
	l.positions[id] = p
	return p
}

// describe returns "represented France in the Security Council", or as much
// of it as is known.
func (l *placementLookup) describe(ctx context.Context, a domain.Assignment) string {
	committee, ok := l.committees[a.CommitteeID]
	if !ok {
		committee, _ = l.st.FindCommitteeByID(ctx, a.CommitteeID)
		l.committees[a.CommitteeID] = committee
	}
	position := l.position(ctx, a.PositionID).Name
	switch {
	case position != "" && committee.Name != "":
		return "represented " + position + " in " + committee.Name
	case committee.Name != "":
		return "served in " + committee.Name
	case position != "":
		return "represented " + position
	}
	return ""
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

func slug(s string) string {
	out := strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if out == "" {
		return "numun"
	}
	return out
}

func scopeToCertErr(err error) error {
	if errors.Is(err, auth.ErrUnauthenticated) {
		return &certError{http.StatusUnauthorized, "Sign in to download certificates."}
	}
	if errors.Is(err, auth.ErrScopeDenied) {
		return errCertNotFound
	}
	return err
}

func storeToCertErr(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return errCertNotFound
	}
	return err
}
