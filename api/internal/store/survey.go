package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/google/uuid"

	"github.com/numun/numun/api/internal/domain"
)

// ErrSurveyNotTakingResponses is returned by PutSurveyResponse when the survey
// isn't open (or was deleted, or hit MaxSurveyResponses) at write time.
var ErrSurveyNotTakingResponses = errors.New("store: survey is not taking responses")

// ErrSurveyHasResponses is returned by UpdateSurvey when a questions change
// races a first response.
var ErrSurveyHasResponses = errors.New("store: survey has responses")

// MaxSurveyResponses caps one survey's responses, bounding what an abused
// anonymous delegate link can write.
const MaxSurveyResponses = 5000

// surveyItem: PK = CONF#<conferenceId>, SK = SURVEY#<id> (DATA_MODEL.md §2.21).
type surveyItem struct {
	PK     string `dynamodbav:"PK"`
	SK     string `dynamodbav:"SK"`
	Entity string `dynamodbav:"entity"`
	ID     string `dynamodbav:"id,omitempty"`

	ConferenceID  string `dynamodbav:"conferenceId"`
	Title         string `dynamodbav:"title"`
	Intro         string `dynamodbav:"intro,omitempty"`
	Audience      string `dynamodbav:"audience"`
	Status        string `dynamodbav:"status"`
	QuestionsRaw  string `dynamodbav:"questions"`
	PublicToken   string `dynamodbav:"publicToken"`
	ResponseCount int    `dynamodbav:"responseCount"`

	IsDeleted bool   `dynamodbav:"isDeleted"`
	Version   int    `dynamodbav:"version"`
	CreatedAt string `dynamodbav:"createdAt"`
	UpdatedAt string `dynamodbav:"updatedAt"`
	CreatedBy string `dynamodbav:"createdBy,omitempty"`
	UpdatedBy string `dynamodbav:"updatedBy,omitempty"`
}

// surveyResponseItem: PK = SURVEY#<surveyId>, SK = RESPONSE#ADVISOR#<userId>
// (one per advisor) or RESPONSE#DELEGATE#<uuidv7>. No id attribute, so
// responses stay out of GSI3.
type surveyResponseItem struct {
	PK     string `dynamodbav:"PK"`
	SK     string `dynamodbav:"SK"`
	Entity string `dynamodbav:"entity"`

	SurveyID     string `dynamodbav:"surveyId"`
	ConferenceID string `dynamodbav:"conferenceId"`
	Respondent   string `dynamodbav:"respondent"`
	UserID       string `dynamodbav:"userId,omitempty"`
	AnswersRaw   string `dynamodbav:"answers"`
	SubmittedAt  string `dynamodbav:"submittedAt"`
}

func surveyPK(conferenceID string) string { return "CONF#" + conferenceID }
func surveySK(id string) string           { return "SURVEY#" + id }
func surveyResponsePK(surveyID string) string {
	return "SURVEY#" + surveyID
}

func surveyResponseSK(r domain.SurveyResponse) string {
	if r.Respondent == domain.SurveyRespondentAdvisor {
		return "RESPONSE#ADVISOR#" + r.UserID
	}
	return "RESPONSE#DELEGATE#" + r.ID
}

func surveyToItem(s domain.Survey) (surveyItem, error) {
	qs, err := json.Marshal(s.Questions)
	if err != nil {
		return surveyItem{}, fmt.Errorf("marshal survey questions: %w", err)
	}
	return surveyItem{
		PK:            surveyPK(s.ConferenceID),
		SK:            surveySK(s.ID),
		Entity:        "Survey",
		ID:            s.ID,
		ConferenceID:  s.ConferenceID,
		Title:         s.Title,
		Intro:         s.Intro,
		Audience:      string(s.Audience),
		Status:        string(s.Status),
		QuestionsRaw:  string(qs),
		PublicToken:   s.PublicToken,
		ResponseCount: s.ResponseCount,
		IsDeleted:     s.IsDeleted,
		Version:       s.Version,
		CreatedAt:     s.CreatedAt.Format(time.RFC3339Nano),
		UpdatedAt:     s.UpdatedAt.Format(time.RFC3339Nano),
		CreatedBy:     s.CreatedBy,
		UpdatedBy:     s.UpdatedBy,
	}, nil
}

