// Where the keyboard and screen readers continue after an action.

const reachable = "a[href], button:not(:disabled), input:not(:disabled), select:not(:disabled), summary";

const firstIn = (place: Element | null | undefined) =>
  [...(place?.querySelectorAll<HTMLElement>(reachable) ?? [])].find((one) => one.checkVisibility());

/**
 * Remembers what has the focus. The returned function gives it back if nothing
 * else got it: to the same element, to what took its place, to the row that
 * followed, or to the title of the page.
 */
export function nextFocus(): () => void {
  const before = document.activeElement;
  if (!(before instanceof HTMLElement) || before === document.body) return () => {};
  const group = before.closest(".actions");
  const row = before.closest("li");
  const list = row?.parentElement;
  const place = row && list ? [...list.children].indexOf(row) : -1;
  return () => {
    if (document.activeElement !== document.body && document.activeElement !== null) return;
    if (before.isConnected && before.checkVisibility() && !before.matches(":disabled")) {
      before.focus();
      return;
    }
    const last = (list?.childElementCount ?? 0) - 1;
    const next =
      (group?.isConnected ? firstIn(group) : undefined) ??
      (list?.isConnected ? firstIn(list.children[Math.min(place, last)]) : undefined) ??
      [...document.querySelectorAll<HTMLElement>("h1[tabindex], h2[tabindex]")].find((one) =>
        one.checkVisibility(),
      );
    next?.focus();
  };
}
