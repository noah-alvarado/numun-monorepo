package handlers

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"connectrpc.com/connect"

	"github.com/numun/numun/api/internal/auth"
	"github.com/numun/numun/api/internal/domain"
	v1 "github.com/numun/numun/api/internal/gen/numun/v1"
	"github.com/numun/numun/api/internal/store"
)

// SurveyService implements numunv1connect.SurveyServiceHandler
// (API.md §10.16). Staff-admins write surveys and read results;
// advisors list and answer the open ones addressed to them in conferences
// where they advise a delegation. Staffers have no survey access.
type SurveyService struct {
	Store  *store.Client
	Scoper *auth.Scoper
	Logger *slog.Logger
}

func (s *SurveyService) ListSurveys(ctx context.Context, req *connect.Request[v1.ListSurveysRequest]) (*connect.Response[v1.ListSurveysResponse], error) {
	caller, ok := auth.FromContext(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("no caller"))
	}
	conferenceID := strings.TrimSpace(req.Msg.GetConferenceId())
	if conferenceID != "" {
		if err := s.Scoper.MustHaveScopeOnConference(ctx, conferenceID); err != nil {
			return nil, mapScopeErr(err)
		}
	}
	out := &v1.ListSurveysResponse{}
	if caller.Role == domain.RoleStaffStaffer {
		return connect.NewResponse(out), nil
	}
	var (
		surveys []domain.Survey
		err     error
	)
	if conferenceID != "" {
		surveys, err = s.Store.ListSurveysByConference(ctx, conferenceID)
	} else {
		surveys, err = s.Store.ListAllSurveys(ctx)
	}
	if err != nil {
		s.log().Error("ListSurveys: store", "err", err)
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("store unavailable"))
	}
	if caller.Role == domain.RoleStaffAdmin {
		for _, sv := range surveys {
			out.Items = append(out.Items, surveyToProto(sv, true))
		}
		return connect.NewResponse(out), nil
	}
	conferences, err := s.advisedConferences(ctx, caller.UserID)
	if err != nil {
		s.log().Error("ListSurveys: advisorships", "err", err)
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("store unavailable"))
	}
	for _, sv := range surveys {
		if !advisorMayAnswer(sv, conferences) {
			continue
		}
		p := surveyToProto(sv, sv.Audience.Includes(domain.SurveyRespondentDelegate))
		if p.Answered, err = s.Store.HasAdvisorResponded(ctx, sv.ID, caller.UserID); err != nil {
			s.log().Error("ListSurveys: answered", "err", err)
			return nil, connect.NewError(connect.CodeUnavailable, errors.New("store unavailable"))
		}
		out.Items = append(out.Items, p)
	}
	return connect.NewResponse(out), nil
}

func (s *SurveyService) GetSurvey(ctx context.Context, req *connect.Request[v1.GetSurveyRequest]) (*connect.Response[v1.GetSurveyResponse], error) {
	caller, sv, err := s.load(ctx, req.Msg.GetSurveyId())
	if err != nil {
		return nil, err
	}
	if caller.Role == domain.RoleStaffAdmin {
		return connect.NewResponse(&v1.GetSurveyResponse{Survey: surveyToProto(sv, true)}), nil
	}
	if err := s.mustBeAbleToAnswer(ctx, caller, sv); err != nil {
		return nil, err
	}
	p := surveyToProto(sv, sv.Audience.Includes(domain.SurveyRespondentDelegate))
	if p.Answered, err = s.Store.HasAdvisorResponded(ctx, sv.ID, caller.UserID); err != nil {
		s.log().Error("GetSurvey: answered", "err", err)
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("store unavailable"))
	}
	return connect.NewResponse(&v1.GetSurveyResponse{Survey: p}), nil
}

