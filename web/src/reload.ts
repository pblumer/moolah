// What still works when the rest does not: offers to load the page again. It
// is a file of its own without imports, because over a network any other file
// can fail to arrive. The page "not reachable" uses it as well, with a store
// of its own, see worker/sw.ts.
{
  const body = document.body;

  // The catalogs may be missing, so these texts are in the page in every language.
  let saved: string | null = null;
  try {
    saved = localStorage.getItem("locale");
  } catch {
    // The browser blocks site data.
  }
  const texts = [...document.querySelectorAll<HTMLElement>(".every-language > [lang]")];
  const wanted = [saved ?? "", ...navigator.languages].map((tag) => tag.toLowerCase().split("-")[0] ?? "");
  const language = wanted.find((tag) => texts.some((text) => text.lang === tag)) ?? "en";
  for (const text of texts) text.hidden = text.lang !== language;

  const reload = () => {
    body.ariaBusy = "true"; // it can take a while until the browser gives up
    location.reload();
  };
  document.addEventListener("click", (event) => {
    if (!(event.target instanceof Element) || !event.target.closest(".reload")) return;
    event.preventDefault();
    reload();
  });

  if (body.dataset["state"] === "unreachable") {
    document.documentElement.lang = language;
    window.addEventListener("online", reload);
    document.addEventListener("visibilitychange", () => {
      if (document.visibilityState === "visible") reload();
    });
  } else {
    // A script that did not arrive or ended with an error; pictures do not count.
    window.addEventListener(
      "error",
      ({ target }) => {
        const script = !(target instanceof Element) || target instanceof HTMLScriptElement;
        if (script && body.dataset["state"] === "loading") body.dataset["state"] = "failed";
      },
      true,
    );
  }
}
