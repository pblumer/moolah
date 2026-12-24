// The regular backups, for the administrator (M6.7). The program makes them;
// this page chooses where and shows how it goes.

import { ApiError, api, type Backups } from "./api.ts";
import { field, locale, moment, setMessage, text } from "./content.ts";
import { attempt, find, onClick, onSubmit, render, showSaved, value } from "./page.ts";
import { onEveryPage, onPage, visit } from "./pages.ts";
import { onForget } from "./spaces.ts";

const form = find<HTMLFormElement>("#backup-plan");
const list = find<HTMLElement>("#backups");
const notice = find<HTMLElement>("#backup-notice");
const overview = find<HTMLElement>("[data-page=overview]");

let administrator = false;

export function watchBackups(is: boolean): void {
  administrator = is;
  if (!is) notice.hidden = true;
}

const wrong = (now: Backups) => now.overdue || Boolean(now.failure);

onEveryPage(async () => {
  if (!administrator || overview.hidden) return;
  const now = await api.backups();
  notice.hidden = !administrator || !wrong(now);
});

function sizeOf(bytes: number): string {
  const [value, unit] = bytes < 1e6 ? [bytes / 1e3, "kilobyte"] : [bytes / 1e6, "megabyte"];
  return new Intl.NumberFormat(locale(), { style: "unit", unit, maximumFractionDigits: 1 }).format(value);
}

function describe(now: Backups): void {
  const at = (time: string | undefined) => (time ? moment(time) : "");
  const [last, next, since] = [at(now.last), at(now.next), at(now.failed)];
  if (!now.plan) setMessage("#backup-state", "backup.none");
  else if (now.running) setMessage("#backup-state", "backup.running");
  else if (now.failure)
    setMessage("#backup-state", last ? "backup.failed" : "backup.failed_first", { last, since });
  else if (now.overdue) setMessage("#backup-state", "backup.overdue", { last });
  else if (!last) setMessage("#backup-state", "backup.waiting");
  else setMessage("#backup-state", next ? "backup.good" : "backup.manual", { last, next });
  find("#backup-state").classList.toggle("notice", !now.running && wrong(now));

  const why = now.running ? "" : (now.failure ?? "");
  setMessage("#backup-reason", why && `error.${why}`);
  find<HTMLElement>("#backup-reason").hidden = !why;
  find<HTMLElement>("#backup-elsewhere").hidden = now.changeable;
  find<HTMLElement>("#backup-same-disk").hidden = !now.same_disk;
  find<HTMLElement>("#backup-files").hidden = !now.plan || !now.changeable;
  form.hidden = !now.changeable;
  list.replaceChildren(
    ...now.files.toReversed().map((file) => {
      const entry = document.createElement("li");
      entry.append(
        text("span", moment(file.made)),
        text("span", `${file.name} · ${sizeOf(file.size)}`, "hint"),
      );
      return entry;
    }),
  );
  render();
}

/** Shows how it goes until no backup is running or about to start. */
async function follow(): Promise<Backups | undefined> {
  const started = visit();
  for (;;) {
    const now = await api.backups();
    if (visit() !== started) return undefined;
    describe(now);
    const first = now.plan && now.plan.days > 0 && !now.last && !now.failure;
    if (!now.running && !first) return now;
    await new Promise((resolve) => setTimeout(resolve, 500));
    if (visit() !== started) return undefined;
  }
}

onPage("backups", async () => {
  const now = await api.backups();
  field<HTMLInputElement>(form, "folder").value = now.plan?.folder ?? "";
  field(form, "days").value = String(now.plan?.days ?? 1);
  field<HTMLInputElement>(form, "keep").value = String(now.plan?.keep ?? 7);
  describe(now);
  void attempt(async () => void (await follow()));
});

onSubmit(form, async () => {
  await api.saveBackups({
    folder: value(form, "folder"),
    days: Number(value(form, "days")),
    keep: Number(value(form, "keep")),
  });
  showSaved("settings.saved");
  void attempt(async () => void (await follow()));
});

onClick("#back-up-now", async () => {
  await api.startBackup();
  // Not part of the action, because the person can go on meanwhile.
  void attempt(async () => {
    const now = await follow();
    if (now?.failure) throw new ApiError(now.failure);
    if (now) showSaved("backup.made");
  });
});

onForget(() => {
  form.reset();
  list.replaceChildren();
  watchBackups(false);
});
