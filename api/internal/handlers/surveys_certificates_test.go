package handlers_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/numun/numun/api/internal/auth"
	"github.com/numun/numun/api/internal/domain"
	v1 "github.com/numun/numun/api/internal/gen/numun/v1"
	"github.com/numun/numun/api/internal/handlers"
	"github.com/numun/numun/api/internal/store"
)

func seedConference(t *testing.T, st *store.Client, startsAt time.Time) domain.Conference {
	t.Helper()
	c, err := st.CreateConference(context.Background(), domain.Conference{
		Name:     "Survey Test " + newUUID(t)[len(newUUID(t))-6:],
		Year:     startsAt.Year(),
		StartsAt: startsAt,
		EndsAt:   startsAt.Add(72 * time.Hour),
		Status:   domain.ConferenceStatusArchived,
		Metadata: map[string]string{handlers.SignatoryMetadataKey: "Henry Fleck"},
	})
	if err != nil {
		t.Fatalf("create conference: %v", err)
	}
	return c
}

func TestSurveyLifecycle(t *testing.T) {
	st := testStore(t)
	conf := seedConference(t, st, time.Now().Add(-96*time.Hour))
	svc := &handlers.SurveyService{Store: st, Scoper: auth.NewScoper(st)}
	pub := &handlers.PublicService{Store: st}
	admin := as("admin", domain.RoleStaffAdmin)

	advisor := seedUser(t, st, domain.RoleAdvisor, uniqueEmail(t, "survey-adv"))
	seedDelegation(t, st, conf.ID, advisor.ID)
	outsider := seedUser(t, st, domain.RoleAdvisor, uniqueEmail(t, "survey-out"))
	adv, out := as(advisor.ID, domain.RoleAdvisor), as(outsider.ID, domain.RoleAdvisor)

	created, err := svc.CreateSurvey(admin, connect.NewRequest(&v1.CreateSurveyRequest{
		ConferenceId: conf.ID,
		Title:        "How was NUMUN?",
		Audience:     v1.SurveyAudience_SURVEY_AUDIENCE_BOTH,
		Questions: []*v1.SurveyQuestion{
			{Prompt: "Overall", Kind: v1.SurveyQuestionKind_SURVEY_QUESTION_KIND_RATING, Required: true},
			{Prompt: "Comments", Kind: v1.SurveyQuestionKind_SURVEY_QUESTION_KIND_TEXT},
		},
	}))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	sv := created.Msg.Survey
	if sv.Status != v1.SurveyStatus_SURVEY_STATUS_DRAFT || sv.PublicToken == "" {
		t.Fatalf("new survey = %+v", sv)
	}

	listFor := func(ctx context.Context) []*v1.Survey {
		t.Helper()
		resp, err := svc.ListSurveys(ctx, connect.NewRequest(&v1.ListSurveysRequest{ConferenceId: conf.ID}))
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		return resp.Msg.Items
	}
	if got := listFor(adv); len(got) != 0 {
		t.Fatalf("advisor sees a draft: %+v", got)
	}

	open := v1.SurveyStatus_SURVEY_STATUS_OPEN
	updated, err := svc.UpdateSurvey(admin, connect.NewRequest(&v1.UpdateSurveyRequest{SurveyId: sv.Id, Status: &open, ExpectedVersion: sv.Version}))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	sv = updated.Msg.Survey

	if got := listFor(adv); len(got) != 1 || got[0].Answered || got[0].PublicToken != sv.PublicToken {
		t.Fatalf("advisor list = %+v", got)
	}
	if got := listFor(out); len(got) != 0 {
		t.Fatalf("advisor without a delegation sees %d surveys", len(got))
	}
	if got := listFor(as("staffer", domain.RoleStaffStaffer)); len(got) != 0 {
		t.Fatalf("staffer sees %d surveys", len(got))
	}
	_, err = svc.GetSurvey(out, connect.NewRequest(&v1.GetSurveyRequest{SurveyId: sv.Id}))
	wantCode(t, err, connect.CodeNotFound)

	submit := func(ctx context.Context, answers ...*v1.SurveyAnswer) error {
		_, err := svc.SubmitSurveyResponse(ctx, connect.NewRequest(&v1.SubmitSurveyResponseRequest{SurveyId: sv.Id, Answers: answers}))
		return err
	}
	wantCode(t, submit(adv, &v1.SurveyAnswer{QuestionId: "q2", Text: "no rating"}), connect.CodeInvalidArgument)
	if err := submit(adv, &v1.SurveyAnswer{QuestionId: "q1", Rating: 5}, &v1.SurveyAnswer{QuestionId: "q2", Text: "Great"}); err != nil {
		t.Fatalf("advisor submit: %v", err)
	}
	wantCode(t, submit(adv, &v1.SurveyAnswer{QuestionId: "q1", Rating: 4}), connect.CodeAlreadyExists)
	wantCode(t, submit(out, &v1.SurveyAnswer{QuestionId: "q1", Rating: 1}), connect.CodeNotFound)
	if got := listFor(adv); len(got) != 1 || !got[0].Answered {
		t.Fatalf("advisor list after answering = %+v", got)
	}

	_, err = pub.GetPublicSurvey(context.Background(), connect.NewRequest(&v1.GetPublicSurveyRequest{SurveyId: sv.Id, Token: "wrong"}))
	wantCode(t, err, connect.CodeNotFound)
	ps, err := pub.GetPublicSurvey(context.Background(), connect.NewRequest(&v1.GetPublicSurveyRequest{SurveyId: sv.Id, Token: sv.PublicToken}))
	if err != nil || ps.Msg.Survey.ConferenceName != conf.Name || len(ps.Msg.Survey.Questions) != 2 {
		t.Fatalf("public get = %+v, %v", ps, err)
	}
	for _, rating := range []int32{2, 3} {
		if _, err := pub.SubmitPublicSurveyResponse(context.Background(), connect.NewRequest(&v1.SubmitPublicSurveyResponseRequest{
			SurveyId: sv.Id, Token: sv.PublicToken, Answers: []*v1.SurveyAnswer{{QuestionId: "q1", Rating: rating}},
		})); err != nil {
			t.Fatalf("delegate submit: %v", err)
		}
	}

	current, err := svc.GetSurvey(admin, connect.NewRequest(&v1.GetSurveyRequest{SurveyId: sv.Id}))
	if err != nil {
		t.Fatalf("admin get: %v", err)
	}
	sv = current.Msg.Survey
	if sv.ResponseCount != 3 {
		t.Fatalf("response count = %d, want 3", sv.ResponseCount)
	}
	_, err = svc.UpdateSurvey(admin, connect.NewRequest(&v1.UpdateSurveyRequest{
		SurveyId: sv.Id, QuestionsSet: true, ExpectedVersion: sv.Version,
		Questions: []*v1.SurveyQuestion{{Prompt: "New", Kind: v1.SurveyQuestionKind_SURVEY_QUESTION_KIND_TEXT}},
	}))
	wantCode(t, err, connect.CodeFailedPrecondition)

	results, err := svc.GetSurveyResults(admin, connect.NewRequest(&v1.GetSurveyResultsRequest{SurveyId: sv.Id}))
	if err != nil {
		t.Fatalf("results: %v", err)
	}
	r := results.Msg
	if r.AdvisorResponses != 1 || r.DelegateResponses != 2 || r.Questions[0].RatingAverage != 10.0/3 || len(r.Questions[1].Texts) != 1 {
		t.Fatalf("results = %+v", r)
	}
	_, err = svc.GetSurveyResults(adv, connect.NewRequest(&v1.GetSurveyResultsRequest{SurveyId: sv.Id}))
	wantCode(t, err, connect.CodeNotFound)

	closed := v1.SurveyStatus_SURVEY_STATUS_CLOSED
	if _, err := svc.UpdateSurvey(admin, connect.NewRequest(&v1.UpdateSurveyRequest{SurveyId: sv.Id, Status: &closed, ExpectedVersion: sv.Version})); err != nil {
		t.Fatalf("close: %v", err)
	}
	_, err = pub.SubmitPublicSurveyResponse(context.Background(), connect.NewRequest(&v1.SubmitPublicSurveyResponseRequest{
		SurveyId: sv.Id, Token: sv.PublicToken, Answers: []*v1.SurveyAnswer{{QuestionId: "q1", Rating: 1}},
	}))
	wantCode(t, err, connect.CodeNotFound)
}

