// SurveyQuestionsEditor — the staff-admin editor for a survey's questions.
// Ids are assigned by the API from each question's position.

import { For, Index, Show } from "solid-js";

import { SurveyQuestionKind } from "@/gen/numun/v1/surveys_pb";

export type EditableQuestion = {
  prompt: string;
  kind: SurveyQuestionKind;
  required: boolean;
  // Choice options, one per line.
  options: string;
};

export const blankQuestion = (): EditableQuestion => ({
  prompt: "",
  kind: SurveyQuestionKind.RATING,
  required: false,
  options: "",
});

const KINDS = [
  [SurveyQuestionKind.RATING, "Rating (1–5)"],
  [SurveyQuestionKind.TEXT, "Written answer"],
  [SurveyQuestionKind.CHOICE, "Multiple choice"],
] as const;

export function toWire(qs: EditableQuestion[]) {
  return qs.map((q) => ({
    prompt: q.prompt.trim(),
    kind: q.kind,
    required: q.required,
    options:
      q.kind === SurveyQuestionKind.CHOICE
        ? q.options
            .split("\n")
            .map((o) => o.trim())
            .filter(Boolean)
        : [],
  }));
}

export default function SurveyQuestionsEditor(props: {
  value: EditableQuestion[];
  onChange: (qs: EditableQuestion[]) => void;
  disabled?: boolean;
}) {
  const update = (i: number, patch: Partial<EditableQuestion>) =>
    props.onChange(
      props.value.map((q, j) => (j === i ? { ...q, ...patch } : q)),
    );
  const move = (i: number, by: number) => {
    const next = [...props.value];
    [next[i], next[i + by]] = [next[i + by], next[i]];
    props.onChange(next);
  };

  return (
    <div class="space-y-3">
      <Index each={props.value}>
        {(q, i) => (
          <fieldset
            disabled={props.disabled}
            class="space-y-2 rounded border border-nu-purple-200 bg-white p-3 text-sm"
          >
            <legend class="px-1 text-xs font-semibold text-nu-purple-700">
              Question {i + 1}
            </legend>
            <input
              required
              maxLength={300}
              placeholder="Question"
              aria-label={`Question ${i + 1}`}
              value={q().prompt}
              onInput={(e) => update(i, { prompt: e.currentTarget.value })}
              class="w-full rounded border border-nu-purple-300 px-2 py-1"
            />
            <div class="flex flex-wrap items-center gap-3">
              <select
                aria-label={`Question ${i + 1} type`}
                value={q().kind}
                onChange={(e) =>
                  update(i, {
                    kind: Number(e.currentTarget.value) as SurveyQuestionKind,
                  })
                }
                class="rounded border border-nu-purple-300 px-2 py-1"
              >
                <For each={KINDS}>
                  {([kind, label]) => <option value={kind}>{label}</option>}
                </For>
              </select>
              <label class="flex items-center gap-1">
                <input
                  type="checkbox"
                  checked={q().required}
                  onChange={(e) =>
                    update(i, { required: e.currentTarget.checked })
                  }
                />
                Required
              </label>
              <span class="ml-auto flex gap-1">
                <button
                  type="button"
                  disabled={i === 0}
                  onClick={() => move(i, -1)}
                  class="rounded border border-nu-purple-300 px-2 disabled:opacity-40"
                  aria-label={`Move question ${i + 1} up`}
                >
                  ↑
                </button>
                <button
                  type="button"
                  disabled={i === props.value.length - 1}
                  onClick={() => move(i, 1)}
                  class="rounded border border-nu-purple-300 px-2 disabled:opacity-40"
                  aria-label={`Move question ${i + 1} down`}
                >
                  ↓
                </button>
                <button
                  type="button"
                  disabled={props.value.length === 1}
                  onClick={() =>
                    props.onChange(props.value.filter((_, j) => j !== i))
                  }
                  class="rounded border border-red-300 px-2 text-red-800 disabled:opacity-40"
                >
                  Remove
                </button>
              </span>
            </div>
            <Show when={q().kind === SurveyQuestionKind.CHOICE}>
              <textarea
                rows={3}
                placeholder="One option per line (2–10)"
                aria-label={`Question ${i + 1} options`}
                value={q().options}
                onInput={(e) => update(i, { options: e.currentTarget.value })}
                class="w-full rounded border border-nu-purple-300 px-2 py-1"
              />
            </Show>
          </fieldset>
        )}
      </Index>
      <Show when={!props.disabled && props.value.length < 30}>
        <button
          type="button"
          onClick={() => props.onChange([...props.value, blankQuestion()])}
          class="rounded border border-nu-purple-300 px-3 py-1 text-sm text-nu-purple-700"
        >
          Add question
        </button>
      </Show>
    </div>
  );
}