func surveyFromItem(it surveyItem) (domain.Survey, error) {
	s := domain.Survey{
		ID:            it.ID,
		ConferenceID:  it.ConferenceID,
		Title:         it.Title,
		Intro:         it.Intro,
		Audience:      domain.SurveyAudience(it.Audience),
		Status:        domain.SurveyStatus(it.Status),
		PublicToken:   it.PublicToken,
		ResponseCount: it.ResponseCount,
		IsDeleted:     it.IsDeleted,
		Version:       it.Version,
		CreatedBy:     it.CreatedBy,
		UpdatedBy:     it.UpdatedBy,
	}
	if it.QuestionsRaw != "" {
		if err := json.Unmarshal([]byte(it.QuestionsRaw), &s.Questions); err != nil {
			return domain.Survey{}, fmt.Errorf("unmarshal survey questions: %w", err)
		}
	}
	if t, err := time.Parse(time.RFC3339Nano, it.CreatedAt); err == nil {
		s.CreatedAt = t
	}
	if t, err := time.Parse(time.RFC3339Nano, it.UpdatedAt); err == nil {
		s.UpdatedAt = t
	}
	return s, nil
}

func unmarshalSurvey(item map[string]ddbtypes.AttributeValue) (domain.Survey, error) {
	var it surveyItem
	if err := attributevalue.UnmarshalMap(item, &it); err != nil {
		return domain.Survey{}, fmt.Errorf("unmarshal survey: %w", err)
	}
	return surveyFromItem(it)
}

// CreateSurvey inserts a survey at version 1 with a fresh id and public token.
func (c *Client) CreateSurvey(ctx context.Context, s domain.Survey) (domain.Survey, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return domain.Survey{}, fmt.Errorf("uuid v7: %w", err)
	}
	token := make([]byte, 16)
	if _, err := rand.Read(token); err != nil {
		return domain.Survey{}, fmt.Errorf("survey token: %w", err)
	}
	now := time.Now().UTC()
	s.ID = id.String()
	s.PublicToken = hex.EncodeToString(token)
	s.ResponseCount = 0
	s.Version = 1
	s.CreatedAt, s.UpdatedAt = now, now
	s.UpdatedBy = s.CreatedBy
	it, err := surveyToItem(s)
	if err != nil {
		return domain.Survey{}, err
	}
	av, err := attributevalue.MarshalMap(it)
	if err != nil {
		return domain.Survey{}, fmt.Errorf("marshal survey: %w", err)
	}
	if _, err := c.DDB.PutItem(ctx, &dynamodb.PutItemInput{
		TableName:           aws.String(c.Table),
		Item:                av,
		ConditionExpression: aws.String("attribute_not_exists(PK)"),
	}); err != nil {
		return domain.Survey{}, fmt.Errorf("put survey: %w", err)
	}
	return s, nil
}

// FindSurveyByID resolves a survey from its id alone (GSI3).
func (c *Client) FindSurveyByID(ctx context.Context, id string) (domain.Survey, error) {
	item, err := c.getLiveByEntityID(ctx, "Survey", id)
	if err != nil {
		return domain.Survey{}, err
	}
	return unmarshalSurvey(item)
}

// ListSurveysByConference returns a conference's live surveys, oldest first.
func (c *Client) ListSurveysByConference(ctx context.Context, conferenceID string) ([]domain.Survey, error) {
	in := &dynamodb.QueryInput{
		TableName:              aws.String(c.Table),
		KeyConditionExpression: aws.String("PK = :pk AND begins_with(SK, :sk)"),
		ExpressionAttributeValues: map[string]ddbtypes.AttributeValue{
			":pk": &ddbtypes.AttributeValueMemberS{Value: surveyPK(conferenceID)},
			":sk": &ddbtypes.AttributeValueMemberS{Value: "SURVEY#"},
		},
	}
	var out []domain.Survey
	for {
		page, err := c.DDB.Query(ctx, in)
		if err != nil {
			return nil, fmt.Errorf("query surveys: %w", err)
		}
		for _, item := range page.Items {
			if isDeletedItem(item) {
				continue
			}
			s, err := unmarshalSurvey(item)
			if err != nil {
				return nil, err
			}
			out = append(out, s)
		}
		if len(page.LastEvaluatedKey) == 0 {
			return out, nil
		}
		in.ExclusiveStartKey = page.LastEvaluatedKey
	}
}

