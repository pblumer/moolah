// What somebody sees who opens an invitation (ADR-0017): what it is for, who
// can see what, and the two ways to join.

import { ApiError, api, type Offer, type Person, type State } from "./api.ts";
import { readChoices, setChoices, suggest } from "./choices.ts";
import { moment, setMessage } from "./content.ts";
import { find, onClick, onSubmit, remember, showSaved, value } from "./page.ts";

export const invitedForm = find<HTMLFormElement>("#invited-form");

// Like the setup token: it stays only in this page.
let token = "";

export function takeInvitation(found: string): void {
  token = found;
}

/** What the invitation is for, or nothing if none was opened. */
export async function openOffer(): Promise<Offer | undefined> {
  if (!token) return undefined;
  try {
    return await api.offer(token);
  } catch (error) {
    if (error instanceof ApiError && error.code === "invitation_invalid") token = "";
    throw error;
  }
}

/** Fills the view, for somebody who is signed in or not. */
export function describeOffer(offer: Offer, person: Person | undefined): void {
  setMessage("#invited-title", "invite.title", { space: offer.space });
  setMessage("#invited-by", "invite.by", { by: offer.invited_by, moment: moment(offer.expires) });
  setMessage("#invited-role", `invite.${offer.role}`);
  find<HTMLElement>("#invited-known").hidden = !person;
  find<HTMLElement>("#invited-unknown").hidden = Boolean(person);
  setMessage("#invited-as", person ? "invite.as" : "", { login: person?.login_name ?? "" });
  const suggested = suggest();
  setChoices(invitedForm, {
    ...suggested,
    currency: offer.currency || suggested.currency,
    fiscal_year_start_month: offer.fiscal_year_start_month || suggested.fiscal_year_start_month,
  });
}

/** Sets how the page continues: with a state, or by asking for it. */
export function useInvitations(next: {
  show: (state: State) => Promise<void>;
  load: () => Promise<void>;
  signIn: () => void;
  locale: () => string;
}): void {
  onSubmit(invitedForm, async () => {
    const password = value(invitedForm, "password");
    if (password !== value(invitedForm, "repeat")) throw new ApiError("passwords_differ");
    const state = await api.joinAsNew(token, {
      login_name: value(invitedForm, "login_name"),
      password,
      settings: { locale: next.locale(), ...readChoices(invitedForm) },
    });
    token = "";
    await next.show(state);
    showSaved("invite.joined");
  });
  onClick("#invited-sign-in", async () => next.signIn());
  onClick("#invited-join", async () => {
    const { space_id } = await api.join(token);
    token = "";
    remember("space", space_id);
    await next.load();
    showSaved("invite.joined");
  });
  onClick("#invited-refuse", async () => {
    token = "";
    await next.load();
  });
}
