// AdminSurvey — one survey for staff-admins: edit it while it's a
// draft (questions lock once responses arrive), open or close it, share the
// delegate link, and read the results.

import {
  createEffect,
  createResource,
  createSignal,
  For,
  Show,
} from "solid-js";
import { useNavigate, useParams } from "@solidjs/router";

import PageHeader from "@/components/PageHeader";
import SurveyQuestionsEditor, {
  toWire,
  type EditableQuestion,
} from "@/components/SurveyQuestionsEditor";
import { exportUrls, surveyClient, surveyLink } from "@/lib/api";
import { connectMessage, conflictMessage, isConflict } from "@/lib/errors";
import {
  AUDIENCE_CHOICES,
  AUDIENCE_LABELS,
  STATUS_LABELS,
} from "@/lib/surveys";
import {
  SurveyAudience,
  SurveyQuestionKind,
  SurveyStatus,
  type Survey,
  type SurveyQuestionResult,
} from "@/gen/numun/v1/surveys_pb";

export default function AdminSurvey() {
  const params = useParams<{ surveyId: string }>();
  const navigate = useNavigate();
  const [results, { refetch }] = createResource(
    () => params.surveyId,
    (surveyId) => surveyClient.getSurveyResults({ surveyId }),
  );
  // Reading an errored resource throws; go through these instead.
  const res = () => (results.error ? undefined : results());
  const survey = () => res()?.survey;

  const [title, setTitle] = createSignal("");
  const [intro, setIntro] = createSignal("");
  const [audience, setAudience] = createSignal(SurveyAudience.BOTH);
  const [questions, setQuestions] = createSignal<EditableQuestion[]>([]);
  createEffect(() => {
    const s = survey();
    if (!s) return;
    setTitle(s.title);
    setIntro(s.intro);
    setAudience(s.audience);
    setQuestions(
      s.questions.map((q) => ({
        prompt: q.prompt,
        kind: q.kind,
        required: q.required,
        options: q.options.join("\n"),
      })),
    );
  });

  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal<string | null>(null);
  const [copied, setCopied] = createSignal(false);
  const locked = () => (survey()?.responseCount ?? 0) > 0;

  async function run(action: () => Promise<unknown>, after?: () => void) {
    setBusy(true);
    setError(null);
    try {
      await action();
      after?.();
    } catch (err) {
      setError(
        isConflict(err)
          ? conflictMessage("this survey")
          : (connectMessage(err) ?? "Something went wrong."),
      );
    } finally {
      setBusy(false);
      if (!after) await refetch();
    }
  }

  const save = (s: Survey) =>
    run(() =>
      surveyClient.updateSurvey({
        surveyId: s.id,
        title: title().trim(),
        intro: intro().trim(),
        audience: audience(),
        questionsSet: !locked(),
        questions: locked() ? [] : toWire(questions()),
        expectedVersion: s.version,
      }),
    );
  const setStatus = (s: Survey, status: SurveyStatus) =>
    run(() =>
      surveyClient.updateSurvey({
        surveyId: s.id,
        status,
        expectedVersion: s.version,
      }),
    );
  const remove = (s: Survey) => {
    if (
      !confirm(
        `Delete "${s.title}"? Its responses are kept but the survey disappears.`,
      )
    )
      return;
    return run(
      () =>
        surveyClient.deleteSurvey({
          surveyId: s.id,
          expectedVersion: s.version,
        }),
      () => navigate("/admin/surveys"),
    );
  };

  return (
    <main class="mx-auto max-w-3xl px-6 py-8">
      <PageHeader
        title={survey()?.title ?? "Survey"}
        subtitle={
          survey()
            ? `${STATUS_LABELS[survey()!.status]} · ${AUDIENCE_LABELS[survey()!.audience]}`
            : undefined
        }
      />
      <Show when={results.error}>
        <p role="alert" class="mt-6 rounded bg-red-50 p-3 text-sm text-red-900">
          {connectMessage(results.error) ?? "Couldn't load the survey."}
        </p>
      </Show>
      <Show when={error()}>
        {(e) => (
          <p
            role="alert"
            class="mt-6 rounded bg-red-50 p-3 text-sm text-red-900"
          >
            {e()}
          </p>
        )}
      </Show>

      <Show when={survey()}>
        {(s) => (
          <>
            <section class="mt-6 flex flex-wrap gap-2 text-sm">
              <Show when={s().status !== SurveyStatus.OPEN}>
                <button
                  type="button"
                  disabled={busy()}
                  onClick={() => setStatus(s(), SurveyStatus.OPEN)}
                  class="rounded bg-nu-purple px-3 py-1 text-white disabled:opacity-50"
                >
                  {s().status === SurveyStatus.CLOSED
                    ? "Reopen"
                    : "Open survey"}
                </button>
              </Show>
              <Show when={s().status === SurveyStatus.OPEN}>
                <button
                  type="button"
                  disabled={busy()}
                  onClick={() => setStatus(s(), SurveyStatus.CLOSED)}
                  class="rounded border border-nu-purple-300 px-3 py-1 text-nu-purple-700 disabled:opacity-50"
                >
                  Close survey
                </button>
              </Show>
              <a
                href={exportUrls.surveyResponsesCsv(s().id)}
                download=""
                class="rounded border border-nu-purple-300 px-3 py-1 text-nu-purple-700 hover:bg-nu-purple-50"
              >
                Export responses.csv
              </a>
              <button
                type="button"
                disabled={busy()}
                onClick={() => remove(s())}
                class="ml-auto rounded border border-red-300 px-3 py-1 text-red-800 disabled:opacity-50"
              >
                Delete
              </button>
            </section>

            <Show when={s().audience !== SurveyAudience.ADVISORS}>
              <section class="mt-4 rounded bg-nu-purple-50 p-3 text-sm">
                <p class="text-xs text-nu-purple-700">
                  Delegate link (anonymous; works while the survey is open).
                  Advisors also see it on their Surveys page.
                </p>
                <div class="mt-1 flex gap-2">
                  <input
                    readOnly
                    value={surveyLink(s().id, s().publicToken)}
                    aria-label="Delegate survey link"
                    class="w-full rounded border border-nu-purple-300 bg-white px-2 py-1 text-xs"
                  />
                  <button
                    type="button"
                    onClick={async () => {
                      await navigator.clipboard.writeText(
                        surveyLink(s().id, s().publicToken),
                      );
                      setCopied(true);
                    }}
                    class="rounded border border-nu-purple-300 px-2 py-1 text-xs text-nu-purple-700"
                  >
                    {copied() ? "Copied" : "Copy"}
                  </button>
                </div>
              </section>
            </Show>

            <section class="mt-8">
              <h2 class="text-base font-semibold text-nu-purple">
                Results · {res()!.advisorResponses} advisor
                {res()!.advisorResponses === 1 ? "" : "s"},{" "}
                {res()!.delegateResponses} delegate
                {res()!.delegateResponses === 1 ? "" : "s"}
              </h2>
              <div class="mt-2 space-y-3">
                <For each={s().questions}>
                  {(q, i) => (
                    <Result
                      index={i() + 1}
                      prompt={q.prompt}
                      kind={q.kind}
                      options={q.options}
                      result={res()!.questions.find(
                        (r) => r.questionId === q.id,
                      )}
                    />
                  )}
                </For>
              </div>
            </section>

            <form
              aria-label="Edit survey"
              onSubmit={(e) => {
                e.preventDefault();
                void save(s());
              }}
              class="mt-8 space-y-3 rounded border border-nu-purple-200 bg-nu-purple-50/40 p-4 text-sm"
            >
              <h2 class="text-base font-semibold text-nu-purple">Edit</h2>
              <label class="block">
                <span class="text-xs text-nu-purple-700">Title</span>
                <input
                  required
                  maxLength={200}
                  value={title()}
                  onInput={(e) => setTitle(e.currentTarget.value)}
                  class="w-full rounded border border-nu-purple-300 px-2 py-1"
                />
              </label>
              <label class="block">
                <span class="text-xs text-nu-purple-700">Introduction</span>
                <textarea
                  rows={3}
                  maxLength={2000}
                  value={intro()}
                  onInput={(e) => setIntro(e.currentTarget.value)}
                  class="w-full rounded border border-nu-purple-300 px-2 py-1"
                />
              </label>
              <label class="block">
                <span class="text-xs text-nu-purple-700">Who answers</span>
                <select
                  value={audience()}
                  onChange={(e) =>
                    setAudience(Number(e.currentTarget.value) as SurveyAudience)
                  }
                  class="block w-full rounded border border-nu-purple-300 px-2 py-1"
                >
                  <For each={AUDIENCE_CHOICES}>
                    {(a) => <option value={a}>{AUDIENCE_LABELS[a]}</option>}
                  </For>
                </select>
              </label>
              <Show when={locked()}>
                <p class="text-xs text-nu-purple-700">
                  Questions can't change now that people have answered.
                </p>
              </Show>
              <SurveyQuestionsEditor
                value={questions()}
                onChange={setQuestions}
                disabled={locked()}
              />
              <div class="flex justify-end">
                <button
                  type="submit"
                  disabled={busy()}
                  class="rounded bg-nu-purple px-3 py-1 text-white disabled:opacity-50"
                >
                  Save
                </button>
              </div>
            </form>
          </>
        )}
      </Show>
    </main>
  );
}

