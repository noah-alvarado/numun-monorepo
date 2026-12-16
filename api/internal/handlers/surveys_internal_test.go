package handlers

import (
	"strings"
	"testing"
	"time"

	"github.com/numun/numun/api/internal/domain"
	v1 "github.com/numun/numun/api/internal/gen/numun/v1"
)

var testQuestions = []domain.SurveyQuestion{
	{ID: "q1", Prompt: "Overall", Kind: domain.SurveyQuestionRating, Required: true},
	{ID: "q2", Prompt: "Comments", Kind: domain.SurveyQuestionText},
	{ID: "q3", Prompt: "Again?", Kind: domain.SurveyQuestionChoice, Options: []string{"Yes", "No"}},
}

func TestSurveyQuestionsAreNumberedAndChecked(t *testing.T) {
	qs, err := surveyQuestionsFromProto([]*v1.SurveyQuestion{
		{Id: "ignored", Prompt: " Overall ", Kind: v1.SurveyQuestionKind_SURVEY_QUESTION_KIND_RATING, Options: []string{"dropped"}},
		{Prompt: "Again?", Kind: v1.SurveyQuestionKind_SURVEY_QUESTION_KIND_CHOICE, Options: []string{"Yes", " No "}},
	})
	if err != nil {
		t.Fatalf("valid questions: %v", err)
	}
	if qs[0].ID != "q1" || qs[1].ID != "q2" || qs[0].Prompt != "Overall" || qs[0].Options != nil || qs[1].Options[1] != "No" {
		t.Fatalf("got %+v", qs)
	}

	for name, in := range map[string][]*v1.SurveyQuestion{
		"none":           nil,
		"no kind":        {{Prompt: "x"}},
		"blank prompt":   {{Prompt: " ", Kind: v1.SurveyQuestionKind_SURVEY_QUESTION_KIND_TEXT}},
		"one option":     {{Prompt: "x", Kind: v1.SurveyQuestionKind_SURVEY_QUESTION_KIND_CHOICE, Options: []string{"a"}}},
		"repeat options": {{Prompt: "x", Kind: v1.SurveyQuestionKind_SURVEY_QUESTION_KIND_CHOICE, Options: []string{"a", "a"}}},
	} {
		if _, err := surveyQuestionsFromProto(in); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestSurveyAnswersAreValidatedAgainstQuestions(t *testing.T) {
	got, err := validateSurveyAnswers(testQuestions, []*v1.SurveyAnswer{
		{QuestionId: "q3", Choice: "No"},
		{QuestionId: "q2", Text: "  "},
		{QuestionId: "q1", Rating: 4},
	})
	if err != nil {
		t.Fatalf("valid answers: %v", err)
	}
	if len(got) != 2 || got[0].QuestionID != "q1" || got[0].Rating != 4 || got[1].Choice != "No" {
		t.Fatalf("got %+v; want q1 then q3, blank text dropped", got)
	}

	for name, in := range map[string][]*v1.SurveyAnswer{
		"missing required": {{QuestionId: "q2", Text: "hi"}},
		"unknown question": {{QuestionId: "q1", Rating: 3}, {QuestionId: "q9", Text: "x"}},
		"answered twice":   {{QuestionId: "q1", Rating: 3}, {QuestionId: "q1", Rating: 4}},
		"rating too high":  {{QuestionId: "q1", Rating: 6}},
		"not an option":    {{QuestionId: "q1", Rating: 3}, {QuestionId: "q3", Choice: "Maybe"}},
		"text too long":    {{QuestionId: "q1", Rating: 3}, {QuestionId: "q2", Text: strings.Repeat("x", 2001)}},
	} {
		if _, err := validateSurveyAnswers(testQuestions, in); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	optional := []domain.SurveyQuestion{{ID: "q1", Prompt: "Comments", Kind: domain.SurveyQuestionText}}
	if _, err := validateSurveyAnswers(optional, nil); err == nil {
		t.Error("an empty response was accepted")
	}
}

func TestSummarizeSurvey(t *testing.T) {
	sv := domain.Survey{Questions: testQuestions}
	t0 := time.Date(2027, 4, 12, 0, 0, 0, 0, time.UTC)
	out := summarizeSurvey(sv, []domain.SurveyResponse{
		{Respondent: domain.SurveyRespondentAdvisor, SubmittedAt: t0, Answers: []domain.SurveyAnswer{{QuestionID: "q1", Rating: 5}, {QuestionID: "q2", Text: "first"}, {QuestionID: "q3", Choice: "Yes"}}},
		{Respondent: domain.SurveyRespondentDelegate, SubmittedAt: t0.Add(time.Hour), Answers: []domain.SurveyAnswer{{QuestionID: "q1", Rating: 2}, {QuestionID: "q2", Text: "second"}}},
	})
	if out.AdvisorResponses != 1 || out.DelegateResponses != 1 {
		t.Fatalf("responses = %d advisor, %d delegate", out.AdvisorResponses, out.DelegateResponses)
	}
	rating, text, choice := out.Questions[0], out.Questions[1], out.Questions[2]
	if rating.AnswerCount != 2 || rating.RatingAverage != 3.5 || rating.RatingCounts[1] != 1 || rating.RatingCounts[4] != 1 {
		t.Errorf("rating = %+v", rating)
	}
	if len(text.Texts) != 2 || text.Texts[0] != "second" {
		t.Errorf("texts = %v, want newest first", text.Texts)
	}
	if choice.AnswerCount != 1 || choice.OptionCounts[0] != 1 || choice.OptionCounts[1] != 0 {
		t.Errorf("choice = %+v", choice)
	}
}

func TestNeutralizeFormulas(t *testing.T) {
	got := neutralizeFormulas([]string{"=HYPERLINK(\"x\")", "+1", "-2", "@cmd", "plain", "", "5"})
	want := []string{"'=HYPERLINK(\"x\")", "'+1", "'-2", "'@cmd", "plain", "", "5"}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("cell %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestCertificateFilenameSlug(t *testing.T) {
	for in, want := range map[string]string{
		"Evanston Township High School": "evanston-township-high-school",
		"  St. Mary's / Académie ":      "st-mary-s-acad-mie",
		"日本":                            "numun",
	} {
		if got := slug(in); got != want {
			t.Errorf("slug(%q) = %q, want %q", in, got, want)
		}
	}
}
