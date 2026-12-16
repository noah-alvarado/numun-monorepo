// scope-check: skip — exports are HTTP routes outside the Connect surface,
// not RPC handlers. Authorization is enforced inline against the conference
// scope and per-delegation scope; the bash gate's per-method heuristic does
// not apply.

package handlers

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/numun/numun/api/internal/auth"
	"github.com/numun/numun/api/internal/domain"
	"github.com/numun/numun/api/internal/store"
)

// ExportRoutes mounts the parallel non-Connect CSV download surface per
// API.md §12.1. Routes live on the same http.ServeMux so they share the
// auth + CSRF middleware; CSRF is skipped naturally for safe GETs.
type ExportRoutes struct {
	Store  *store.Client
	Scoper *auth.Scoper
	Logger *slog.Logger
}

// Register wires the export routes into the given mux. M11 surface:
//   - GET /v1/exports/payments.csv?conference_id=<uuid>
//   - GET /v1/exports/assignments.csv?conference_id=<uuid>
//   - GET /v1/exports/delegates.csv?conference_id=<uuid>
//   - GET /v1/exports/survey-responses.csv?survey_id=<uuid> (staff-admin)
func (e *ExportRoutes) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/exports/payments.csv", e.handlePaymentsCSV)
	mux.HandleFunc("GET /v1/exports/assignments.csv", e.handleAssignmentsCSV)
	mux.HandleFunc("GET /v1/exports/delegates.csv", e.handleDelegatesCSV)
	mux.HandleFunc("GET /v1/exports/survey-responses.csv", e.handleSurveyResponsesCSV)
}

