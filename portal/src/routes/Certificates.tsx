// Certificates — participation and award certificates as PDFs. The API
// decides what each caller may print: advisors their own delegation once the
// conference has started, staffers the delegations they oversee, admins
// everything, including a whole committee's set.

import {
  createEffect,
  createResource,
  createSignal,
  For,
  Show,
} from "solid-js";
import { timestampDate } from "@bufbuild/protobuf/wkt";

import PageHeader from "@/components/PageHeader";
import {
  certificateUrls,
  committeeClient,
  conferenceClient,
  delegationClient,
} from "@/lib/api";
import { connectMessage } from "@/lib/errors";
import { activeConferenceSignal, userSignal } from "@/lib/session";
import { User_Role } from "@/gen/numun/v1/users_pb";
import { Conference_Status } from "@/gen/numun/v1/conferences_pb";

const linkClass =
  "rounded border border-nu-purple-300 px-3 py-1 text-nu-purple-700 hover:bg-nu-purple-50 disabled:opacity-50";

export default function Certificates() {
  const [user] = userSignal;
  const [active] = activeConferenceSignal;
  const isAdmin = () => user()?.role === User_Role.STAFF_ADMIN;
  const isStaff = () => isAdmin() || user()?.role === User_Role.STAFF_STAFFER;

  const [conferences] = createResource(async () => {
    const items = (await conferenceClient.listAllConferences({})).items;
    // Advisors and staffers have nothing in a conference that isn't open yet.
    return isAdmin()
      ? items
      : items.filter((c) => c.status !== Conference_Status.DRAFT);
  });
  const [conferenceId, setConferenceId] = createSignal("");
  createEffect(() => {
    const list = conferences.error ? undefined : conferences();
    if (!conferenceId() && list?.length) {
      setConferenceId(active()?.conferenceId || list[0].id);
    }
  });
  const conferenceList = () => (conferences.error ? [] : (conferences() ?? []));
  const conference = () =>
    conferenceList().find((c) => c.id === conferenceId());
  const startsAt = () => {
    const ts = conference()?.startsAt;
    return ts ? timestampDate(ts) : null;
  };
  const open = () =>
    isStaff() || (startsAt() !== null && startsAt()! <= new Date());

  // Resources fetch on any source but false/null/undefined, "" included.
  const [delegations] = createResource(
    () => conferenceId() || false,
    async (id) =>
      (await delegationClient.listAllDelegations({ conferenceId: id })).items,
  );
  const [committees] = createResource(
    () => (isAdmin() && conferenceId()) || false,
    async (id) =>
      (await committeeClient.listCommittees({ conferenceId: id })).items,
  );
  const delegationList = () => (delegations.error ? [] : (delegations() ?? []));
  const committeeList = () => (committees.error ? [] : (committees() ?? []));
  const loadError = () =>
    conferences.error ?? delegations.error ?? committees.error;

  const [includeAll, setIncludeAll] = createSignal(false);
  const [busy, setBusy] = createSignal<string | null>(null);
  const [error, setError] = createSignal<string | null>(null);

  // Fetched rather than linked so a refusal ("no one has checked in yet")
  // shows on the page instead of as a failed download.
  async function download(url: string, filename: string) {
    setError(null);
    setBusy(url);
    try {
      const resp = await fetch(url, { credentials: "include" });
      if (!resp.ok) {
        setError(
          (await resp.text()).trim() || `Download failed (${resp.status}).`,
        );
        return;
      }
      const href = URL.createObjectURL(await resp.blob());
      const a = document.createElement("a");
      a.href = href;
      a.download = filename;
      a.click();
      URL.revokeObjectURL(href);
    } catch (err) {
      setError(connectMessage(err) ?? "Download failed.");
    } finally {
      setBusy(null);
    }
  }

  const fileName = (kind: string, name: string) =>
    `${kind}-${
      name
        .toLowerCase()
        .replace(/[^a-z0-9]+/g, "-")
        .replace(/^-|-$/g, "") || "numun"
    }.pdf`;

  const Download = (props: {
    url: string;
    filename: string;
    label: string;
  }) => (
    <button
      type="button"
      class={linkClass}
      disabled={!open() || busy() !== null}
      onClick={() => download(props.url, props.filename)}
    >
      {busy() === props.url ? "Preparing…" : props.label}
    </button>
  );

  return (
    <main class="mx-auto max-w-3xl px-6 py-8">
      <PageHeader title="Certificates" subtitle={conference()?.name} />

      <Show when={conferenceList().length > 1}>
        <label class="mt-6 block text-sm">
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
      </Show>

      <section class="mt-6 space-y-3 text-sm text-nu-purple-700">
        <p>
          Participation certificates go to delegates who checked in. Award
          certificates cover each delegate or delegation that won an award. Each
          download is one PDF, a page per certificate.
        </p>
        <Show when={!open() && startsAt()}>
          {(s) => (
            <p class="rounded bg-amber-50 p-3 text-amber-900">
              Certificates open on{" "}
              {s().toLocaleDateString(undefined, {
                dateStyle: "long",
                timeZone: "UTC",
              })}
              , when the conference begins.
            </p>
          )}
        </Show>
        <Show when={isStaff()}>
          <label class="flex items-center gap-2">
            <input
              type="checkbox"
              checked={includeAll()}
              onChange={(e) => setIncludeAll(e.currentTarget.checked)}
            />
            Include delegates who haven't checked in
          </label>
        </Show>
      </section>

      <Show when={error() ?? (loadError() && connectMessage(loadError()))}>
        {(e) => (
          <p
            role="alert"
            class="mt-4 rounded bg-red-50 p-3 text-sm text-red-900"
          >
            {e()}
          </p>
        )}
      </Show>

      <section class="mt-6">
        <h2 class="text-base font-semibold text-nu-purple">
          {isAdmin()
            ? "By delegation"
            : isStaff()
              ? "Your delegations"
              : "Your delegation"}
        </h2>
        <Show
          when={delegationList().length > 0}
          fallback={
            <p class="mt-2 text-sm text-nu-purple-700">
              {delegations.loading
                ? "Loading…"
                : "No delegations in this conference."}
            </p>
          }
        >
          <ul class="mt-2 divide-y divide-nu-purple-100 rounded border border-nu-purple-200 bg-white text-sm">
            <For each={delegationList()}>
              {(d) => (
                <li class="flex flex-wrap items-center justify-between gap-2 p-3">
                  <span class="font-semibold text-nu-purple">{d.school}</span>
                  <span class="flex gap-2">
                    <Download
                      url={certificateUrls.participation({
                        delegationId: d.id,
                        includeAll: includeAll(),
                      })}
                      filename={fileName("participation", d.school)}
                      label="Participation"
                    />
                    <Download
                      url={certificateUrls.awards({ delegationId: d.id })}
                      filename={fileName("awards", d.school)}
                      label="Awards"
                    />
                  </span>
                </li>
              )}
            </For>
          </ul>
        </Show>
      </section>

      <Show when={isAdmin()}>
        <section class="mt-8">
          <div class="flex items-center justify-between">
            <h2 class="text-base font-semibold text-nu-purple">By committee</h2>
            <Show when={conference()}>
              {(c) => (
                <Download
                  url={certificateUrls.awards({ conferenceId: c().id })}
                  filename={fileName("awards", c().name)}
                  label="Every award"
                />
              )}
            </Show>
          </div>
          <Show
            when={committeeList().length > 0}
            fallback={
              <p class="mt-2 text-sm text-nu-purple-700">
                {committees.loading
                  ? "Loading…"
                  : "No committees in this conference."}
              </p>
            }
          >
            <ul class="mt-2 divide-y divide-nu-purple-100 rounded border border-nu-purple-200 bg-white text-sm">
              <For each={committeeList()}>
                {(c) => (
                  <li class="flex items-center justify-between gap-2 p-3">
                    <span class="font-semibold text-nu-purple">{c.name}</span>
                    <Download
                      url={certificateUrls.participation({
                        committeeId: c.id,
                        includeAll: includeAll(),
                      })}
                      filename={fileName("participation", c.name)}
                      label="Participation"
                    />
                  </li>
                )}
              </For>
            </ul>
          </Show>
        </section>
      </Show>
    </main>
  );
}
