package domain

import "time"

// SurveyAudience — who answers a survey (API.md §10.16).
type SurveyAudience string

const (
	SurveyAudienceAdvisors  SurveyAudience = "advisors"
	SurveyAudienceDelegates SurveyAudience = "delegates"
	SurveyAudienceBoth      SurveyAudience = "both"
)

// Includes reports whether the audience covers respondents of kind r.
func (a SurveyAudience) Includes(r SurveyRespondent) bool {
	switch r {
	case SurveyRespondentAdvisor:
		return a == SurveyAudienceAdvisors || a == SurveyAudienceBoth
	case SurveyRespondentDelegate:
		return a == SurveyAudienceDelegates || a == SurveyAudienceBoth
	}
	return false
}

// SurveyStatus — draft surveys are staff-only; only open ones take responses.
type SurveyStatus string

const (
	SurveyStatusDraft  SurveyStatus = "draft"
	SurveyStatusOpen   SurveyStatus = "open"
	SurveyStatusClosed SurveyStatus = "closed"
)

// SurveyQuestionKind — rating is 1–5; choice picks one of Options.
type SurveyQuestionKind string

const (
	SurveyQuestionRating SurveyQuestionKind = "rating"
	SurveyQuestionText   SurveyQuestionKind = "text"
	SurveyQuestionChoice SurveyQuestionKind = "choice"
)

type SurveyQuestion struct {
	ID       string             `json:"id"`
	Prompt   string             `json:"prompt"`
	Kind     SurveyQuestionKind `json:"kind"`
	Required bool               `json:"required,omitempty"`
	Options  []string           `json:"options,omitempty"`
}

// Survey — a feedback form for one conference. PublicToken gates the
// anonymous delegate link; ResponseCount is maintained with each response.
type Survey struct {
	ID            string
	ConferenceID  string
	Title         string
	Intro         string
	Audience      SurveyAudience
	Status        SurveyStatus
	Questions     []SurveyQuestion
	PublicToken   string
	ResponseCount int

	IsDeleted bool
	Version   int
	CreatedAt time.Time
	UpdatedAt time.Time
	CreatedBy string
	UpdatedBy string
}

// SurveyRespondent — advisors answer signed in; delegates anonymously.
type SurveyRespondent string

const (
	SurveyRespondentAdvisor  SurveyRespondent = "advisor"
	SurveyRespondentDelegate SurveyRespondent = "delegate"
)

type SurveyAnswer struct {
	QuestionID string `json:"questionId"`
	Rating     int    `json:"rating,omitempty"`
	Text       string `json:"text,omitempty"`
	Choice     string `json:"choice,omitempty"`
}

// SurveyResponse — append-only. UserID is set for advisors only; delegate
// responses carry nothing that identifies the respondent.
type SurveyResponse struct {
	ID           string
	SurveyID     string
	ConferenceID string
	Respondent   SurveyRespondent
	UserID       string
	Answers      []SurveyAnswer
	SubmittedAt  time.Time
}
