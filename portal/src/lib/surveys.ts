import { SurveyAudience, SurveyStatus } from "@/gen/numun/v1/surveys_pb";

export const AUDIENCE_LABELS: Record<SurveyAudience, string> = {
  [SurveyAudience.UNSPECIFIED]: "—",
  [SurveyAudience.ADVISORS]: "Advisors",
  [SurveyAudience.DELEGATES]: "Delegates (anonymous link)",
  [SurveyAudience.BOTH]: "Advisors and delegates",
};

export const STATUS_LABELS: Record<SurveyStatus, string> = {
  [SurveyStatus.UNSPECIFIED]: "—",
  [SurveyStatus.DRAFT]: "Draft",
  [SurveyStatus.OPEN]: "Open",
  [SurveyStatus.CLOSED]: "Closed",
};

export const AUDIENCE_CHOICES = [
  SurveyAudience.BOTH,
  SurveyAudience.ADVISORS,
  SurveyAudience.DELEGATES,
] as const;
