// Dashboard — role-aware landing after sign-in.
//
//   - Advisors get their delegation and the conference awards.
//   - Staff-admins get every admin tool.
//   - Staff-staffers get day-of check-in and awards.

import { useNavigate } from "@solidjs/router";
import { Show } from "solid-js";

import { logout, userSignal, activeConferenceSignal } from "@/lib/session";
import { User_Role } from "@/gen/numun/v1/users_pb";

export default function Dashboard() {
  const [user] = userSignal;
  const [conference] = activeConferenceSignal;
  const navigate = useNavigate();

  async function onLogout() {
    await logout();
    navigate("/sign-in", { replace: true });
  }

  return (
    <main class="mx-auto max-w-2xl px-6 py-12">
      <header class="flex items-center justify-between">
        <h1 class="text-3xl font-bold text-nu-purple">Dashboard</h1>
        <button
          type="button"
          onClick={onLogout}
          class="rounded border border-nu-purple-300 px-3 py-1 text-sm text-nu-purple-700 hover:bg-nu-purple-50"
        >
          Sign out
        </button>
      </header>

      <Show when={user()} fallback={<p class="mt-4">Loading…</p>}>
        {(u) => (
          <>
            <section class="mt-6 rounded border border-nu-purple-200 bg-white p-4">
              <div class="flex items-center justify-between">
                <h2 class="text-lg font-semibold">Signed in as</h2>
                <a
                  href="/profile"
                  class="text-sm text-nu-purple-700 underline hover:text-nu-purple"
                >
                  Edit profile
                </a>
              </div>
              <dl class="mt-2 grid grid-cols-[max-content_1fr] gap-x-4 gap-y-1 text-sm">
                <dt class="text-nu-purple-700">Name</dt>
                <dd>{u().name}</dd>
                <dt class="text-nu-purple-700">Email</dt>
                <dd>{u().email}</dd>
                <dt class="text-nu-purple-700">Role</dt>
                <dd>{roleLabel(u().role)}</dd>
              </dl>
            </section>

            <Show
              when={conference()}
              fallback={
                <section class="mt-4 rounded bg-amber-50 p-4 text-sm text-amber-900">
                  {u().role === User_Role.STAFF_ADMIN
                    ? "No conference is open. Open registration for one under Conferences."
                    : u().role === User_Role.ADVISOR
                      ? "Registration isn't open right now. You can register once NUMUN opens the next conference."
                      : "No conference is open right now."}
                </section>
              }
            >
              {(c) => (
                <section class="mt-4 rounded border border-nu-purple-200 bg-nu-purple-50 p-4 text-sm">
                  <span class="font-semibold text-nu-purple-700">
                    Active conference:
                  </span>{" "}
                  {c().name} ({c().year})
                </section>
              )}
            </Show>

            <Show when={u().role === User_Role.ADVISOR}>
              <section class="mt-6 grid gap-3">
                <NavCard
                  title="My Delegation"
                  description="Register your school, edit details, and track approval status."
                  onClick={() => navigate("/delegation")}
                />
                <AwardsCard onClick={() => navigate("/awards")} />
                <CertificatesCard onClick={() => navigate("/certificates")} />
                <NavCard
                  title="Surveys"
                  description="Tell us how the conference went, and get the link for your delegates."
                  onClick={() => navigate("/surveys")}
                />
                <ExportsCard onClick={() => navigate("/exports")} />
              </section>
            </Show>

            <Show when={u().role === User_Role.STAFF_ADMIN}>
              <section class="mt-6 grid gap-3">
                <NavCard
                  title="Delegations"
                  description="Approve registrations, and open any delegation's roster and payments."
                  onClick={() => navigate("/admin/delegations")}
                />
                <Show when={conference()}>
                  {(c) => (
                    <>
                      <NavCard
                        title="Committees"
                        description="Manage committees and positions."
                        onClick={() =>
                          navigate(
                            `/conferences/${c().conferenceId}/committees`,
                          )
                        }
                      />
                      <NavCard
                        title="Assignment Studio"
                        description="Propose, review, and approve delegate assignments."
                        onClick={() =>
                          navigate(
                            `/conferences/${c().conferenceId}/assignments`,
                          )
                        }
                      />
                    </>
                  )}
                </Show>
                <CheckInCard onClick={() => navigate("/admin/check-in")} />
                <AwardsCard onClick={() => navigate("/awards")} />
                <NavCard
                  title="Announcements"
                  description="Email the advisors of this conference's delegations."
                  onClick={() => navigate("/admin/announcements")}
                />
                <CertificatesCard onClick={() => navigate("/certificates")} />
                <NavCard
                  title="Surveys"
                  description="Write post-conference feedback surveys and read the results."
                  onClick={() => navigate("/admin/surveys")}
                />
                <ExportsCard onClick={() => navigate("/exports")} />
                <NavCard
                  title="Conferences"
                  description="Create conferences and open or close registration."
                  onClick={() => navigate("/admin/conferences")}
                />
                <NavCard
                  title="Staff"
                  description="See staff accounts and invite new staff."
                  onClick={() => navigate("/admin/staff")}
                />
                <NavCard
                  title="Email Health"
                  description="Review bounced or complaining recipients and unsuppress them."
                  onClick={() => navigate("/admin/email-health")}
                />
              </section>
            </Show>

            <Show when={u().role === User_Role.STAFF_STAFFER}>
              <section class="mt-6 grid gap-3">
                <NavCard
                  title="Delegations"
                  description="The delegations you oversee: their rosters and payments."
                  onClick={() => navigate("/admin/delegations")}
                />
                <CheckInCard onClick={() => navigate("/admin/check-in")} />
                <AwardsCard onClick={() => navigate("/awards")} />
                <CertificatesCard onClick={() => navigate("/certificates")} />
                <ExportsCard onClick={() => navigate("/exports")} />
              </section>
            </Show>
          </>
        )}
      </Show>
    </main>
  );
}

function CertificatesCard(props: { onClick: () => void }) {
  return (
    <NavCard
      title="Certificates"
      description="Download participation and award certificates as PDFs."
      onClick={props.onClick}
    />
  );
}

function CheckInCard(props: { onClick: () => void }) {
  return (
    <NavCard
      title="Day-of Check-In"
      description="Find delegates by name and check them in."
      onClick={props.onClick}
    />
  );
}

function ExportsCard(props: { onClick: () => void }) {
  return (
    <NavCard
      title="Exports"
      description="Download delegates, payments and assignments as CSV."
      onClick={props.onClick}
    />
  );
}

function AwardsCard(props: { onClick: () => void }) {
  return (
    <NavCard
      title="Awards"
      description="See this conference's awards."
      onClick={props.onClick}
    />
  );
}

function NavCard(props: {
  title: string;
  description: string;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      onClick={props.onClick}
      class="rounded border border-nu-purple-200 bg-white p-4 text-left transition hover:border-nu-purple-400"
    >
      <div class="text-base font-semibold text-nu-purple">{props.title}</div>
      <div class="mt-1 text-sm text-nu-purple-700">{props.description}</div>
    </button>
  );
}

function roleLabel(r: User_Role): string {
  switch (r) {
    case User_Role.ADVISOR:
      return "Advisor";
    case User_Role.STAFF_STAFFER:
      return "Staffer";
    case User_Role.STAFF_ADMIN:
      return "Administrator";
    default:
      return "Unknown";
  }
}
