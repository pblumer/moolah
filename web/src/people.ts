// The own password and sessions, and what the administrator of the instance
// sees and changes (ADR-0017). The server checks who is the administrator.

import { ApiError, api, type Member, type Session } from "./api.ts";
import { describeChoices, readDefaultChoices, setDefaultChoices, suggest } from "./choices.ts";
import { moment, phrase, text, translated } from "./content.ts";
import { find, onSubmit, render, run, showSaved, value } from "./page.ts";
import { go, onPage } from "./pages.ts";
import { onForget, setDefaults } from "./spaces.ts";

const passwordForm = find<HTMLFormElement>("#change-password");
const defaultsForm = find<HTMLFormElement>("#defaults");
const sessionList = find<HTMLElement>("#sessions");
const peopleList = find<HTMLElement>("#people");

export function describeDefaults(locale: string, currencies: readonly string[]): void {
  describeChoices(defaultsForm, locale, currencies);
}

export function useAdministrator(is: boolean): void {
  find<HTMLElement>("#to-people").hidden = !is;
}

function button(key: string, action: () => void): HTMLButtonElement {
  const element = translated("button", key) as HTMLButtonElement;
  element.type = "button";
  element.className = "secondary";
  element.addEventListener("click", action);
  return element;
}

/** A row with a name, what is known about it, and what can be done. */
function row(id: string, name: HTMLElement, about: HTMLElement[], buttons: HTMLElement[]): HTMLLIElement {
  const entry = document.createElement("li");
  const hint = document.createElement("span");
  hint.className = "hint";
  about.forEach((part, i) => {
    hint.append(...(i ? [" · ", part] : [part]));
  });
  entry.append(name, hint);
  if (buttons.length > 0) {
    const actions = document.createElement("div");
    actions.className = "actions";
    // A screen reader says to whom or what a button belongs.
    name.id = `row-${id}`;
    for (const one of buttons) one.setAttribute("aria-describedby", name.id);
    actions.append(...buttons);
    entry.append(actions);
  }
  return entry;
}

// Own sessions

function describeSession(session: Session): HTMLLIElement {
  const name = session.device ? text("span", session.device) : translated("span", "security.unknown_device");
  return row(
    session.id,
    name,
    [
      session.current
        ? translated("span", "security.this_device")
        : phrase("span", "security.last_seen", { moment: moment(session.last_seen) }),
      phrase("span", "security.since", { moment: moment(session.created) }),
    ],
    session.current
      ? []
      : [
          button("security.end", () =>
            run(async () => {
              await api.endSession(session.id);
              await loadSessions();
              showSaved("security.ended");
            }),
          ),
        ],
  );
}

async function loadSessions(): Promise<void> {
  const { sessions } = await api.sessions();
  sessionList.replaceChildren(...sessions.map(describeSession));
  render();
}

onPage("security", async () => {
  passwordForm.reset();
  sessionList.replaceChildren();
  await loadSessions();
});

onSubmit(passwordForm, async () => {
  const next = value(passwordForm, "new");
  if (next !== value(passwordForm, "repeat")) throw new ApiError("passwords_differ");
  await api.changePassword(value(passwordForm, "current"), next);
  passwordForm.reset();
  await loadSessions();
  showSaved("security.password_changed");
});

// Administration

function decide(member: Member, decision: "blocking" | "unblocking" | "administration", saved: string) {
  return run(async () => {
    await api.decidePerson(member.id, decision);
    if (decision === "administration") {
      useAdministrator(false);
      await go("settings");
    } else {
      await loadPeople();
    }
    showSaved(saved);
  });
}

function describeMember(member: Member): HTMLLIElement {
  const about = [
    ...(member.administrator ? [translated("span", "people.administrator")] : []),
    ...(member.blocked ? [phrase("span", "people.blocked_since", { moment: moment(member.blocked) })] : []),
    member.signed_in
      ? phrase("span", "people.signed_in", { moment: moment(member.signed_in) })
      : translated("span", "people.never_signed_in"),
  ];
  const buttons: HTMLElement[] = [];
  /** Asks again before something that is hard to take back. */
  const asking = (key: string, confirm: string, action: () => void) => {
    const first = button(key, () => {
      const second = button(confirm, action);
      second.setAttribute("aria-describedby", first.getAttribute("aria-describedby") ?? "");
      first.replaceWith(second);
      render();
      second.focus();
    });
    buttons.push(first);
  };
  if (member.blocked) {
    buttons.push(button("people.unblock", () => decide(member, "unblocking", "people.unblocked")));
  } else if (!member.administrator) {
    asking("people.block", "people.block_confirm", () => decide(member, "blocking", "people.was_blocked"));
    asking("people.hand_over", "people.hand_over_confirm", () =>
      decide(member, "administration", "people.handed_over"),
    );
  }
  return row(member.id, text("span", member.login_name), about, buttons);
}

async function loadPeople(): Promise<void> {
  const { people } = await api.people();
  peopleList.replaceChildren(...people.map(describeMember));
  render();
}

onPage("people", async () => {
  peopleList.replaceChildren();
  const [settings] = await Promise.all([api.settings(), loadPeople()]);
  const suggested = suggest();
  setDefaultChoices(defaultsForm, {
    currency: settings.currency || suggested.currency,
    fiscal_year_start_month: settings.fiscal_year_start_month || suggested.fiscal_year_start_month,
  });
});

onSubmit(defaultsForm, async () => {
  const chosen = readDefaultChoices(defaultsForm);
  await api.saveDefaults(chosen);
  setDefaults(chosen);
  showSaved("settings.saved");
});

onForget(() => {
  passwordForm.reset();
  sessionList.replaceChildren();
  peopleList.replaceChildren();
  useAdministrator(false);
});