function Result(props: {
  index: number;
  prompt: string;
  kind: SurveyQuestionKind;
  options: string[];
  result?: SurveyQuestionResult;
}) {
  const r = () => props.result;
  const bar = (n: number, total: number) =>
    `${total ? Math.round((n / total) * 100) : 0}%`;
  return (
    <div class="rounded border border-nu-purple-200 bg-white p-3 text-sm">
      <p class="font-semibold text-nu-purple">
        {props.index}. {props.prompt}
        <span class="ml-2 text-xs font-normal text-nu-purple-700">
          {r()?.answerCount ?? 0} answer{r()?.answerCount === 1 ? "" : "s"}
        </span>
      </p>
      <Show when={props.kind === SurveyQuestionKind.RATING && r()}>
        <p class="mt-1 text-nu-purple-700">
          Average {(r()!.ratingAverage || 0).toFixed(1)} / 5
        </p>
        <For each={r()!.ratingCounts}>
          {(n, i) => (
            <div class="mt-1 flex items-center gap-2 text-xs">
              <span class="w-4">{i() + 1}</span>
              <span
                class="h-2 rounded bg-nu-purple"
                style={{ width: bar(n, r()!.answerCount) }}
              />
              <span>{n}</span>
            </div>
          )}
        </For>
      </Show>
      <Show when={props.kind === SurveyQuestionKind.CHOICE && r()}>
        <For each={props.options}>
          {(o, i) => (
            <div class="mt-1 flex items-center gap-2 text-xs">
              <span class="w-40 truncate">{o}</span>
              <span
                class="h-2 rounded bg-nu-purple"
                style={{
                  width: bar(r()!.optionCounts[i()] ?? 0, r()!.answerCount),
                }}
              />
              <span>{r()!.optionCounts[i()] ?? 0}</span>
            </div>
          )}
        </For>
      </Show>
      <Show
        when={
          props.kind === SurveyQuestionKind.TEXT && (r()?.texts.length ?? 0) > 0
        }
      >
        <ul class="mt-2 max-h-64 space-y-2 overflow-y-auto">
          <For each={r()!.texts}>
            {(t) => (
              <li class="whitespace-pre-line rounded bg-nu-purple-50 p-2">
                {t}
              </li>
            )}
          </For>
        </ul>
      </Show>
    </div>
  );
}