// ListAllSurveys returns every live survey across conferences, newest first.
func (c *Client) ListAllSurveys(ctx context.Context) ([]domain.Survey, error) {
	items, err := c.listLiveByEntity(ctx, "Survey", true)
	if err != nil {
		return nil, err
	}
	out := make([]domain.Survey, 0, len(items))
	for _, item := range items {
		s, err := unmarshalSurvey(item)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

// UpdateSurveyPatch carries the fields to change; nil means unchanged.
type UpdateSurveyPatch struct {
	Title     *string
	Intro     *string
	Audience  *domain.SurveyAudience
	Status    *domain.SurveyStatus
	Questions *[]domain.SurveyQuestion
	UpdatedBy string
}

// UpdateSurvey applies a patch with optimistic locking. Replacing questions,
// or moving back to draft, also requires that no responses exist yet.
func (c *Client) UpdateSurvey(ctx context.Context, s domain.Survey, expectedVersion int, p UpdateSurveyPatch) (domain.Survey, error) {
	now := time.Now().UTC()
	upd := "SET #v = :nv, updatedAt = :now, updatedBy = :ub"
	cond := "attribute_exists(PK) AND #v = :ev AND isDeleted = :false"
	names := map[string]string{"#v": "version"}
	vals := map[string]ddbtypes.AttributeValue{
		":ev":    &ddbtypes.AttributeValueMemberN{Value: strconv.Itoa(expectedVersion)},
		":nv":    &ddbtypes.AttributeValueMemberN{Value: strconv.Itoa(expectedVersion + 1)},
		":now":   &ddbtypes.AttributeValueMemberS{Value: now.Format(time.RFC3339Nano)},
		":ub":    &ddbtypes.AttributeValueMemberS{Value: p.UpdatedBy},
		":false": &ddbtypes.AttributeValueMemberBOOL{Value: false},
	}
	needsNoResponses := false
	if p.Title != nil {
		upd += ", title = :title"
		vals[":title"] = &ddbtypes.AttributeValueMemberS{Value: *p.Title}
	}
	if p.Intro != nil {
		upd += ", intro = :intro"
		vals[":intro"] = &ddbtypes.AttributeValueMemberS{Value: *p.Intro}
	}
	if p.Audience != nil {
		upd += ", audience = :audience"
		vals[":audience"] = &ddbtypes.AttributeValueMemberS{Value: string(*p.Audience)}
	}
	if p.Status != nil {
		upd += ", #s = :status"
		names["#s"] = "status"
		vals[":status"] = &ddbtypes.AttributeValueMemberS{Value: string(*p.Status)}
		needsNoResponses = needsNoResponses || *p.Status == domain.SurveyStatusDraft
	}
	if p.Questions != nil {
		raw, err := json.Marshal(*p.Questions)
		if err != nil {
			return domain.Survey{}, fmt.Errorf("marshal survey questions: %w", err)
		}
		upd += ", questions = :questions"
		vals[":questions"] = &ddbtypes.AttributeValueMemberS{Value: string(raw)}
		needsNoResponses = true
	}
	if needsNoResponses {
		cond += " AND responseCount = :zero"
		vals[":zero"] = &ddbtypes.AttributeValueMemberN{Value: "0"}
	}
	out, err := c.DDB.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(c.Table),
		Key: map[string]ddbtypes.AttributeValue{
			"PK": &ddbtypes.AttributeValueMemberS{Value: surveyPK(s.ConferenceID)},
			"SK": &ddbtypes.AttributeValueMemberS{Value: surveySK(s.ID)},
		},
		UpdateExpression:          aws.String(upd),
		ConditionExpression:       aws.String(cond),
		ExpressionAttributeNames:  names,
		ExpressionAttributeValues: vals,
		ReturnValues:              ddbtypes.ReturnValueAllNew,
	})
	if err != nil {
		var ccf *ddbtypes.ConditionalCheckFailedException
		if errors.As(err, &ccf) {
			current, gerr := c.FindSurveyByID(ctx, s.ID)
			switch {
			case errors.Is(gerr, ErrNotFound):
				return domain.Survey{}, ErrNotFound
			case gerr == nil && current.Version == expectedVersion && needsNoResponses && current.ResponseCount > 0:
				return domain.Survey{}, ErrSurveyHasResponses
			}
			return domain.Survey{}, ErrVersionMismatch
		}
		return domain.Survey{}, fmt.Errorf("update survey: %w", err)
	}
	return unmarshalSurvey(out.Attributes)
}