// handlePaymentsCSV streams the payment ledger as UTF-8-with-BOM CSV using
// CRLF line endings (RFC 4180 + Excel-friendly). Per API.md §12.2:
//   - staff-admin: all delegations in the conference.
//   - advisor: only delegations they're attached to.
//   - staff-staffer: case (a) delegations they oversee directly. Case (c)
//     committee-only staffers are excluded entirely.
//
// Soft-deleted rows are omitted.
func (e *ExportRoutes) handlePaymentsCSV(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	caller, ok := auth.FromContext(ctx)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	conferenceID := strings.TrimSpace(r.URL.Query().Get("conference_id"))
	if conferenceID == "" {
		http.Error(w, "conference_id required", http.StatusBadRequest)
		return
	}
	if err := e.Scoper.MustHaveScopeOnConference(ctx, conferenceID); err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}

	// Resolve the set of delegations the caller is allowed to see.
	delegations, err := scopedDelegations(ctx, e.Store, caller, conferenceID)
	if err != nil {
		e.log().Error("exports.payments: scope delegations", "err", err)
		http.Error(w, "store unavailable", http.StatusServiceUnavailable)
		return
	}

	// Stream the CSV.
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="payments-%s.csv"`, conferenceID))

	// UTF-8 BOM so Excel detects the encoding.
	if _, err := w.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
		return
	}
	cw := csv.NewWriter(w)
	cw.UseCRLF = true

	// Column order per API.md §12.3 "payments.csv columns (v1)".
	if err := cw.Write([]string{
		"payment_id", "conference_id", "delegation_id", "school",
		"recorded_at", "amount_currency", "amount_units", "amount_cents",
		"kind", "method", "reference", "notes", "recorded_by",
	}); err != nil {
		return
	}

	for _, del := range delegations {
		rows, err := e.Store.ListAllPaymentsByDelegation(ctx, del.ID)
		if err != nil {
			e.log().Error("exports.payments: list", "delegationId", del.ID, "err", err)
			continue
		}
		for _, p := range rows {
			if p.IsDeleted {
				continue
			}
			_ = cw.Write([]string{
				p.ID,
				p.ConferenceID,
				p.DelegationID,
				del.School,
				p.RecordedAt.UTC().Format(time.RFC3339),
				p.AmountCurrency,
				fmt.Sprintf("%d", p.AmountUnits),
				fmt.Sprintf("%d", p.AmountCents),
				string(p.Kind),
				string(p.Method),
				p.Reference,
				p.Notes,
				p.RecordedBy,
			})
		}
	}
	cw.Flush()
}

// scopedDelegations returns the delegations the caller may see in this
// conference, matching API.md §9.2 + §12.2.
func scopedDelegations(ctx context.Context, st *store.Client, caller auth.Caller, conferenceID string) ([]domain.Delegation, error) {
	all, err := st.ListAllDelegationsInConference(ctx, conferenceID, "")
	if err != nil {
		return nil, err
	}
	keep := map[string]bool{}
	switch caller.Role {
	case domain.RoleStaffAdmin:
		return all, nil
	case domain.RoleAdvisor:
		links, err := st.ListAdvisorshipsByUser(ctx, caller.UserID)
		if err != nil {
			return nil, err
		}
		for _, l := range links {
			keep[l.DelegationID] = true
		}
	case domain.RoleStaffStaffer:
		links, err := st.ListStaffOversightsByUser(ctx, caller.UserID)
		if err != nil {
			return nil, err
		}
		for _, l := range links {
			keep[l.DelegationID] = true
		}
	default:
		return nil, nil
	}
	out := make([]domain.Delegation, 0, len(keep))
	for _, d := range all {
		if keep[d.ID] {
			out = append(out, d)
		}
	}
	return out, nil
}

// handleAssignmentsCSV streams the conference's assignments as UTF-8-with-BOM
// CSV with CRLF endings, scoped per API.md §12.2 — admin sees all, advisor
// sees own delegations' approved rows, staff-staffer sees the delegations they oversee
// (case-a). Committee-only staffers (case-c) without any delegation
// assignments end up with an empty result set rather than 403; case-c access
// to assignments via committee is intentionally out of scope here.
func (e *ExportRoutes) handleAssignmentsCSV(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	caller, ok := auth.FromContext(ctx)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	conferenceID := strings.TrimSpace(r.URL.Query().Get("conference_id"))
	if conferenceID == "" {
		http.Error(w, "conference_id required", http.StatusBadRequest)
		return
	}
	if err := e.Scoper.MustHaveScopeOnConference(ctx, conferenceID); err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	delegations, err := scopedDelegations(ctx, e.Store, caller, conferenceID)
	if err != nil {
		e.log().Error("exports.assignments: scope delegations", "err", err)
		http.Error(w, "store unavailable", http.StatusServiceUnavailable)
		return
	}
	allowedDelegations := make(map[string]domain.Delegation, len(delegations))
	for _, d := range delegations {
		allowedDelegations[d.ID] = d
	}

	rows, err := e.Store.ListAllAssignmentsByConference(ctx, conferenceID, "", "", "")
	if err != nil {
		e.log().Error("exports.assignments: list", "err", err)
		http.Error(w, "store unavailable", http.StatusServiceUnavailable)
		return
	}

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="assignments-%s.csv"`, conferenceID))
	if _, err := w.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
		return
	}
	cw := csv.NewWriter(w)
	cw.UseCRLF = true

	if err := cw.Write([]string{
		"assignment_id", "conference_id", "delegation_id", "school",
		"delegate_id", "delegate_first_name", "delegate_last_name",
		"committee_id", "committee_name",
		"position_id", "position_name",
		"status", "score", "reason",
		"run_id", "approved_at", "approved_by",
	}); err != nil {
		return
	}

	// Lookup caches to avoid N+1 lookups across rows.
	committees := map[string]domain.Committee{}
	positions := map[string]domain.Position{}
	delegates := map[string]domain.Delegate{}

	for _, a := range rows {
		if a.IsDeleted {
			continue
		}
		del, ok := allowedDelegations[a.DelegationID]
		if !ok {
			continue
		}
		if caller.Role == domain.RoleAdvisor && a.Status != domain.AssignmentStatusApproved {
			continue
		}
		committee, ok := committees[a.CommitteeID]
		if !ok {
			if c, err := e.Store.FindCommitteeByID(ctx, a.CommitteeID); err == nil {
				committee = c
				committees[a.CommitteeID] = c
			}
		}
		position, ok := positions[a.PositionID]
		if !ok {
			if p, err := e.Store.FindPositionByID(ctx, a.PositionID); err == nil {
				position = p
				positions[a.PositionID] = p
			}
		}
		delegate, ok := delegates[a.DelegateID]
		if !ok {
			if d, err := e.Store.FindDelegateByID(ctx, a.DelegateID); err == nil {
				delegate = d
				delegates[a.DelegateID] = d
			}
		}

		approvedAt := ""
		if !a.ApprovedAt.IsZero() {
			approvedAt = a.ApprovedAt.UTC().Format(time.RFC3339)
		}
		_ = cw.Write([]string{
			a.ID,
			a.ConferenceID,
			a.DelegationID,
			del.School,
			a.DelegateID,
			delegate.FirstName,
			delegate.LastName,
			a.CommitteeID,
			committee.Name,
			a.PositionID,
			position.Name,
			string(a.Status),
			fmt.Sprintf("%g", a.Score),
			a.Reason,
			a.RunID,
			approvedAt,
			a.ApprovedBy,
		})
	}
	cw.Flush()
}

