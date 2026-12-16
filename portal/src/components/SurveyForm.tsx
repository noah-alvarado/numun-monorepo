// SurveyForm renders a feedback survey's questions and hands the answers to
// onSubmit. Shared by advisors (routes/SurveyRespond.tsx) and the anonymous
// delegate link (routes/PublicSurvey.tsx); the API re-validates everything.

import { createSignal, For, Match, Show, Switch } from "solid-js";

import {
  SurveyQuestionKind,
  type SurveyQuestion,
} from "@/gen/numun/v1/surveys_pb";

export type SurveyAnswerInput = {
  questionId: string;
  rating?: number;
  text?: string;
  choice?: string;
};

export default function SurveyForm(props: {
  questions: SurveyQuestion[];
  busy: boolean;
  onSubmit: (answers: SurveyAnswerInput[]) => void;
}) {
  const [answers, setAnswers] = createSignal<Record<string, SurveyAnswerInput>>(
    {},
  );
  const [missing, setMissing] = createSignal<string[]>([]);

  const set = (id: string, patch: Partial<SurveyAnswerInput>) =>
    setAnswers({
      ...answers(),
      [id]: { ...answers()[id], questionId: id, ...patch },
    });

  const answered = (q: SurveyQuestion) => {
    const a = answers()[q.id];
    return !!a && (!!a.rating || !!a.text?.trim() || !!a.choice);
  };

  function submit(e: SubmitEvent) {
    e.preventDefault();
    const gaps = props.questions.filter((q) => q.required && !answered(q));
    setMissing(gaps.map((q) => q.id));
    if (gaps.length > 0) return;
    props.onSubmit(
      props.questions.filter(answered).map((q) => answers()[q.id]),
    );
  }

  return (
    <form onSubmit={submit} class="space-y-5" novalidate>
      <For each={props.questions}>
        {(q, i) => (
          <fieldset class="rounded border border-nu-purple-200 bg-white p-4 text-sm">
            <legend class="px-1 font-semibold text-nu-purple">
              {i() + 1}. {q.prompt}
              <Show when={q.required}>
                <span class="text-red-700" aria-label="required">
                  {" "}
                  *
                </span>
              </Show>
            </legend>
            <Switch>
              <Match when={q.kind === SurveyQuestionKind.RATING}>
                <div class="mt-2 flex items-center gap-3">
                  <span class="text-xs text-nu-purple-700">Poor</span>
                  <For each={[1, 2, 3, 4, 5]}>
                    {(n) => (
                      <label class="flex flex-col items-center text-xs">
                        <input
                          type="radio"
                          name={q.id}
                          checked={answers()[q.id]?.rating === n}
                          onChange={() => set(q.id, { rating: n })}
                        />
                        {n}
                      </label>
                    )}
                  </For>
                  <span class="text-xs text-nu-purple-700">Excellent</span>
                </div>
              </Match>
              <Match when={q.kind === SurveyQuestionKind.CHOICE}>
                <div class="mt-2 space-y-1">
                  <For each={q.options}>
                    {(o) => (
                      <label class="flex items-center gap-2">
                        <input
                          type="radio"
                          name={q.id}
                          checked={answers()[q.id]?.choice === o}
                          onChange={() => set(q.id, { choice: o })}
                        />
                        {o}
                      </label>
                    )}
                  </For>
                </div>
              </Match>
              <Match when={q.kind === SurveyQuestionKind.TEXT}>
                <textarea
                  rows={4}
                  maxLength={2000}
                  aria-label={q.prompt}
                  value={answers()[q.id]?.text ?? ""}
                  onInput={(e) => set(q.id, { text: e.currentTarget.value })}
                  class="mt-2 w-full rounded border border-nu-purple-300 px-2 py-1"
                />
              </Match>
            </Switch>
            <Show when={missing().includes(q.id) && !answered(q)}>
              <p class="mt-2 text-xs text-red-700">
                Please answer this question.
              </p>
            </Show>
          </fieldset>
        )}
      </For>
      <button
        type="submit"
        disabled={props.busy}
        class="rounded bg-nu-purple px-4 py-2 text-sm text-white disabled:opacity-50"
      >
        {props.busy ? "Sending…" : "Submit"}
      </button>
    </form>
  );
}
