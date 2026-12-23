// The members of a shared space and invitations into it (ADR-0017). The server
// checks who is an owner, and that a space keeps one.

import { api, type Invitation, type Role, type SpaceMember } from "./api.ts";
import { load, moment, phrase, setText, spaceId, text, translated } from "./content.ts";
import { askAgain, find, onClick, onSubmit, render, run, showSaved, value } from "./page.ts";
import { go, onPage } from "./pages.ts";
import { asking, button, row } from "./rows.ts";
import { currentSpace, onForget, refresh } from "./spaces.ts";

const memberList = find<HTMLElement>("#members");
const invitationArea = find<HTMLElement>("#invitations-area");
const invitationList = find<HTMLElement>("#invitations");
const inviteForm = find<HTMLFormElement>("#invite-form");
const linkArea = find<HTMLElement>("#invite-link");
const copyButton = find<HTMLButtonElement>("#copy-invite-link");

const roles: readonly Role[] = ["viewer", "reviewer", "editor", "owner"];

function roleChoice(current: Role): HTMLLabelElement {
  const label = document.createElement("label");
  const select = document.createElement("select");
  for (const role of roles) {
    const option = translated("option", `member.${role}`) as HTMLOptionElement;
    option.value = role;
    option.selected = role === current;
    select.append(option);
  }
  label.append(translated("span", "field.role"), select);
  return label;
}

function describeMember(member: SpaceMember, isOwner: boolean): HTMLLIElement {
  const actions: HTMLElement[] = [];
  if (isOwner) {
    const choice = roleChoice(member.role);
    const change = button("member.change_role", () =>
      run(async () => {
        await api.changeRole(spaceId(), member.id, choice.querySelector("select")?.value ?? "");
        // Without the own role as owner, the page offers less.
        if (member.you) await refresh();
        await show();
        showSaved("member.role_changed");
      }),
    );
    actions.push(choice, change);
    if (!member.you) {
      actions.push(
        asking("member.remove", "member.remove_confirm", () =>
          run(async () => {
            await api.removeMember(spaceId(), member.id);
            await show();
            showSaved("member.removed");
          }),
        ),
      );
    }
  }
  return row(
    member.id,
    text("span", member.login_name),
    [
      ...(member.you ? [translated("span", "member.you")] : []),
      translated("span", `member.${member.role}`),
      phrase("span", "member.since", { moment: moment(member.since) }),
    ],
    actions,
  );
}

function describeInvitation(invitation: Invitation): HTMLLIElement {
  return row(
    invitation.id,
    translated("span", `member.${invitation.role}`),
    [
      phrase("span", "member.invited_by", { by: invitation.invited_by }),
      phrase("span", "member.until", { moment: moment(invitation.expires) }),
    ],
    [
      button("member.withdraw", () =>
        run(async () => {
          await api.withdrawInvitation(spaceId(), invitation.id);
          forgetLink();
          await show();
          showSaved("member.withdrawn");
        }),
      ),
    ],
  );
}

function askLeaving(asking: boolean): void {
  find<HTMLElement>("#leave-space").hidden = asking;
  find<HTMLElement>("#confirm-leave-space").hidden = !asking;
}

function forgetLink(): void {
  linkArea.hidden = true;
  setText("#invite-link-value", "");
}

async function show(): Promise<void> {
  const space = currentSpace();
  const shared = space?.kind === "shared";
  const isOwner = shared && space.role === "owner";
  find<HTMLElement>("#members-private").hidden = shared;
  find<HTMLElement>("#members-area").hidden = !shared;
  invitationArea.hidden = !isOwner;
  askLeaving(false);
  if (!shared) return;
  const found = await load(async (id) => {
    const [{ members }, { invitations }] = await Promise.all([
      api.members(id),
      isOwner ? api.invitations(id) : { invitations: [] },
    ]);
    return { members, invitations };
  });
  if (!found) return;
  memberList.replaceChildren(...found.members.map((member) => describeMember(member, isOwner)));
  invitationList.replaceChildren(...found.invitations.map(describeInvitation));
  find<HTMLElement>("#no-invitations").hidden = found.invitations.length > 0;
  render();
}

function forget(): void {
  memberList.replaceChildren();
  invitationList.replaceChildren();
  forgetLink();
}

onPage("members", async () => {
  forget();
  await show();
});

onSubmit(inviteForm, async () => {
  const { token, address } = await api.invite(spaceId(), value(inviteForm, "role"));
  await show();
  // The fragment is not sent to any server, so no log contains it.
  setText("#invite-link-value", `${address || location.origin}/#invite=${token}`);
  find<HTMLElement>("#invite-link-local").hidden = address !== "";
  copyButton.dataset["i18n"] = "member.copy_link";
  linkArea.hidden = false;
  render();
  linkArea.scrollIntoView({ block: "nearest" });
});

copyButton.addEventListener("click", () => {
  navigator.clipboard.writeText(find<HTMLElement>("#invite-link-value").textContent).then(() => {
    copyButton.dataset["i18n"] = "action.copied";
    render();
  }, console.error);
});

onClick("#leave-space", async () => {
  askLeaving(true);
  askAgain(find("#confirm-leave-space"));
});
onClick("#confirm-leave-space", async () => {
  try {
    await api.leaveSpace(spaceId());
  } finally {
    askLeaving(false);
  }
  await refresh();
  await go("overview");
  showSaved("member.left");
});

onForget(forget);
