// Moves around in the finished program, for the browser tests that visit many pages.
import { password } from "./app.ts";
import type { Page } from "./browser.ts";

export const state = (name: string) => `document.body.dataset.state === "${name}"`;
export const shown = (name: string) => `document.querySelector('[data-page="${name}"]:not([hidden])')`;

/** Counts the running requests, so that a page is complete when none is left. */
export const countRequests = `(() => {
  window.pending = 0;
  const send = window.fetch;
  window.fetch = async (...request) => {
    window.pending++;
    try { return await send(...request); } finally { setTimeout(() => window.pending--); }
  };
})()`;
export const complete = `new Promise((done) => {
  let quiet = 0;
  const look = () => {
    quiet = window.pending ? 0 : quiet + 1;
    if (quiet > 2) done(); else setTimeout(look, 5);
  };
  look();
})`;

export async function signIn(page: Page, address: string, name = "anna"): Promise<void> {
  await page.open(address);
  await page.type(name);
  await page.press("Tab");
  await page.type(password);
  await page.press("Enter");
  await page.waitFor(state("signed_in"));
  await page.idle();
}

export async function show(page: Page, name: string, path: string): Promise<void> {
  await page.evaluate(`location.hash = "#/${path}"`);
  await page.waitFor(shown(name));
  await page.evaluate(complete);
}

export const chooseSpace = (page: Page, id: string) =>
  page.evaluate(`(() => {
    const select = document.querySelector("#space");
    select.value = "${id}";
    select.dispatchEvent(new Event("change"));
  })()`);
