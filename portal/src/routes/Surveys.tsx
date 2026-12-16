// Surveys — the open feedback surveys addressed to this advisor. When
// delegates are asked too, the advisor gets the anonymous link to pass on.

import { createResource, createSignal, For, Show } from "solid-js";
import { useNavigate } from "@solidjs/router";

import PageHeader from "@/components/PageHeader";
import { surveyClient, surveyLink } from "@/lib/api";
import { connectMessage } from "@/lib/errors";

export default function Surveys() {
  const navigate = useNavigate();
  const [surveys] = createResource(
    async () => (await surveyClient.listSurveys({})).items,
  );
  // Reading an errored resource throws; go through this instead.
  const list = () => (surveys.error ? [] : (surveys() ?? []));
  const [copied, setCopied] = createSignal<string | null>(null);

  async function copy(id: string, link: string) {
    await navigator.clipboard.writeText(link);
    setCopied(id);
  }

  return (
    <main class="mx-auto max-w-3xl px-6 py-8">
      <PageHeader title="Surveys" />
      <Show when={surveys.error}>
        <p role="alert" class="mt-6 rounded bg-red-50 p-3 text-sm text-red-900">
          {connectMessage(surveys.error) ?? "Couldn't load surveys."}
        </p>
      </Show>
      <Show
        when={list().length > 0}
        fallback={
          <p class="mt-6 text-sm text-nu-purple-700">
            {surveys.loading ? "Loading…" : "No surveys are open right now."}
          </p>
        }
      >
        <ul class="mt-6 space-y-3">
          <For each={list()}>
            {(s) => (
              <li class="rounded border border-nu-purple-200 bg-white p-4 text-sm">
                <div class="flex items-center justify-between gap-4">
                  <span class="font-semibold text-nu-purple">{s.title}</span>
                  <Show
                    when={!s.answered}
                    fallback={
                      <span class="text-green-800">Answered — thank you</span>
                    }
                  >
                    <button
                      type="button"
                      onClick={() => navigate(`/surveys/${s.id}`)}
                      class="rounded bg-nu-purple px-3 py-1 text-white"
                    >
                      Answer
                    </button>
                  </Show>
                </div>
                <Show when={s.intro}>
                  <p class="mt-1 whitespace-pre-line text-nu-purple-700">
                    {s.intro}
                  </p>
                </Show>
                <Show when={s.publicToken}>
                  <div class="mt-3 rounded bg-nu-purple-50 p-3">
                    <p class="text-xs text-nu-purple-700">
                      Delegates answer anonymously. Share this link with yours:
                    </p>
                    <div class="mt-1 flex gap-2">
                      <input
                        readOnly
                        value={surveyLink(s.id, s.publicToken)}
                        aria-label="Delegate survey link"
                        class="w-full rounded border border-nu-purple-300 bg-white px-2 py-1 text-xs"
                      />
                      <button
                        type="button"
                        onClick={() =>
                          copy(s.id, surveyLink(s.id, s.publicToken))
                        }
                        class="rounded border border-nu-purple-300 px-2 py-1 text-xs text-nu-purple-700"
                      >
                        {copied() === s.id ? "Copied" : "Copy"}
                      </button>
                    </div>
                  </div>
                </Show>
              </li>
            )}
          </For>
        </ul>
      </Show>
    </main>
  );
}