// handleDelegatesCSV streams the conference's delegates as UTF-8-with-BOM CSV
// with CRLF endings, scoped per API.md §12.2.
func (e *ExportRoutes) handleDelegatesCSV(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	caller, ok := auth.FromContext(ctx)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	conferenceID := strings.TrimSpace(r.URL.Query().Get("conference_id"))
	if conferenceID == "" {
		http.Error(w, "conference_id required", http.StatusBadRequest)
		return
	}
	if err := e.Scoper.MustHaveScopeOnConference(ctx, conferenceID); err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	delegations, err := scopedDelegations(ctx, e.Store, caller, conferenceID)
	if err != nil {
		e.log().Error("exports.delegates: scope delegations", "err", err)
		http.Error(w, "store unavailable", http.StatusServiceUnavailable)
		return
	}

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="delegates-%s.csv"`, conferenceID))
	if _, err := w.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
		return
	}
	cw := csv.NewWriter(w)
	cw.UseCRLF = true

	if err := cw.Write([]string{
		"delegate_id", "conference_id", "delegation_id", "school",
		"first_name", "last_name", "email", "experience_level", "checked_in_at",
	}); err != nil {
		return
	}

	for _, del := range delegations {
		rows, err := e.Store.ListAllDelegatesByDelegation(ctx, del.ID)
		if err != nil {
			e.log().Error("exports.delegates: list", "delegationId", del.ID, "err", err)
			continue
		}
		for _, d := range rows {
			if d.IsDeleted {
				continue
			}
			checkedIn := ""
			if !d.CheckedInAt.IsZero() {
				checkedIn = d.CheckedInAt.UTC().Format(time.RFC3339)
			}
			_ = cw.Write([]string{
				d.ID,
				d.ConferenceID,
				d.DelegationID,
				del.School,
				d.FirstName,
				d.LastName,
				d.Email,
				string(d.ExperienceLevel),
				checkedIn,
			})
		}
	}
	cw.Flush()
}

func (e *ExportRoutes) log() *slog.Logger {
	if e.Logger != nil {
		return e.Logger
	}
	return slog.Default()
}

// handleSurveyResponsesCSV streams one row per survey response, one column
// per question. Advisor rows name the advisor; delegate rows are anonymous.
func (e *ExportRoutes) handleSurveyResponsesCSV(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if _, ok := auth.FromContext(ctx); !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if err := auth.MustBeStaffAdmin(ctx); err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	sv, err := e.Store.FindSurveyByID(ctx, strings.TrimSpace(r.URL.Query().Get("survey_id")))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		e.log().Error("exports.survey: load", "err", err)
		http.Error(w, "store unavailable", http.StatusServiceUnavailable)
		return
	}
	if err := e.Scoper.MustHaveScopeOnConference(ctx, sv.ConferenceID); err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	responses, err := e.Store.ListSurveyResponses(ctx, sv.ID)
	if err != nil {
		e.log().Error("exports.survey: list", "err", err)
		http.Error(w, "store unavailable", http.StatusServiceUnavailable)
		return
	}

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="survey-responses-%s.csv"`, sv.ID))
	if _, err := w.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
		return
	}
	cw := csv.NewWriter(w)
	cw.UseCRLF = true
	header := []string{"submitted_at", "respondent", "advisor_name", "advisor_email"}
	for _, q := range sv.Questions {
		header = append(header, q.Prompt)
	}
	if err := cw.Write(neutralizeFormulas(header)); err != nil {
		return
	}
	users := map[string]domain.User{}
	for _, resp := range responses {
		row := []string{resp.SubmittedAt.UTC().Format(time.RFC3339), string(resp.Respondent), "", ""}
		if resp.UserID != "" {
			u, ok := users[resp.UserID]
			if !ok {
				u, _ = e.Store.GetUser(ctx, resp.UserID)
				users[resp.UserID] = u
			}
			row[2], row[3] = u.Name, u.Email
		}
		answers := make(map[string]domain.SurveyAnswer, len(resp.Answers))
		for _, a := range resp.Answers {
			answers[a.QuestionID] = a
		}
		for _, q := range sv.Questions {
			a := answers[q.ID]
			switch {
			case a.Rating > 0:
				row = append(row, fmt.Sprintf("%d", a.Rating))
			case a.Choice != "":
				row = append(row, a.Choice)
			default:
				row = append(row, a.Text)
			}
		}
		_ = cw.Write(neutralizeFormulas(row))
	}
	cw.Flush()
}

// neutralizeFormulas prefixes cells a spreadsheet would run as a formula (CSV
// injection): anonymous delegates write some of them.
func neutralizeFormulas(row []string) []string {
	for i, cell := range row {
		if cell != "" && strings.ContainsRune("=+-@\t\r", rune(cell[0])) {
			row[i] = "'" + cell
		}
	}
	return row
}