func (s *SurveyService) CreateSurvey(ctx context.Context, req *connect.Request[v1.CreateSurveyRequest]) (*connect.Response[v1.CreateSurveyResponse], error) {
	if err := auth.MustBeStaffAdmin(ctx); err != nil {
		return nil, mapScopeErr(err)
	}
	caller, _ := auth.FromContext(ctx)
	conferenceID := strings.TrimSpace(req.Msg.GetConferenceId())
	if err := s.Scoper.MustHaveScopeOnConference(ctx, conferenceID); err != nil {
		return nil, mapScopeErr(err)
	}
	if _, err := s.Store.GetConference(ctx, conferenceID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("conference not found"))
		}
		s.log().Error("CreateSurvey: conference", "err", err)
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("store unavailable"))
	}
	questions, err := surveyQuestionsFromProto(req.Msg.GetQuestions())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	sv, err := s.Store.CreateSurvey(ctx, domain.Survey{
		ConferenceID: conferenceID,
		Title:        strings.TrimSpace(req.Msg.GetTitle()),
		Intro:        strings.TrimSpace(req.Msg.GetIntro()),
		Audience:     domainSurveyAudience(req.Msg.GetAudience()),
		Status:       domain.SurveyStatusDraft,
		Questions:    questions,
		CreatedBy:    caller.UserID,
	})
	if err != nil {
		s.log().Error("CreateSurvey: store", "err", err)
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("store unavailable"))
	}
	s.audit(ctx, caller, domain.AuthEventSurveyCreated, sv, nil)
	return connect.NewResponse(&v1.CreateSurveyResponse{Survey: surveyToProto(sv, true)}), nil
}

func (s *SurveyService) UpdateSurvey(ctx context.Context, req *connect.Request[v1.UpdateSurveyRequest]) (*connect.Response[v1.UpdateSurveyResponse], error) {
	if err := auth.MustBeStaffAdmin(ctx); err != nil {
		return nil, mapScopeErr(err)
	}
	caller, sv, err := s.load(ctx, req.Msg.GetSurveyId())
	if err != nil {
		return nil, err
	}
	patch := store.UpdateSurveyPatch{UpdatedBy: caller.UserID}
	meta := map[string]string{}
	if v := req.Msg.Title; v != nil {
		t := strings.TrimSpace(*v)
		if t == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("title must not be empty"))
		}
		patch.Title = &t
	}
	if v := req.Msg.Intro; v != nil {
		t := strings.TrimSpace(*v)
		patch.Intro = &t
	}
	if req.Msg.Audience != nil {
		a := domainSurveyAudience(req.Msg.GetAudience())
		patch.Audience = &a
		meta["audience"] = string(a)
	}
	if req.Msg.Status != nil {
		st := domainSurveyStatus(req.Msg.GetStatus())
		patch.Status = &st
		meta["status"] = string(st)
	}
	if req.Msg.GetQuestionsSet() {
		qs, err := surveyQuestionsFromProto(req.Msg.GetQuestions())
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
		patch.Questions = &qs
		meta["questionsReplaced"] = "true"
	}
	updated, err := s.Store.UpdateSurvey(ctx, sv, int(req.Msg.GetExpectedVersion()), patch)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return nil, connect.NewError(connect.CodeNotFound, errors.New("not found"))
	case errors.Is(err, store.ErrVersionMismatch):
		return nil, connect.NewError(connect.CodeAborted, errors.New("version mismatch"))
	case errors.Is(err, store.ErrSurveyHasResponses):
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("questions can't change, and the survey can't go back to draft, once it has responses"))
	case err != nil:
		s.log().Error("UpdateSurvey: store", "err", err)
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("store unavailable"))
	}
	s.audit(ctx, caller, domain.AuthEventSurveyModified, updated, meta)
	return connect.NewResponse(&v1.UpdateSurveyResponse{Survey: surveyToProto(updated, true)}), nil
}

func (s *SurveyService) DeleteSurvey(ctx context.Context, req *connect.Request[v1.DeleteSurveyRequest]) (*connect.Response[v1.DeleteSurveyResponse], error) {
	if err := auth.MustBeStaffAdmin(ctx); err != nil {
		return nil, mapScopeErr(err)
	}
	caller, sv, err := s.load(ctx, req.Msg.GetSurveyId())
	if err != nil {
		return nil, err
	}
	if err := s.Store.SoftDeleteSurvey(ctx, sv, int(req.Msg.GetExpectedVersion()), caller.UserID); err != nil {
		if errors.Is(err, store.ErrVersionMismatch) {
			return nil, connect.NewError(connect.CodeAborted, errors.New("version mismatch"))
		}
		s.log().Error("DeleteSurvey: store", "err", err)
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("store unavailable"))
	}
	s.audit(ctx, caller, domain.AuthEventSurveyDeleted, sv, nil)
	return connect.NewResponse(&v1.DeleteSurveyResponse{}), nil
}