// SoftDeleteSurvey hides a survey; its responses stay for the record.
func (c *Client) SoftDeleteSurvey(ctx context.Context, s domain.Survey, expectedVersion int, actorUserID string) error {
	_, err := c.DDB.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(c.Table),
		Key: map[string]ddbtypes.AttributeValue{
			"PK": &ddbtypes.AttributeValueMemberS{Value: surveyPK(s.ConferenceID)},
			"SK": &ddbtypes.AttributeValueMemberS{Value: surveySK(s.ID)},
		},
		UpdateExpression:         aws.String("SET isDeleted = :true, #v = :nv, updatedAt = :now, updatedBy = :ub"),
		ConditionExpression:      aws.String("attribute_exists(PK) AND #v = :ev AND isDeleted = :false"),
		ExpressionAttributeNames: map[string]string{"#v": "version"},
		ExpressionAttributeValues: map[string]ddbtypes.AttributeValue{
			":true":  &ddbtypes.AttributeValueMemberBOOL{Value: true},
			":false": &ddbtypes.AttributeValueMemberBOOL{Value: false},
			":ev":    &ddbtypes.AttributeValueMemberN{Value: strconv.Itoa(expectedVersion)},
			":nv":    &ddbtypes.AttributeValueMemberN{Value: strconv.Itoa(expectedVersion + 1)},
			":now":   &ddbtypes.AttributeValueMemberS{Value: time.Now().UTC().Format(time.RFC3339Nano)},
			":ub":    &ddbtypes.AttributeValueMemberS{Value: actorUserID},
		},
	})
	if err != nil {
		var ccf *ddbtypes.ConditionalCheckFailedException
		if errors.As(err, &ccf) {
			return ErrVersionMismatch
		}
		return fmt.Errorf("soft-delete survey: %w", err)
	}
	return nil
}

// PutSurveyResponse records a response and bumps the survey's count in one
// transaction, which also re-checks that the survey is open and under
// MaxSurveyResponses. A second response from the same advisor returns
// ErrAlreadyExists.
func (c *Client) PutSurveyResponse(ctx context.Context, s domain.Survey, r domain.SurveyResponse) error {
	if r.ID == "" {
		id, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("uuid v7: %w", err)
		}
		r.ID = id.String()
	}
	answers, err := json.Marshal(r.Answers)
	if err != nil {
		return fmt.Errorf("marshal survey answers: %w", err)
	}
	if r.SubmittedAt.IsZero() {
		r.SubmittedAt = time.Now().UTC()
	}
	av, err := attributevalue.MarshalMap(surveyResponseItem{
		PK:           surveyResponsePK(s.ID),
		SK:           surveyResponseSK(r),
		Entity:       "SurveyResponse",
		SurveyID:     s.ID,
		ConferenceID: s.ConferenceID,
		Respondent:   string(r.Respondent),
		UserID:       r.UserID,
		AnswersRaw:   string(answers),
		SubmittedAt:  r.SubmittedAt.Format(time.RFC3339Nano),
	})
	if err != nil {
		return fmt.Errorf("marshal survey response: %w", err)
	}
	_, err = c.DDB.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{
		TransactItems: []ddbtypes.TransactWriteItem{
			{Update: &ddbtypes.Update{
				TableName: aws.String(c.Table),
				Key: map[string]ddbtypes.AttributeValue{
					"PK": &ddbtypes.AttributeValueMemberS{Value: surveyPK(s.ConferenceID)},
					"SK": &ddbtypes.AttributeValueMemberS{Value: surveySK(s.ID)},
				},
				UpdateExpression:         aws.String("SET responseCount = responseCount + :one"),
				ConditionExpression:      aws.String("attribute_exists(PK) AND #s = :open AND isDeleted = :false AND responseCount < :max"),
				ExpressionAttributeNames: map[string]string{"#s": "status"},
				ExpressionAttributeValues: map[string]ddbtypes.AttributeValue{
					":one":   &ddbtypes.AttributeValueMemberN{Value: "1"},
					":open":  &ddbtypes.AttributeValueMemberS{Value: string(domain.SurveyStatusOpen)},
					":false": &ddbtypes.AttributeValueMemberBOOL{Value: false},
					":max":   &ddbtypes.AttributeValueMemberN{Value: strconv.Itoa(MaxSurveyResponses)},
				},
			}},
			{Put: &ddbtypes.Put{
				TableName:           aws.String(c.Table),
				Item:                av,
				ConditionExpression: aws.String("attribute_not_exists(PK)"),
			}},
		},
	})
	if err != nil {
		var txn *ddbtypes.TransactionCanceledException
		if errors.As(err, &txn) && len(txn.CancellationReasons) == 2 {
			if code := txn.CancellationReasons[0].Code; code != nil && *code == "ConditionalCheckFailed" {
				return ErrSurveyNotTakingResponses
			}
			if code := txn.CancellationReasons[1].Code; code != nil && *code == "ConditionalCheckFailed" {
				return ErrAlreadyExists
			}
		}
		return fmt.Errorf("put survey response: %w", err)
	}
	return nil
}

