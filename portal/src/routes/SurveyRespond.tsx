// SurveyRespond — an advisor answers one survey. Advisors answer once;
// the API refuses a second response.

import { createResource, createSignal, Show } from "solid-js";
import { useNavigate, useParams } from "@solidjs/router";

import PageHeader from "@/components/PageHeader";
import SurveyForm, { type SurveyAnswerInput } from "@/components/SurveyForm";
import { surveyClient } from "@/lib/api";
import { connectMessage } from "@/lib/errors";

export default function SurveyRespond() {
  const params = useParams<{ surveyId: string }>();
  const navigate = useNavigate();
  const [survey] = createResource(
    () => params.surveyId,
    async (surveyId) => (await surveyClient.getSurvey({ surveyId })).survey,
  );
  const [busy, setBusy] = createSignal(false);
  const [done, setDone] = createSignal(false);
  const [error, setError] = createSignal<string | null>(null);

  async function submit(answers: SurveyAnswerInput[]) {
    setBusy(true);
    setError(null);
    try {
      await surveyClient.submitSurveyResponse({
        surveyId: params.surveyId,
        answers,
      });
      setDone(true);
    } catch (err) {
      setError(connectMessage(err) ?? "Couldn't send your answers.");
    } finally {
      setBusy(false);
    }
  }

  return (
    <main class="mx-auto max-w-2xl px-6 py-8">
      <PageHeader
        title={(survey.error ? undefined : survey()?.title) ?? "Survey"}
      />
      <Show when={survey.error}>
        <p role="alert" class="mt-6 rounded bg-red-50 p-3 text-sm text-red-900">
          {connectMessage(survey.error) ?? "Couldn't load the survey."}
        </p>
      </Show>
      <Show when={!survey.error && survey()}>
        {(s) => (
          <Show
            when={!done() && !s().answered}
            fallback={
              <div class="mt-6 space-y-3 text-sm">
                <p class="rounded bg-green-50 p-3 text-green-900">
                  Thanks — your answers are in.
                </p>
                <button
                  type="button"
                  onClick={() => navigate("/surveys")}
                  class="rounded border border-nu-purple-300 px-3 py-1 text-nu-purple-700"
                >
                  Back to surveys
                </button>
              </div>
            }
          >
            <Show when={s().intro}>
              <p class="mt-4 whitespace-pre-line text-sm text-nu-purple-700">
                {s().intro}
              </p>
            </Show>
            <Show when={error()}>
              {(e) => (
                <p
                  role="alert"
                  class="mt-4 rounded bg-red-50 p-3 text-sm text-red-900"
                >
                  {e()}
                </p>
              )}
            </Show>
            <div class="mt-6">
              <SurveyForm
                questions={s().questions}
                busy={busy()}
                onSubmit={submit}
              />
            </div>
          </Show>
        )}
      </Show>
    </main>
  );
}