func (s *SurveyService) SubmitSurveyResponse(ctx context.Context, req *connect.Request[v1.SubmitSurveyResponseRequest]) (*connect.Response[v1.SubmitSurveyResponseResponse], error) {
	caller, sv, err := s.load(ctx, req.Msg.GetSurveyId())
	if err != nil {
		return nil, err
	}
	if err := s.mustBeAbleToAnswer(ctx, caller, sv); err != nil {
		return nil, err
	}
	answers, err := validateSurveyAnswers(sv.Questions, req.Msg.GetAnswers())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	err = s.Store.PutSurveyResponse(ctx, sv, domain.SurveyResponse{
		Respondent: domain.SurveyRespondentAdvisor,
		UserID:     caller.UserID,
		Answers:    answers,
	})
	if err := surveySubmitErr(err, s.log()); err != nil {
		return nil, err
	}
	return connect.NewResponse(&v1.SubmitSurveyResponseResponse{}), nil
}

func (s *SurveyService) GetSurveyResults(ctx context.Context, req *connect.Request[v1.GetSurveyResultsRequest]) (*connect.Response[v1.GetSurveyResultsResponse], error) {
	if err := auth.MustBeStaffAdmin(ctx); err != nil {
		return nil, mapScopeErr(err)
	}
	_, sv, err := s.load(ctx, req.Msg.GetSurveyId())
	if err != nil {
		return nil, err
	}
	responses, err := s.Store.ListSurveyResponses(ctx, sv.ID)
	if err != nil {
		s.log().Error("GetSurveyResults: store", "err", err)
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("store unavailable"))
	}
	out := summarizeSurvey(sv, responses)
	out.Survey = surveyToProto(sv, true)
	return connect.NewResponse(out), nil
}

// load resolves the caller and a live survey, applying the conference scope
// check; staffers get not_found.
func (s *SurveyService) load(ctx context.Context, rawID string) (auth.Caller, domain.Survey, error) {
	caller, ok := auth.FromContext(ctx)
	if !ok {
		return auth.Caller{}, domain.Survey{}, connect.NewError(connect.CodeUnauthenticated, errors.New("no caller"))
	}
	id := strings.TrimSpace(rawID)
	if id == "" {
		return caller, domain.Survey{}, connect.NewError(connect.CodeInvalidArgument, errors.New("survey_id required"))
	}
	if caller.Role == domain.RoleStaffStaffer {
		return caller, domain.Survey{}, connect.NewError(connect.CodeNotFound, errors.New("not found"))
	}
	sv, err := s.Store.FindSurveyByID(ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return caller, domain.Survey{}, connect.NewError(connect.CodeNotFound, errors.New("not found"))
		}
		s.log().Error("survey: load", "err", err)
		return caller, domain.Survey{}, connect.NewError(connect.CodeUnavailable, errors.New("store unavailable"))
	}
	if err := s.Scoper.MustHaveScopeOnConference(ctx, sv.ConferenceID); err != nil {
		return caller, domain.Survey{}, mapScopeErr(err)
	}
	return caller, sv, nil
}

// mustBeAbleToAnswer gates advisors to open advisor surveys in conferences
// where they advise a delegation; everything else is not_found.
func (s *SurveyService) mustBeAbleToAnswer(ctx context.Context, caller auth.Caller, sv domain.Survey) error {
	if caller.Role != domain.RoleAdvisor {
		return connect.NewError(connect.CodeNotFound, errors.New("not found"))
	}
	conferences, err := s.advisedConferences(ctx, caller.UserID)
	if err != nil {
		s.log().Error("survey: advisorships", "err", err)
		return connect.NewError(connect.CodeUnavailable, errors.New("store unavailable"))
	}
	if !advisorMayAnswer(sv, conferences) {
		return connect.NewError(connect.CodeNotFound, errors.New("not found"))
	}
	return nil
}

func (s *SurveyService) advisedConferences(ctx context.Context, userID string) (map[string]bool, error) {
	links, err := s.Store.ListAdvisorshipsByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(links))
	for _, l := range links {
		out[l.ConferenceID] = true
	}
	return out, nil
}

func advisorMayAnswer(sv domain.Survey, conferences map[string]bool) bool {
	return sv.Status == domain.SurveyStatusOpen &&
		sv.Audience.Includes(domain.SurveyRespondentAdvisor) &&
		conferences[sv.ConferenceID]
}