func TestCertificates(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	starts := time.Now().Add(-48 * time.Hour).UTC().Truncate(24 * time.Hour)
	conf := seedConference(t, st, starts)

	advisor := seedUser(t, st, domain.RoleAdvisor, uniqueEmail(t, "cert-adv"))
	other := seedUser(t, st, domain.RoleAdvisor, uniqueEmail(t, "cert-other"))
	del := seedDelegation(t, st, conf.ID, advisor.ID)
	present, err := st.CreateDelegate(ctx, domain.Delegate{ConferenceID: conf.ID, DelegationID: del.ID, FirstName: "Ada", LastName: "Lovelace"})
	if err != nil {
		t.Fatalf("create delegate: %v", err)
	}
	if _, err := st.CreateDelegate(ctx, domain.Delegate{ConferenceID: conf.ID, DelegationID: del.ID, FirstName: "Absent", LastName: "Delegate"}); err != nil {
		t.Fatalf("create delegate: %v", err)
	}
	if _, err := st.CheckInDelegate(ctx, del.ID, present.ID, "admin"); err != nil {
		t.Fatalf("check in: %v", err)
	}
	committee, err := st.CreateCommittee(ctx, domain.Committee{ConferenceID: conf.ID, Name: "Security Council"})
	if err != nil {
		t.Fatalf("create committee: %v", err)
	}
	position, err := st.CreatePosition(ctx, domain.Position{CommitteeID: committee.ID, ConferenceID: conf.ID, Name: "France"})
	if err != nil {
		t.Fatalf("create position: %v", err)
	}
	a, err := st.CreateAssignment(ctx, domain.Assignment{ConferenceID: conf.ID, CommitteeID: committee.ID, PositionID: position.ID, DelegationID: del.ID, DelegateID: present.ID})
	if err != nil {
		t.Fatalf("create assignment: %v", err)
	}
	if _, err := st.ApproveAssignment(ctx, position.ID, present.ID, a.Version, "admin"); err != nil {
		t.Fatalf("approve: %v", err)
	}
	if _, err := st.CreateAward(ctx, domain.Award{ConferenceID: conf.ID, Name: "Best Delegate", Recipients: []domain.AwardRecipient{
		{Kind: domain.AwardRecipientKindDelegate, ID: present.ID},
		{Kind: domain.AwardRecipientKindCommittee, ID: committee.ID},
	}}); err != nil {
		t.Fatalf("create award: %v", err)
	}

	routes := &handlers.CertificateRoutes{Store: st, Scoper: auth.NewScoper(st)}
	mux := http.NewServeMux()
	routes.Register(mux)
	get := func(ctx context.Context, url string) (int, []byte) {
		t.Helper()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil).WithContext(ctx))
		return rec.Code, rec.Body.Bytes()
	}
	pages := func(body []byte) int { return bytes.Count(body, []byte("/Type /Page\n")) }

	adv := as(advisor.ID, domain.RoleAdvisor)
	admin := as("admin", domain.RoleStaffAdmin)
	byDelegation := "/v1/certificates/participation.pdf?delegation_id=" + del.ID

	routes.Now = func() time.Time { return starts.Add(-time.Hour) }
	if code, _ := get(adv, byDelegation); code != http.StatusConflict {
		t.Fatalf("advisor before the conference: %d, want 409", code)
	}
	if code, body := get(admin, byDelegation); code != http.StatusOK || pages(body) != 1 {
		t.Fatalf("admin before the conference: %d with %d pages", code, pages(body))
	}
	routes.Now = nil

	for _, tc := range []struct {
		name  string
		ctx   context.Context
		url   string
		code  int
		pages int
	}{
		{"advisor, checked in only", adv, byDelegation, 200, 1},
		{"advisor can't include all", adv, byDelegation + "&include=all", 200, 1},
		{"admin includes all", admin, byDelegation + "&include=all", 200, 2},
		{"other advisor", as(other.ID, domain.RoleAdvisor), byDelegation, 404, 0},
		{"committee, admin", admin, "/v1/certificates/participation.pdf?committee_id=" + committee.ID, 200, 1},
		{"committee, advisor", adv, "/v1/certificates/participation.pdf?committee_id=" + committee.ID, 404, 0},
		{"both ids", admin, byDelegation + "&committee_id=" + committee.ID, 400, 0},
		{"awards, advisor", adv, "/v1/certificates/awards.pdf?delegation_id=" + del.ID, 200, 1},
		{"awards, conference, admin", admin, "/v1/certificates/awards.pdf?conference_id=" + conf.ID, 200, 1},
		{"awards, conference, advisor", adv, "/v1/certificates/awards.pdf?conference_id=" + conf.ID, 404, 0},
	} {
		code, body := get(tc.ctx, tc.url)
		if code != tc.code || pages(body) != tc.pages {
			t.Errorf("%s: %d with %d pages, want %d with %d", tc.name, code, pages(body), tc.code, tc.pages)
		}
	}
}
