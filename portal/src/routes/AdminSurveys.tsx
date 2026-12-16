// AdminSurveys — staff-admins list feedback surveys and start new ones.
// A new survey starts as a draft; it's opened from its own page.

import {
  createEffect,
  createResource,
  createSignal,
  For,
  Show,
} from "solid-js";
import { useNavigate } from "@solidjs/router";

import PageHeader from "@/components/PageHeader";
import SurveyQuestionsEditor, {
  blankQuestion,
  toWire,
  type EditableQuestion,
} from "@/components/SurveyQuestionsEditor";
import { conferenceClient, surveyClient } from "@/lib/api";
import { connectMessage } from "@/lib/errors";
import { activeConferenceSignal, userSignal } from "@/lib/session";
import {
  AUDIENCE_CHOICES,
  AUDIENCE_LABELS,
  STATUS_LABELS,
} from "@/lib/surveys";
import { User_Role } from "@/gen/numun/v1/users_pb";
import { SurveyAudience, SurveyQuestionKind } from "@/gen/numun/v1/surveys_pb";

export default function AdminSurveys() {
  const [user] = userSignal;
  const [active] = activeConferenceSignal;
  const navigate = useNavigate();

  const [conferences] = createResource(
    async () => (await conferenceClient.listAllConferences({})).items,
  );
  const [surveys] = createResource(
    async () => (await surveyClient.listSurveys({})).items,
  );
  // Reading an errored resource throws; go through these instead.
  const conferenceList = () => (conferences.error ? [] : (conferences() ?? []));
  const surveyList = () => (surveys.error ? [] : (surveys() ?? []));
  const conferenceName = (id: string) =>
    conferenceList().find((c) => c.id === id)?.name ?? "";

  const [conferenceId, setConferenceId] = createSignal("");
  createEffect(() => {
    const list = conferenceList();
    if (!conferenceId() && list.length) {
      setConferenceId(active()?.conferenceId || list[0].id);
    }
  });
  const [title, setTitle] = createSignal("");
  const [intro, setIntro] = createSignal("");
  const [audience, setAudience] = createSignal(SurveyAudience.BOTH);
  const [questions, setQuestions] = createSignal<EditableQuestion[]>([
    {
      ...blankQuestion(),
      prompt: "How would you rate the conference overall?",
      required: true,
    },
    {
      ...blankQuestion(),
      prompt: "What should we do differently next year?",
      kind: SurveyQuestionKind.TEXT,
    },
  ]);
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal<string | null>(null);

  async function create(e: SubmitEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      const resp = await surveyClient.createSurvey({
        conferenceId: conferenceId(),
        title: title().trim(),
        intro: intro().trim(),
        audience: audience(),
        questions: toWire(questions()),
      });
      navigate(`/admin/surveys/${resp.survey!.id}`);
    } catch (err) {
      setError(connectMessage(err) ?? "Couldn't create the survey.");
    } finally {
      setBusy(false);
    }
  }

  return (
    <main class="mx-auto max-w-3xl px-6 py-8">
      <PageHeader title="Surveys" subtitle="Post-conference feedback" />
      <Show
        when={user()?.role === User_Role.STAFF_ADMIN}
        fallback={
          <p class="mt-6 rounded bg-amber-50 p-3 text-sm text-amber-900">
            Admin only.
          </p>
        }
      >
        <section class="mt-6">
          <Show when={surveys.error ?? conferences.error}>
            {(e) => (
              <p
                role="alert"
                class="mb-3 rounded bg-red-50 p-3 text-sm text-red-900"
              >
                {connectMessage(e()) ?? "Couldn't load surveys."}
              </p>
            )}
          </Show>
          <Show
            when={surveyList().length > 0}
            fallback={
              <p class="text-sm text-nu-purple-700">
                {surveys.loading ? "Loading…" : "No surveys yet."}
              </p>
            }
          >
            <ul class="divide-y divide-nu-purple-100 rounded border border-nu-purple-200 bg-white text-sm">
              <For each={surveyList()}>
                {(s) => (
                  <li>
                    <a
                      href={`/admin/surveys/${s.id}`}
                      class="flex items-center justify-between gap-4 p-3 hover:bg-nu-purple-50"
                    >
                      <span>
                        <span class="font-semibold text-nu-purple">
                          {s.title}
                        </span>
                        <span class="block text-xs text-nu-purple-700">
                          {conferenceName(s.conferenceId)} ·{" "}
                          {AUDIENCE_LABELS[s.audience]}
                        </span>
                      </span>
                      <span class="text-right text-xs text-nu-purple-700">
                        {STATUS_LABELS[s.status]}
                        <span class="block">
                          {s.responseCount} response
                          {s.responseCount === 1 ? "" : "s"}
                        </span>
                      </span>
                    </a>
                  </li>
                )}
              </For>
            </ul>
          </Show>
        </section>

        <form
          aria-label="New survey"
          onSubmit={create}
          class="mt-8 space-y-3 rounded border border-nu-purple-200 bg-nu-purple-50/40 p-4 text-sm"
        >
          <h2 class="text-base font-semibold text-nu-purple">New survey</h2>
          <label class="block">
            <span class="text-xs text-nu-purple-700">Conference</span>
            <select
              value={conferenceId()}
              onChange={(e) => setConferenceId(e.currentTarget.value)}
              class="block w-full rounded border border-nu-purple-300 px-2 py-1"
            >
              <For each={conferenceList()}>
                {(c) => <option value={c.id}>{c.name}</option>}
              </For>
            </select>
          </label>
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
            <span class="text-xs text-nu-purple-700">
              Introduction (optional)
            </span>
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
          <SurveyQuestionsEditor value={questions()} onChange={setQuestions} />
          <Show when={error()}>
            {(e) => (
              <p role="alert" class="rounded bg-red-50 p-3 text-red-900">
                {e()}
              </p>
            )}
          </Show>
          <div class="flex justify-end">
            <button
              type="submit"
              disabled={busy() || !conferenceId()}
              class="rounded bg-nu-purple px-3 py-1 text-white disabled:opacity-50"
            >
              {busy() ? "Creating…" : "Create draft"}
            </button>
          </div>
        </form>
      </Show>
    </main>
  );
}