func (s *SurveyService) audit(ctx context.Context, caller auth.Caller, kind domain.AuthAuditEventKind, sv domain.Survey, extra map[string]string) {
	meta := map[string]string{"surveyId": sv.ID, "conferenceId": sv.ConferenceID}
	for k, v := range extra {
		meta[k] = v
	}
	if err := s.Store.RecordAuthEvent(ctx, domain.AuthAuditEvent{
		UserID:      caller.UserID,
		ActorUserID: caller.UserID,
		Kind:        kind,
		Metadata:    meta,
	}); err != nil {
		s.log().Warn("audit write failed", "kind", kind, "err", err)
	}
}

func (s *SurveyService) log() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.Default()
}

// GetPublicSurvey serves a survey to a delegate holding its link.
func (s *PublicService) GetPublicSurvey(ctx context.Context, req *connect.Request[v1.GetPublicSurveyRequest]) (*connect.Response[v1.GetPublicSurveyResponse], error) {
	sv, err := s.publicSurvey(ctx, req.Msg.GetSurveyId(), req.Msg.GetToken())
	if err != nil {
		return nil, err
	}
	conferenceName := ""
	if conf, err := s.Store.GetConference(ctx, sv.ConferenceID); err == nil {
		conferenceName = conf.Name
	}
	return connect.NewResponse(&v1.GetPublicSurveyResponse{Survey: &v1.PublicSurvey{
		SurveyId:       sv.ID,
		Title:          sv.Title,
		Intro:          sv.Intro,
		ConferenceName: conferenceName,
		Questions:      surveyQuestionsToProto(sv.Questions),
	}}), nil
}

// SubmitPublicSurveyResponse records an anonymous delegate response. Nothing
// about the respondent is stored with it.
func (s *PublicService) SubmitPublicSurveyResponse(ctx context.Context, req *connect.Request[v1.SubmitPublicSurveyResponseRequest]) (*connect.Response[v1.SubmitPublicSurveyResponseResponse], error) {
	sv, err := s.publicSurvey(ctx, req.Msg.GetSurveyId(), req.Msg.GetToken())
	if err != nil {
		return nil, err
	}
	answers, err := validateSurveyAnswers(sv.Questions, req.Msg.GetAnswers())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	err = s.Store.PutSurveyResponse(ctx, sv, domain.SurveyResponse{
		Respondent: domain.SurveyRespondentDelegate,
		Answers:    answers,
	})
	if err := surveySubmitErr(err, s.log()); err != nil {
		return nil, err
	}
	return connect.NewResponse(&v1.SubmitPublicSurveyResponseResponse{}), nil
}

// publicSurvey returns the survey only if it's open, addressed to delegates,
// and token matches; every other case is the same not_found.
func (s *PublicService) publicSurvey(ctx context.Context, id, token string) (domain.Survey, error) {
	notFound := connect.NewError(connect.CodeNotFound, errors.New("this survey link isn't valid or the survey has closed"))
	sv, err := s.Store.FindSurveyByID(ctx, strings.TrimSpace(id))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return domain.Survey{}, notFound
		}
		s.log().Error("public survey: load", "err", err)
		return domain.Survey{}, connect.NewError(connect.CodeUnavailable, errors.New("store unavailable"))
	}
	if subtle.ConstantTimeCompare([]byte(token), []byte(sv.PublicToken)) != 1 ||
		sv.Status != domain.SurveyStatusOpen ||
		!sv.Audience.Includes(domain.SurveyRespondentDelegate) {
		return domain.Survey{}, notFound
	}
	return sv, nil
}

func surveySubmitErr(err error, log *slog.Logger) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, store.ErrAlreadyExists):
		return connect.NewError(connect.CodeAlreadyExists, errors.New("you've already answered this survey"))
	case errors.Is(err, store.ErrSurveyNotTakingResponses):
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("this survey isn't taking responses"))
	}
	log.Error("survey: put response", "err", err)
	return connect.NewError(connect.CodeUnavailable, errors.New("store unavailable"))
}