// HasAdvisorResponded reports whether userID has answered the survey.
func (c *Client) HasAdvisorResponded(ctx context.Context, surveyID, userID string) (bool, error) {
	out, err := c.DDB.GetItem(ctx, &dynamodb.GetItemInput{
		TableName: aws.String(c.Table),
		Key: map[string]ddbtypes.AttributeValue{
			"PK": &ddbtypes.AttributeValueMemberS{Value: surveyResponsePK(surveyID)},
			"SK": &ddbtypes.AttributeValueMemberS{Value: surveyResponseSK(domain.SurveyResponse{Respondent: domain.SurveyRespondentAdvisor, UserID: userID})},
		},
		ProjectionExpression: aws.String("PK"),
	})
	if err != nil {
		return false, fmt.Errorf("get survey response: %w", err)
	}
	return out.Item != nil, nil
}

// ListSurveyResponses returns every response to a survey, oldest first.
func (c *Client) ListSurveyResponses(ctx context.Context, surveyID string) ([]domain.SurveyResponse, error) {
	in := &dynamodb.QueryInput{
		TableName:              aws.String(c.Table),
		KeyConditionExpression: aws.String("PK = :pk AND begins_with(SK, :sk)"),
		ExpressionAttributeValues: map[string]ddbtypes.AttributeValue{
			":pk": &ddbtypes.AttributeValueMemberS{Value: surveyResponsePK(surveyID)},
			":sk": &ddbtypes.AttributeValueMemberS{Value: "RESPONSE#"},
		},
	}
	var out []domain.SurveyResponse
	for {
		page, err := c.DDB.Query(ctx, in)
		if err != nil {
			return nil, fmt.Errorf("query survey responses: %w", err)
		}
		for _, item := range page.Items {
			var it surveyResponseItem
			if err := attributevalue.UnmarshalMap(item, &it); err != nil {
				return nil, fmt.Errorf("unmarshal survey response: %w", err)
			}
			r := domain.SurveyResponse{
				SurveyID:     it.SurveyID,
				ConferenceID: it.ConferenceID,
				Respondent:   domain.SurveyRespondent(it.Respondent),
				UserID:       it.UserID,
			}
			if err := json.Unmarshal([]byte(it.AnswersRaw), &r.Answers); err != nil {
				return nil, fmt.Errorf("unmarshal survey answers: %w", err)
			}
			if t, err := time.Parse(time.RFC3339Nano, it.SubmittedAt); err == nil {
				r.SubmittedAt = t
			}
			out = append(out, r)
		}
		if len(page.LastEvaluatedKey) == 0 {
			break
		}
		in.ExclusiveStartKey = page.LastEvaluatedKey
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].SubmittedAt.Before(out[j].SubmittedAt) })
	return out, nil
}
