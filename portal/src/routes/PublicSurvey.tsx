// PublicSurvey — the anonymous delegate side of a feedback survey,
// reached from /s/<surveyId>?t=<token> without signing in. Nothing that
// identifies the delegate is sent.

import { createResource, createSignal, Show } from "solid-js";
import { useParams, useSearchParams } from "@solidjs/router";

import SurveyForm, { type SurveyAnswerInput } from "@/components/SurveyForm";
import { publicClient } from "@/lib/api";
import { connectMessage } from "@/lib/errors";

export default function PublicSurvey() {
  const params = useParams<{ surveyId: string }>();
  const [search] = useSearchParams<{ t: string }>();
  const token = () => (typeof search.t === "string" ? search.t : "");
  const [survey] = createResource(
    () => (token() ? { surveyId: params.surveyId, token: token() } : false),
    async (req) => (await publicClient.getPublicSurvey(req)).survey,
  );
  const [busy, setBusy] = createSignal(false);
  const [done, setDone] = createSignal(false);
  const [error, setError] = createSignal<string | null>(null);

  async function submit(answers: SurveyAnswerInput[]) {
    setBusy(true);
    setError(null);
    try {
      await publicClient.submitPublicSurveyResponse({
        surveyId: params.surveyId,
        token: token(),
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
    <main class="mx-auto max-w-2xl px-6 py-10">
      <Show
        when={!survey.error && survey()}
        fallback={
          <p class="text-sm text-nu-purple-700">
            {survey.loading
              ? "Loading…"
              : (connectMessage(survey.error) ??
                "This survey link isn't valid or the survey has closed.")}
          </p>
        }
      >
        {(s) => (
          <>
            <p class="text-xs font-semibold uppercase tracking-wide text-nu-purple-400">
              {s().conferenceName}
            </p>
            <h1 class="mt-1 text-2xl font-bold text-nu-purple">{s().title}</h1>
            <Show
              when={!done()}
              fallback={
                <p class="mt-6 rounded bg-green-50 p-3 text-sm text-green-900">
                  Thanks — your answers are in. You can close this page.
                </p>
              }
            >
              <Show when={s().intro}>
                <p class="mt-3 whitespace-pre-line text-sm text-nu-purple-700">
                  {s().intro}
                </p>
              </Show>
              <p class="mt-3 text-xs text-nu-purple-700">
                Your answers are anonymous: we don't record your name, email, or
                IP address with them.
              </p>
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
          </>
        )}
      </Show>
    </main>
  );
}