// surveyQuestionsFromProto validates a question list and numbers it q1…qN.
func surveyQuestionsFromProto(in []*v1.SurveyQuestion) ([]domain.SurveyQuestion, error) {
	if len(in) == 0 || len(in) > 30 {
		return nil, errors.New("a survey needs 1 to 30 questions")
	}
	out := make([]domain.SurveyQuestion, 0, len(in))
	for i, q := range in {
		dq := domain.SurveyQuestion{
			ID:       fmt.Sprintf("q%d", i+1),
			Prompt:   strings.TrimSpace(q.GetPrompt()),
			Required: q.GetRequired(),
		}
		if dq.Prompt == "" {
			return nil, fmt.Errorf("question %d needs a prompt", i+1)
		}
		switch q.GetKind() {
		case v1.SurveyQuestionKind_SURVEY_QUESTION_KIND_RATING:
			dq.Kind = domain.SurveyQuestionRating
		case v1.SurveyQuestionKind_SURVEY_QUESTION_KIND_TEXT:
			dq.Kind = domain.SurveyQuestionText
		case v1.SurveyQuestionKind_SURVEY_QUESTION_KIND_CHOICE:
			dq.Kind = domain.SurveyQuestionChoice
			seen := map[string]bool{}
			for _, o := range q.GetOptions() {
				o = strings.TrimSpace(o)
				if o == "" || seen[o] {
					return nil, fmt.Errorf("question %d has a blank or repeated option", i+1)
				}
				seen[o] = true
				dq.Options = append(dq.Options, o)
			}
			if len(dq.Options) < 2 || len(dq.Options) > 10 {
				return nil, fmt.Errorf("question %d needs 2 to 10 options", i+1)
			}
		default:
			return nil, fmt.Errorf("question %d has no kind", i+1)
		}
		out = append(out, dq)
	}
	return out, nil
}

// validateSurveyAnswers checks answers against the questions: every answer
// matches a question and fits its kind, no question is answered twice, and
// required questions are answered. Blank answers are dropped.
func validateSurveyAnswers(questions []domain.SurveyQuestion, in []*v1.SurveyAnswer) ([]domain.SurveyAnswer, error) {
	byID := make(map[string]domain.SurveyQuestion, len(questions))
	for _, q := range questions {
		byID[q.ID] = q
	}
	answered := map[string]domain.SurveyAnswer{}
	for _, a := range in {
		q, ok := byID[a.GetQuestionId()]
		if !ok {
			return nil, fmt.Errorf("unknown question %q", a.GetQuestionId())
		}
		if _, dup := answered[q.ID]; dup {
			return nil, fmt.Errorf("question %q answered twice", q.ID)
		}
		da := domain.SurveyAnswer{QuestionID: q.ID}
		switch q.Kind {
		case domain.SurveyQuestionRating:
			if a.GetRating() == 0 {
				continue
			}
			if a.GetRating() < 1 || a.GetRating() > 5 {
				return nil, fmt.Errorf("%q needs a rating from 1 to 5", q.Prompt)
			}
			da.Rating = int(a.GetRating())
		case domain.SurveyQuestionText:
			da.Text = strings.TrimSpace(a.GetText())
			if da.Text == "" {
				continue
			}
			if len([]rune(da.Text)) > 2000 {
				return nil, fmt.Errorf("%q is limited to 2000 characters", q.Prompt)
			}
		case domain.SurveyQuestionChoice:
			da.Choice = strings.TrimSpace(a.GetChoice())
			if da.Choice == "" {
				continue
			}
			valid := false
			for _, o := range q.Options {
				valid = valid || o == da.Choice
			}
			if !valid {
				return nil, fmt.Errorf("%q has no option %q", q.Prompt, da.Choice)
			}
		}
		answered[q.ID] = da
	}
	out := make([]domain.SurveyAnswer, 0, len(answered))
	for _, q := range questions {
		a, ok := answered[q.ID]
		if !ok {
			if q.Required {
				return nil, fmt.Errorf("%q is required", q.Prompt)
			}
			continue
		}
		out = append(out, a)
	}
	if len(out) == 0 {
		return nil, errors.New("answer at least one question")
	}
	return out, nil
}

// summarizeSurvey tallies responses per question.
func summarizeSurvey(sv domain.Survey, responses []domain.SurveyResponse) *v1.GetSurveyResultsResponse {
	out := &v1.GetSurveyResultsResponse{}
	results := make(map[string]*v1.SurveyQuestionResult, len(sv.Questions))
	for _, q := range sv.Questions {
		r := &v1.SurveyQuestionResult{QuestionId: q.ID}
		switch q.Kind {
		case domain.SurveyQuestionRating:
			r.RatingCounts = make([]int32, 5)
		case domain.SurveyQuestionChoice:
			r.OptionCounts = make([]int32, len(q.Options))
		}
		results[q.ID] = r
		out.Questions = append(out.Questions, r)
	}
	ratingSums := map[string]int{}
	for i := len(responses) - 1; i >= 0; i-- {
		resp := responses[i]
		if resp.Respondent == domain.SurveyRespondentAdvisor {
			out.AdvisorResponses++
		} else {
			out.DelegateResponses++
		}
		for _, a := range resp.Answers {
			r, ok := results[a.QuestionID]
			if !ok {
				continue
			}
			r.AnswerCount++
			switch {
			case r.RatingCounts != nil && a.Rating >= 1 && a.Rating <= 5:
				r.RatingCounts[a.Rating-1]++
				ratingSums[a.QuestionID] += a.Rating
			case r.OptionCounts != nil:
				for oi, o := range optionsOf(sv, a.QuestionID) {
					if o == a.Choice {
						r.OptionCounts[oi]++
					}
				}
			case a.Text != "":
				r.Texts = append(r.Texts, a.Text)
			}
		}
	}
	for id, sum := range ratingSums {
		if r := results[id]; r.AnswerCount > 0 {
			r.RatingAverage = float64(sum) / float64(r.AnswerCount)
		}
	}
	return out
}

func optionsOf(sv domain.Survey, questionID string) []string {
	for _, q := range sv.Questions {
		if q.ID == questionID {
			return q.Options
		}
	}
	return nil
}

func surveyToProto(sv domain.Survey, withToken bool) *v1.Survey {
	p := &v1.Survey{
		Id:            sv.ID,
		ConferenceId:  sv.ConferenceID,
		Title:         sv.Title,
		Intro:         sv.Intro,
		Audience:      protoSurveyAudience(sv.Audience),
		Status:        protoSurveyStatus(sv.Status),
		Questions:     surveyQuestionsToProto(sv.Questions),
		ResponseCount: int32(sv.ResponseCount),
		Version:       int32(sv.Version),
		CreatedAt:     tsOrNilFor(sv.CreatedAt),
		UpdatedAt:     tsOrNilFor(sv.UpdatedAt),
	}
	if withToken {
		p.PublicToken = sv.PublicToken
	}
	return p
}

func surveyQuestionsToProto(qs []domain.SurveyQuestion) []*v1.SurveyQuestion {
	out := make([]*v1.SurveyQuestion, 0, len(qs))
	for _, q := range qs {
		kind := v1.SurveyQuestionKind_SURVEY_QUESTION_KIND_TEXT
		switch q.Kind {
		case domain.SurveyQuestionRating:
			kind = v1.SurveyQuestionKind_SURVEY_QUESTION_KIND_RATING
		case domain.SurveyQuestionChoice:
			kind = v1.SurveyQuestionKind_SURVEY_QUESTION_KIND_CHOICE
		}
		out = append(out, &v1.SurveyQuestion{Id: q.ID, Prompt: q.Prompt, Kind: kind, Required: q.Required, Options: q.Options})
	}
	return out
}

func domainSurveyAudience(a v1.SurveyAudience) domain.SurveyAudience {
	switch a {
	case v1.SurveyAudience_SURVEY_AUDIENCE_DELEGATES:
		return domain.SurveyAudienceDelegates
	case v1.SurveyAudience_SURVEY_AUDIENCE_BOTH:
		return domain.SurveyAudienceBoth
	}
	return domain.SurveyAudienceAdvisors
}

func protoSurveyAudience(a domain.SurveyAudience) v1.SurveyAudience {
	switch a {
	case domain.SurveyAudienceDelegates:
		return v1.SurveyAudience_SURVEY_AUDIENCE_DELEGATES
	case domain.SurveyAudienceBoth:
		return v1.SurveyAudience_SURVEY_AUDIENCE_BOTH
	}
	return v1.SurveyAudience_SURVEY_AUDIENCE_ADVISORS
}

func domainSurveyStatus(st v1.SurveyStatus) domain.SurveyStatus {
	switch st {
	case v1.SurveyStatus_SURVEY_STATUS_OPEN:
		return domain.SurveyStatusOpen
	case v1.SurveyStatus_SURVEY_STATUS_CLOSED:
		return domain.SurveyStatusClosed
	}
	return domain.SurveyStatusDraft
}

func protoSurveyStatus(st domain.SurveyStatus) v1.SurveyStatus {
	switch st {
	case domain.SurveyStatusOpen:
		return v1.SurveyStatus_SURVEY_STATUS_OPEN
	case domain.SurveyStatusClosed:
		return v1.SurveyStatus_SURVEY_STATUS_CLOSED
	}
	return v1.SurveyStatus_SURVEY_STATUS_DRAFT
}
